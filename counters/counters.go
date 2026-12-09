// Package counters keeps the Activity counters of the receiver "forever": counts only, by hour and, once the hours
// are older than HourlyKeep, by local day, in tables of their own in the activity database (activity.CountRow). They
// do not follow the retention of the transmission log nor the deletion of the recordings; each family is set back to
// zero only by its own reset.
//
// Families and their keys:
//
//	totals    transmissions, clips (recordings written), audio_ms (received audio), emergency (openings on an
//	          emergency watch channel), transcribed, keyword_hits (transcripts with an alert word)
//	channels  tx/<channel>, clips/<channel>, ms/<channel>
//	noise     warnings (noise-floor rises), rise (Max: the largest rise, tenths of a dB), above_ms (time spent in a
//	          rise), floor/<dongle> and samples/<dongle> (the sum of the floor readings, tenths of a dB, and how many:
//	          their quotient is the average floor)
//
// Counts gather in RAM and are written once a minute (and when the hour changes), so the receiver never waits for
// the disk; a query sees the RAM too.
package counters

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jmceara/fd-airband/activity"
	"github.com/jmceara/fd-airband/engine"
)

// Families, in the order the interface shows them.
const (
	Totals   = "totals"
	Channels = "channels"
	Noise    = "noise"
)

// Families lists every family.
var Families = []string{Totals, Channels, Noise}

// ErrFamily is returned for a family that does not exist.
var ErrFamily = errors.New("counters: unknown family")

// Store keeps the cells; *activity.Store is one.
type Store interface {
	AddCounts(ctx context.Context, rows []activity.CountRow) error
	CountSums(ctx context.Context, res int, from, to int64) ([]activity.CountRow, error)
	CountSeries(ctx context.Context, res int, family, key string, from, to int64) ([]activity.CountRow, error)
	OldestCountHour(ctx context.Context) (int64, error)
	ResetCounts(ctx context.Context, family string, at int64) error
	CounterMarks(ctx context.Context) (map[string]int64, error)
	SetCounterMark(ctx context.Context, name string, ts int64) error
	RollupCounts(ctx context.Context, before int64, dayOf func(int64) int64) (int, error)
}

// Floor is the noise floor of one dongle now, in dBFS.
type Floor struct {
	Device string
	DB     float64
}

// Options configure New.
type Options struct {
	// Store is required.
	Store Store
	// Location gives the local days (default time.Local).
	Location *time.Location
	// FlushEvery is how often the RAM is written and the floors are read (default one minute).
	FlushEvery time.Duration
	// HourlyKeep is how long the hours are kept before they become days (default 62 days).
	HourlyKeep time.Duration
	// Now is the clock (default time.Now).
	Now func() time.Time
	// Logf reports write errors; nil discards them.
	Logf func(string, ...any)
}

type cellKey struct {
	bucket   int64
	fam, key string
}

type cell struct{ n, mx int64 }

// maxPending bounds the cells kept in RAM while the database refuses them.
const maxPending = 50000

// maxKey bounds a key (a channel or dongle id is short; a longer one is cut).
const maxKey = 64

// Counter gathers the counts. It is safe for concurrent use.
type Counter struct {
	o Options

	flushMu sync.Mutex // one write, reset or query of the store at a time (a query must not see a cell twice)

	mu     sync.Mutex
	pend   map[cellKey]*cell
	rising map[string]time.Time // dongle|channel -> when its floor rose (until it falls back)
	first  time.Time            // when the first count of this process arrived
	last   time.Time            // of the last flush
	rolled time.Time            // of the last rollup
	marks  map[string]int64
}

