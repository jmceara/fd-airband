// Package rfhealth follows the noise floor of a dongle or a channel over time
// and raises an alarm when it rises by RiseDB within Window: new interference,
// an antenna that broke, a preamplifier that died. The floor is averaged in
// buckets (10 s by default); the baseline is the quietest bucket of the last
// Window, so a slow daily drift moves it along and only a sudden rise counts.
//
// A floor that moves by design — a gain step, a new frequency correction, a
// retune — must not look like a fault: the caller calls Rebase, which starts
// the history over. After a start or a Rebase the readings of the first Settle
// are ignored (a squelch noise estimate climbs at 0.5 dB/s after a gain step),
// and the alarm waits until a new baseline exists.
package rfhealth

import (
	"math"
	"time"
)

// Defaults of Config fields left at zero.
const (
	DefaultRiseDB  = 6.0
	DefaultWindow  = 10 * time.Minute
	DefaultBucket  = 10 * time.Second
	DefaultSettle  = time.Minute
	DefaultHyst    = 2.0 // the alarm clears below base + RiseDB − this
	minHistory     = 3   // buckets of baseline needed before judging
	persistBuckets = 2   // consecutive buckets above the rise
)

// Config tunes a Trend.
type Config struct {
	RiseDB float64
	Window time.Duration
	Bucket time.Duration
	// Settle is how long readings are ignored after a start or a Rebase (0 = DefaultSettle, < 0 = none).
	Settle time.Duration
}

func (c Config) withDefaults() Config {
	if c.RiseDB <= 0 {
		c.RiseDB = DefaultRiseDB
	}
	if c.Bucket <= 0 {
		c.Bucket = DefaultBucket
	}
	switch {
	case c.Settle == 0:
		c.Settle = DefaultSettle
	case c.Settle < 0:
		c.Settle = 0
	}
	if c.Window < c.Bucket*(minHistory+persistBuckets) {
		if c.Window <= 0 {
			c.Window = DefaultWindow
		} else {
			c.Window = c.Bucket * (minHistory + persistBuckets)
		}
	}
	return c
}

// State is a trend's reading.
type State struct {
	FloorDB    float64 `json:"floor_db"`    // the last complete bucket (0 before the first)
	BaselineDB float64 `json:"baseline_db"` // the quietest bucket of the window (the floor before the rise while alarmed); 0 until Ready
	RiseDB     float64 `json:"rise_db"`     // floor − baseline
	Alarm      bool    `json:"alarm"`
	Ready      bool    `json:"ready"` // enough history to judge
}

// Change is an alarm raised (Alarm) or cleared.
type Change struct {
	Alarm   bool
	At      time.Time
	State   State
	Rebased bool // cleared because the history started over (gain step, retune), not because the floor fell
}

type bucket struct {
	at time.Time
	db float64
}

// Trend is one floor's history. One goroutine only; Add allocates nothing.
type Trend struct {
	cfg   Config
	ring  []bucket
	head  int
	n     int
	start time.Time
	sum   float64
	cnt   int
	over  int
	alarm bool
	base  float64
	last  State
	fresh bool      // the next reading starts the settle time
	hold  time.Time // readings before this are ignored
}

// New returns an empty trend.
func New(cfg Config) *Trend {
	cfg = cfg.withDefaults()
	size := int(cfg.Window/cfg.Bucket) + 1
	return &Trend{cfg: cfg, ring: make([]bucket, size), fresh: true}
}

// Config returns the configuration in force.
func (t *Trend) Config() Config { return t.cfg }

// Add takes one floor reading in dB at `at` (non-decreasing). It returns a
// change when a bucket completed and the alarm moved.
func (t *Trend) Add(at time.Time, db float64) (Change, bool) {
	if math.IsNaN(db) || math.IsInf(db, 0) {
		return Change{}, false
	}
	if t.fresh {
		t.fresh, t.hold = false, at.Add(t.cfg.Settle)
	}
	if at.Before(t.hold) {
		return Change{}, false
	}
	if t.cnt == 0 {
		t.start = at
	}
	if at.Sub(t.start) < t.cfg.Bucket {
		t.sum += db
		t.cnt++
		return Change{}, false
	}
	mean := t.sum / float64(t.cnt)
	t.sum, t.cnt, t.start = db, 1, at
	return t.push(at, mean)
}

func (t *Trend) push(at time.Time, mean float64) (Change, bool) {
	// the baseline: the quietest bucket of the window before this one
	base, k := math.Inf(1), 0
	for i := 0; i < t.n; i++ {
		b := t.ring[(t.head-1-i+len(t.ring))%len(t.ring)]
		if at.Sub(b.at) > t.cfg.Window {
			break
		}
		base = min(base, b.db)
		k++
	}
	t.ring[t.head] = bucket{at: at, db: mean}
	t.head = (t.head + 1) % len(t.ring)
	t.n = min(t.n+1, len(t.ring))
	ready := k >= minHistory
	st := State{FloorDB: mean, BaselineDB: base, Ready: ready, Alarm: t.alarm}
	if !ready {
		st.BaselineDB = 0
	} else {
		st.RiseDB = mean - base
	}
	if t.alarm {
		st.BaselineDB, st.RiseDB = t.base, mean-t.base
	}
	t.last = st
	switch {
	case !t.alarm && ready && mean-base >= t.cfg.RiseDB:
		if t.over++; t.over >= persistBuckets {
			t.alarm, t.base, t.over = true, base, 0
			st.Alarm, st.BaselineDB, st.RiseDB = true, base, mean-base
			t.last = st
			return Change{Alarm: true, At: at, State: st}, true
		}
	case !t.alarm:
		t.over = 0
	case mean < t.base+t.cfg.RiseDB-DefaultHyst:
		t.alarm = false
		st.Alarm = false
		t.last = st
		return Change{At: at, State: st}, true
	}
	return Change{}, false
}

// Rebase starts the history over (the floor moved by design). An alarm in
// force is cleared and returned as a Rebased change.
func (t *Trend) Rebase(at time.Time) (Change, bool) {
	t.n, t.head, t.cnt, t.sum, t.over, t.fresh = 0, 0, 0, 0, 0, true
	was := t.alarm
	t.alarm = false
	t.last = State{FloorDB: t.last.FloorDB}
	if was {
		return Change{At: at, State: t.last, Rebased: true}, true
	}
	return Change{}, false
}

// State returns the last reading.
func (t *Trend) State() State { return t.last }
