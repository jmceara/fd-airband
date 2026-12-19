package counters

import (
	"context"
	"errors"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/activity"
	"github.com/jmceara/fd-airband/engine"
)

// clock is a settable time for the counter.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) set(t time.Time)     { c.mu.Lock(); c.t = t; c.mu.Unlock() }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

var t0 = time.Date(2026, 12, 9, 14, 10, 0, 0, time.UTC)

func open(t *testing.T) *activity.Store {
	t.Helper()
	s, err := activity.Open(filepath.Join(testtmp.Dir(t), "activity.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newCounter(t *testing.T, st Store, clk *clock) *Counter {
	t.Helper()
	c, err := New(Options{Store: st, Now: clk.now, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func closeTx(ch string, d time.Duration) engine.Event {
	return engine.Event{Kind: engine.EventSquelch, Channel: ch, Duration: d}
}

func query(t *testing.T, c *Counter, from, to time.Time, step string) Result {
	t.Helper()
	r, err := c.Query(from, to, step)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func day(t time.Time) (time.Time, time.Time) {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return d, d.AddDate(0, 0, 1)
}

func TestCounter_CountsTransmissionsClipsAndAudioPerChannel(t *testing.T) {
	clk := &clock{t: t0}
	c := newCounter(t, open(t), clk)
	c.Event(engine.Event{Kind: engine.EventSquelch, Channel: "twr", Open: true}) // an opening counts nothing
	c.Event(closeTx("twr", 4200*time.Millisecond))
	c.Event(closeTx("twr", 1800*time.Millisecond))
	c.Event(closeTx("app", 3*time.Second))
	c.Event(engine.Event{Kind: engine.EventSquelch, Channel: "app", Duration: time.Second, Short: true}) // below min_tx
	c.Event(engine.Event{Kind: engine.EventEmergency, Channel: "emg", Duration: 2 * time.Second})
	c.Event(engine.Event{Kind: engine.EventEmergency, Channel: "emg", Open: true})
	c.Clip("twr")
	c.Clip("twr")
	c.Transcribed()
	c.KeywordHit()
	from, to := day(t0)
	check := func(what string) {
		r := query(t, c, from, to, "")
		tot := r.Counts[Totals]
		if tot["transmissions"] != 3 || tot["audio_ms"] != 9000 || tot["clips"] != 2 || tot["emergency"] != 1 || tot["transcribed"] != 1 || tot["keyword_hits"] != 1 {
			t.Fatalf("%s: totals %v", what, tot)
		}
		ch := r.Counts[Channels]
		if ch["tx/twr"] != 2 || ch["ms/twr"] != 6000 || ch["clips/twr"] != 2 || ch["tx/app"] != 1 || ch["ms/app"] != 3000 {
			t.Fatalf("%s: channels %v", what, ch)
		}
	}
	check("from RAM")
	if err := c.Flush(nil); err != nil {
		t.Fatal(err)
	}
	check("from the database")
	if r := query(t, c, from, to, ""); !r.Start.Equal(t0) || !r.Since[Noise].Equal(t0) {
		t.Fatalf("start %v since %v", r.Start, r.Since)
	}
}

func TestCounter_PeriodTakesTheHoursAndDaysThatStartInIt(t *testing.T) {
	clk := &clock{t: t0}
	st := open(t)
	c := newCounter(t, st, clk)
	c.Event(closeTx("twr", time.Second)) // 14:10
	clk.add(2 * time.Hour)               // 16:10
	c.Event(closeTx("twr", time.Second))
	c.Event(closeTx("twr", time.Second))
	if err := c.Flush(nil); err != nil {
		t.Fatal(err)
	}
	clk.add(24 * time.Hour) // the next day, in RAM
	c.Event(closeTx("app", time.Second))

	n := func(from, to time.Time) int64 { return query(t, c, from, to, "").Counts[Totals]["transmissions"] }
	h14 := time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)
	if got := n(h14, h14.Add(time.Hour)); got != 1 {
		t.Errorf("14:00-15:00: %d", got)
	}
	if got := n(h14.Add(30*time.Minute), h14.Add(3*time.Hour)); got != 3 {
		t.Errorf("an hour range takes the hour of its start: %d", got)
	}
	if got := n(h14.Add(time.Hour), h14.Add(2*time.Hour)); got != 0 {
		t.Errorf("15:00-16:00: %d", got)
	}
	from, to := day(t0)
	if got := n(from, to.AddDate(0, 0, 1)); got != 4 {
		t.Errorf("two days, RAM included: %d", got)
	}
	r := query(t, c, from, to.AddDate(0, 0, 1), "day")
	if len(r.Series) != 2 || r.Series[0].N != 3 || r.Series[1].N != 1 || !r.Series[0].Time.Equal(from) {
		t.Errorf("series by day %+v", r.Series)
	}
	r = query(t, c, from, to, "hour")
	if len(r.Series) != 2 || r.Series[0].N != 1 || r.Series[1].N != 2 {
		t.Errorf("series by hour %+v", r.Series)
	}
	r = query(t, c, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), "month")
	if len(r.Series) != 1 || r.Series[0].N != 4 {
		t.Errorf("series by month %+v", r.Series)
	}
}

func TestCounter_ResetOneFamilyKeepsTheOthers(t *testing.T) {
	clk := &clock{t: t0}
	c := newCounter(t, open(t), clk)
	c.Event(closeTx("twr", time.Second))
	c.Event(engine.Event{Kind: engine.EventRFHealth, Device: "rtl0", State: "rise", ValueDB: 7.2})
	if err := c.Flush(nil); err != nil {
		t.Fatal(err)
	}
	c.Event(closeTx("twr", time.Second)) // in RAM: the reset drops it too
	clk.add(time.Minute)
	at, err := c.Reset(Channels)
	if err != nil || !at.Equal(t0.Add(time.Minute)) {
		t.Fatalf("reset %v %v", at, err)
	}
	from, to := day(t0)
	r := query(t, c, from, to, "")
	if len(r.Counts[Channels]) != 0 {
		t.Errorf("channels after their reset: %v", r.Counts[Channels])
	}
	if r.Counts[Totals]["transmissions"] != 2 || r.Counts[Noise]["warnings"] != 1 || r.Max[Noise]["rise"] != 72 {
		t.Errorf("other families touched: %v %v %v", r.Counts[Totals], r.Counts[Noise], r.Max[Noise])
	}
	if !r.Since[Channels].Equal(at) || !r.Since[Totals].Equal(t0) {
		t.Errorf("since %v", r.Since)
	}
	if _, err := c.Reset("labels"); !errors.Is(err, ErrFamily) {
		t.Errorf("unknown family: %v", err)
	}
	clk.add(time.Minute)
	all, err := c.Reset("all")
	if err != nil {
		t.Fatal(err)
	}
	r = query(t, c, from, to, "")
	for _, f := range Families {
		if len(r.Counts[f]) != 0 || r.Max[f]["rise"] != 0 || !r.Since[f].Equal(all) {
			t.Errorf("%s after reset all: %v %v since %v", f, r.Counts[f], r.Max[f], r.Since[f])
		}
	}
}

func TestCounter_NoiseRisesTheirLengthAndTheAverageFloor(t *testing.T) {
	clk := &clock{t: t0}
	c := newCounter(t, open(t), clk)
	rf := func(dev, ch, state string, db float64) engine.Event {
		return engine.Event{Kind: engine.EventRFHealth, Device: dev, Channel: ch, State: state, ValueDB: db}
	}
	c.Event(rf("rtl0", "", "rise", 6.4))
	clk.add(30 * time.Second)
	c.Event(rf("rtl0", "", "rise", 9.1)) // the same rise growing: one warning, a larger maximum
	c.Event(rf("rtl0", "twr", "rise", 6.0))
	clk.add(90 * time.Second)
	c.Event(rf("rtl0", "", "ok", 0)) // 2 min
	c.Event(rf("rtl0", "twr", "reset", 0))
	c.Event(rf("rtl1", "", "ok", 0)) // never rose: nothing
	floors := func() []Floor { return []Floor{{"rtl0", -96.2}, {"rtl1", -101}, {"rtl1", 0}, {"", -90}} }
	if err := c.Flush(floors); err != nil {
		t.Fatal(err)
	}
	if err := c.Flush(func() []Floor { return []Floor{{"rtl0", -95.8}} }); err != nil {
		t.Fatal(err)
	}
	from, to := day(t0)
	r := query(t, c, from, to, "")
	n := r.Counts[Noise]
	if n["warnings"] != 2 || n["above_ms"] != 120000+90000 || r.Max[Noise]["rise"] != 91 {
		t.Fatalf("noise %v max %v", n, r.Max[Noise])
	}
	if n["samples/rtl0"] != 2 || n["floor/rtl0"] != -1920 || n["samples/rtl1"] != 1 || n["floor/rtl1"] != -1010 {
		t.Fatalf("floors %v", n)
	}
}

func TestCounter_ARiseInProgressCountsAtEveryFlush(t *testing.T) {
	clk := &clock{t: t0}
	c := newCounter(t, open(t), clk)
	c.Event(engine.Event{Kind: engine.EventRFHealth, Device: "rtl0", State: "rise", ValueDB: 7})
	clk.add(time.Minute)
	if err := c.Flush(nil); err != nil {
		t.Fatal(err)
	}
	clk.add(30 * time.Second)
	c.Event(engine.Event{Kind: engine.EventRFHealth, Device: "rtl0", State: "ok"})
	from, to := day(t0)
	if got := query(t, c, from, to, "").Counts[Noise]["above_ms"]; got != 90000 {
		t.Fatalf("above_ms %d, want the whole rise once", got)
	}
}

func TestCounter_OldHoursBecomeLocalDays(t *testing.T) {
	clk := &clock{t: t0.AddDate(0, 0, -70)}
	st := open(t)
	c, err := New(Options{Store: st, Now: clk.now, Location: time.UTC, HourlyKeep: 62 * 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	c.Event(closeTx("twr", time.Second))
	clk.add(3 * time.Hour)
	c.Event(closeTx("twr", time.Second))
	c.Event(engine.Event{Kind: engine.EventRFHealth, Device: "rtl0", State: "rise", ValueDB: 8})
	c.Event(engine.Event{Kind: engine.EventRFHealth, Device: "rtl0", State: "ok"}) // over: nothing runs into today
	if err := c.Flush(nil); err != nil {
		t.Fatal(err)
	}
	clk.set(t0)
	c.Tick(nil) // the first tick rolls up
	if h, err := st.OldestCountHour(context.Background()); err != nil || h != 0 {
		t.Fatalf("hours left %d %v", h, err)
	}
	from, to := day(t0.AddDate(0, 0, -70))
	r := query(t, c, from, to, "day")
	if r.Counts[Totals]["transmissions"] != 2 || r.Counts[Channels]["tx/twr"] != 2 || r.Max[Noise]["rise"] != 80 {
		t.Fatalf("after the roll-up %v %v %v", r.Counts[Totals], r.Counts[Channels], r.Max[Noise])
	}
	if len(r.Series) != 1 || r.Series[0].N != 2 {
		t.Fatalf("series %+v", r.Series)
	}
}

// failing refuses every write until healed.
type failing struct {
	Store
	mu   sync.Mutex
	fail bool
}

func (f *failing) AddCounts(ctx context.Context, rows []activity.CountRow) error {
	f.mu.Lock()
	bad := f.fail
	f.mu.Unlock()
	if bad {
		return errors.New("disk full")
	}
	return f.Store.AddCounts(ctx, rows)
}

func TestCounter_AFailedWriteKeepsTheCounts(t *testing.T) {
	clk := &clock{t: t0}
	f := &failing{Store: open(t), fail: true}
	c := newCounter(t, f, clk)
	c.Event(closeTx("twr", time.Second))
	if err := c.Flush(nil); err == nil {
		t.Fatal("the write should have failed")
	}
	c.Event(closeTx("twr", time.Second))
	f.mu.Lock()
	f.fail = false
	f.mu.Unlock()
	if err := c.Flush(nil); err != nil {
		t.Fatal(err)
	}
	from, to := day(t0)
	if got := query(t, c, from, to, "").Counts[Totals]["transmissions"]; got != 2 {
		t.Fatalf("transmissions %d", got)
	}
}

func TestCounter_RunWritesWhenItStops(t *testing.T) {
	clk := &clock{t: t0}
	st := open(t)
	c := newCounter(t, st, clk)
	events := make(chan engine.Event, 4)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx, events, nil); close(done) }()
	events <- closeTx("twr", time.Second)
	close(events) // Run returns and flushes
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
	cancel()
	rows, err := st.CountSums(context.Background(), activity.ResHour, 0, t0.Unix()+3600)
	if err != nil {
		t.Fatal(err)
	}
	var tx int64
	for _, r := range rows {
		if r.Family == Totals && r.Key == "transmissions" {
			tx = r.N
		}
	}
	if tx != 1 {
		t.Fatalf("stored %+v", rows)
	}
}

func TestCounter_ConcurrentCountsAndQueries(t *testing.T) {
	clk := &clock{t: t0}
	c := newCounter(t, open(t), clk)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				c.Event(closeTx("twr", time.Second))
				c.Clip("twr")
				c.Transcribed()
				if j%10 == 0 {
					_ = c.Flush(nil)
					_, _ = c.Query(t0.Add(-time.Hour), t0.Add(time.Hour), "hour")
				}
			}
		}()
	}
	wg.Wait()
	from, to := day(t0)
	if got := query(t, c, from, to, "").Counts[Totals]["transmissions"]; got != 200 {
		t.Fatalf("transmissions %d", got)
	}
}