// New returns a Counter.
func New(o Options) (*Counter, error) {
	if o.Store == nil {
		return nil, errors.New("counters: a store is required")
	}
	if o.Location == nil {
		o.Location = time.Local
	}
	if o.FlushEvery <= 0 {
		o.FlushEvery = time.Minute
	}
	if o.HourlyKeep <= 0 {
		o.HourlyKeep = 62 * 24 * time.Hour
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	return &Counter{o: o, pend: map[cellKey]*cell{}, rising: map[string]time.Time{}, last: o.Now()}, nil
}

func hourOf(t time.Time) int64 { return t.Unix() - t.Unix()%3600 }

func cut(s string) string {
	if len(s) > maxKey {
		return s[:maxKey]
	}
	return s
}

// add adds to a count. c.mu is held.
func (c *Counter) add(bucket int64, fam, key string, n int64) {
	if n == 0 || key == "" {
		return
	}
	c.cellOf(bucket, fam, key).n += n
}

func (c *Counter) cellOf(bucket int64, fam, key string) *cell {
	k := cellKey{bucket, fam, cut(key)}
	x := c.pend[k]
	if x == nil {
		x = &cell{}
		c.pend[k] = x
	}
	return x
}

// started notes the first count of this process. c.mu is held.
func (c *Counter) started(now time.Time) {
	if c.first.IsZero() {
		c.first = now
	}
}

// Event counts what an engine event says: a transmission closed (its length), an emergency opening, a noise-floor
// rise and its end. Other events are ignored.
func (c *Counter) Event(ev engine.Event) {
	switch ev.Kind {
	case engine.EventSquelch, engine.EventEmergency, engine.EventRFHealth:
	default:
		return
	}
	now := c.o.Now()
	b := hourOf(now)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch ev.Kind {
	case engine.EventSquelch:
		if ev.Open || ev.Short || ev.Channel == "" {
			return
		}
		c.started(now)
		ms := max(ev.Duration.Milliseconds(), 0)
		c.add(b, Totals, "transmissions", 1)
		c.add(b, Totals, "audio_ms", ms)
		c.add(b, Channels, "tx/"+ev.Channel, 1)
		c.add(b, Channels, "ms/"+ev.Channel, ms)
	case engine.EventEmergency:
		if ev.Open || ev.Short {
			return
		}
		c.started(now)
		c.add(b, Totals, "emergency", 1)
	case engine.EventRFHealth:
		c.started(now)
		id := ev.Device + "|" + ev.Channel
		if ev.State == "rise" {
			if _, on := c.rising[id]; !on {
				c.rising[id] = now
				c.add(b, Noise, "warnings", 1)
			}
			x := c.cellOf(b, Noise, "rise")
			x.mx = max(x.mx, int64(math.Round(max(ev.ValueDB, 0)*10)))
			return
		}
		if at, on := c.rising[id]; on { // "ok" or "reset": the rise is over
			c.add(b, Noise, "above_ms", max(now.Sub(at).Milliseconds(), 0))
			delete(c.rising, id)
		}
	}
}

// Clip counts a recording written for channel.
func (c *Counter) Clip(channel string) {
	now := c.o.Now()
	b := hourOf(now)
	c.mu.Lock()
	c.started(now)
	c.add(b, Totals, "clips", 1)
	c.add(b, Channels, "clips/"+channel, 1)
	c.mu.Unlock()
}

// Transcribed counts a transcript stored.
func (c *Counter) Transcribed() { c.one(Totals, "transcribed") }

// KeywordHit counts a transcript that held an alert word.
func (c *Counter) KeywordHit() { c.one(Totals, "keyword_hits") }

func (c *Counter) one(fam, key string) {
	now := c.o.Now()
	c.mu.Lock()
	c.started(now)
	c.add(hourOf(now), fam, key, 1)
	c.mu.Unlock()
}

// floors adds one reading of every dongle's floor. c.mu is held.
func (c *Counter) floors(list []Floor, b int64) {
	for _, f := range list {
		if f.Device == "" || math.IsNaN(f.DB) || math.IsInf(f.DB, 0) || f.DB == 0 {
			continue
		}
		c.add(b, Noise, "floor/"+f.Device, int64(math.Round(f.DB*10)))
		c.add(b, Noise, "samples/"+f.Device, 1)
	}
}

// Run counts the engine's events until ctx ends or events is closed, writes the RAM every FlushEvery (reading the
// floors then; floors may be nil) and once more when it stops.
func (c *Counter) Run(ctx context.Context, events <-chan engine.Event, floors func() []Floor) {
	tick := time.NewTicker(max(c.o.FlushEvery/4, time.Second))
	defer tick.Stop()
	defer func() {
		if err := c.Flush(nil); err != nil {
			c.o.Logf("airband counters: %v", err)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			c.Event(ev)
		case <-tick.C:
			c.Tick(floors)
		}
	}
}

// Tick writes the RAM when FlushEvery passed or the hour changed, and rolls old hours into days once an hour. floors
// (nil for none) is read only when a write is due.
func (c *Counter) Tick(floors func() []Floor) {
	now := c.o.Now()
	c.mu.Lock()
	due := now.Sub(c.last) >= c.o.FlushEvery || hourOf(now) != hourOf(c.last)
	roll := now.Sub(c.rolled) >= time.Hour
	if roll {
		c.rolled = now
	}
	c.mu.Unlock()
	if due {
		if err := c.Flush(floors); err != nil {
			c.o.Logf("airband counters: %v", err)
		}
	}
	if roll {
		c.rollup(now)
	}
}

func (c *Counter) dayOf(bucket int64) int64 {
	t := time.Unix(bucket, 0).In(c.o.Location)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, c.o.Location).Unix()
}

func (c *Counter) rollup(now time.Time) {
	c.flushMu.Lock()
	defer c.flushMu.Unlock()
	before := c.dayOf(now.Add(-c.o.HourlyKeep).Unix()) // whole local days only
	for i := 0; i < 16; i++ {
		n, err := c.o.Store.RollupCounts(context.Background(), before, c.dayOf)
		if err != nil {
			c.o.Logf("airband counters: rolling hours into days: %v", err)
			return
		}
		if n == 0 {
			return
		}
	}
}

// Flush writes what is in RAM, with one reading of the floors (floors may be nil) and the time of the rises still
// in progress. On failure the counts stay in RAM, up to a bound, and the next flush tries again.
func (c *Counter) Flush(floors func() []Floor) error {
	var list []Floor
	if floors != nil {
		list = floors()
	}
	c.flushMu.Lock()
	defer c.flushMu.Unlock()
	now := c.o.Now()
	b := hourOf(now)
	c.mu.Lock()
	c.floors(list, b)
	for id, at := range c.rising { // a rise in progress counts up to now, in the hour it is spent
		c.add(b, Noise, "above_ms", max(now.Sub(at).Milliseconds(), 0))
		c.rising[id] = now
	}
	pend, first := c.pend, c.first
	c.pend, c.last = map[cellKey]*cell{}, now
	c.mu.Unlock()
	ctx := context.Background()
	if len(pend) > 0 {
		rows := make([]activity.CountRow, 0, len(pend))
		for k, x := range pend {
			rows = append(rows, activity.CountRow{Res: activity.ResHour, Bucket: k.bucket, Family: k.fam, Key: k.key, N: x.n, Max: x.mx})
		}
		if err := c.o.Store.AddCounts(ctx, rows); err != nil {
			return c.keep(pend, err)
		}
	}
	if err := c.loadMarks(ctx); err != nil {
		return err
	}
	if _, ok := c.marks["start"]; !ok && !first.IsZero() {
		if err := c.o.Store.SetCounterMark(ctx, "start", first.Unix()); err != nil {
			return err
		}
		c.marks["start"] = first.Unix()
	}
	return nil
}

// keep puts back the cells a failed write did not store.
func (c *Counter) keep(pend map[cellKey]*cell, err error) error {
	lost := 0
	c.mu.Lock()
	for k, x := range pend {
		if y := c.pend[k]; y != nil {
			y.n += x.n
			y.mx = max(y.mx, x.mx)
		} else if len(c.pend) < maxPending {
			c.pend[k] = x
		} else {
			lost++
		}
	}
	c.mu.Unlock()
	if lost > 0 {
		return fmt.Errorf("%w (%d counter cells dropped: too many waiting)", err, lost)
	}
	return err
}

// loadMarks reads the marks once. c.flushMu is held.
func (c *Counter) loadMarks(ctx context.Context) error {
	if c.marks != nil {
		return nil
	}
	m, err := c.o.Store.CounterMarks(ctx)
	if err != nil {
		return err
	}
	c.marks = m
	return nil
}

// Reset sets one family ("all" for every one) back to zero from now. It returns when.
func (c *Counter) Reset(family string) (time.Time, error) {
	fams := []string{family}
	if family == "all" {
		fams = Families
	} else if !known(family) {
		return time.Time{}, ErrFamily
	}
	c.flushMu.Lock()
	defer c.flushMu.Unlock()
	now := c.o.Now()
	c.mu.Lock()
	for k := range c.pend {
		for _, f := range fams {
			if k.fam == f {
				delete(c.pend, k)
			}
		}
	}
	for _, f := range fams {
		if f == Noise {
			for id := range c.rising {
				c.rising[id] = now // a rise in progress counts again from now
			}
		}
	}
	c.mu.Unlock()
	ctx := context.Background()
	if err := c.loadMarks(ctx); err != nil {
		return time.Time{}, err
	}
	for _, f := range fams {
		if err := c.o.Store.ResetCounts(ctx, f, now.Unix()); err != nil {
			return time.Time{}, err
		}
		c.marks["reset."+f] = now.Unix()
	}
	return now, nil
}

func known(f string) bool {
	for _, x := range Families {
		if x == f {
			return true
		}
	}
	return false
}

// Point is the number of transmissions of one step of a series.
type Point struct {
	Time time.Time
	N    int64
}

// Result is what was counted in a period.
type Result struct {
	From, To time.Time
	// Start is when counting began (zero before the first count was written); Since says, per family, from when its
	// counts run: its last reset, or Start.
	Start time.Time
	Since map[string]time.Time
	// HourlySince is the oldest hour still kept by the hour; before it only whole local days are known.
	HourlySince time.Time
	// Counts are family -> key -> total; Max are family -> key -> the largest value (only the keys that keep one).
	Counts map[string]map[string]int64
	Max    map[string]map[string]int64
	// Series are the transmissions per step, when a step was asked.
	Series []Point
}

// maxKeys are the keys whose largest value is the answer, not their total.
var maxKeys = map[string]bool{Noise + ".rise": true}

// Query returns what was counted in [from, to): the hours that start in it (the hour of from included) and the local
// days that start in it, RAM included. step ("hour", "day", "month" or "") adds the series of transmissions.
func (c *Counter) Query(from, to time.Time, step string) (Result, error) {
	res := Result{From: from, To: to, Since: map[string]time.Time{}, Counts: map[string]map[string]int64{}, Max: map[string]map[string]int64{}}
	for _, f := range Families {
		res.Counts[f] = map[string]int64{}
		res.Max[f] = map[string]int64{}
	}
	ctx := context.Background()
	c.flushMu.Lock()
	defer c.flushMu.Unlock()
	if err := c.loadMarks(ctx); err != nil {
		return res, err
	}
	hf, t := hourOf(from), to.Unix()
	addRow := func(fam, key string, n, mx int64) {
		if res.Counts[fam] == nil {
			return
		}
		if maxKeys[fam+"."+key] {
			res.Max[fam][key] = max(res.Max[fam][key], mx)
			return
		}
		res.Counts[fam][key] += n
	}
	for _, q := range []struct {
		res      int
		from, to int64
	}{{activity.ResHour, hf, t}, {activity.ResDay, from.Unix(), t}} {
		sums, err := c.o.Store.CountSums(ctx, q.res, q.from, q.to)
		if err != nil {
			return res, err
		}
		for _, r := range sums {
			addRow(r.Family, r.Key, r.N, r.Max)
		}
	}
	var series map[int64]int64
	if step != "" {
		series = map[int64]int64{}
		for _, r := range []int{activity.ResHour, activity.ResDay} {
			lo := hf
			if r == activity.ResDay {
				lo = from.Unix()
			}
			rows, err := c.o.Store.CountSeries(ctx, r, Totals, "transmissions", lo, t)
			if err != nil {
				return res, err
			}
			for _, x := range rows {
				series[c.stepOf(x.Bucket, step)] += x.N
			}
		}
	}
	c.mu.Lock()
	for k, x := range c.pend {
		if k.bucket < hf || k.bucket >= t {
			continue
		}
		addRow(k.fam, k.key, x.n, x.mx)
		if series != nil && k.fam == Totals && k.key == "transmissions" {
			series[c.stepOf(k.bucket, step)] += x.n
		}
	}
	c.mu.Unlock()
	if series != nil {
		res.Series = []Point{}
		for b, n := range series {
			res.Series = append(res.Series, Point{time.Unix(b, 0).UTC(), n})
		}
		sort.Slice(res.Series, func(i, j int) bool { return res.Series[i].Time.Before(res.Series[j].Time) })
	}
	if s, ok := c.marks["start"]; ok {
		res.Start = time.Unix(s, 0).UTC()
	} else if !c.first.IsZero() {
		res.Start = c.first.UTC()
	}
	for _, f := range Families {
		since := res.Start
		if r, ok := c.marks["reset."+f]; ok && (since.IsZero() || r > since.Unix()) {
			since = time.Unix(r, 0).UTC()
		}
		res.Since[f] = since
	}
	if h, err := c.o.Store.OldestCountHour(ctx); err == nil && h > 0 {
		res.HourlySince = time.Unix(h, 0).UTC()
	} else if !res.Start.IsZero() {
		res.HourlySince = res.Start
	}
	return res, nil
}

func (c *Counter) stepOf(bucket int64, step string) int64 {
	t := time.Unix(bucket, 0).In(c.o.Location)
	switch step {
	case "day":
		return c.dayOf(bucket)
	case "month":
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, c.o.Location).Unix()
	}
	return bucket - bucket%3600
}

// Split returns the two halves of a key "kind/id" ("tx", "twr"); ok is false for a key without one.
func Split(key string) (kind, id string, ok bool) { return strings.Cut(key, "/") }
