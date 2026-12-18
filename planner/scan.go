package planner

import (
	"math"
	"time"
)

// Scan defaults (airband.json "scan").
const (
	DefaultDwell           = 120 * time.Millisecond
	DefaultMaxHold         = 30 * time.Second
	DefaultPriorityRevisit = time.Second
	MinDwell               = 50 * time.Millisecond
	ProbeFloor             = 10 * time.Millisecond
	// ActivityDecay is the time constant of the activity score of a window; ActivityCap bounds the weight.
	ActivityDecay = 10 * time.Minute
	ActivityCap   = 8.0
	// ProbeSNRdB is the SNR over the noise floor that counts as a carrier in the probe phase.
	ProbeSNRdB = 6.0
)

// ScanConfig times the scan of one dongle.
type ScanConfig struct {
	Dwell           time.Duration // per window, settle included
	MaxHold         time.Duration // longest hold on a non-priority window
	PriorityRevisit time.Duration // priority windows are visited at least this often
	// Probe is the shortest visit: once the window is measured and shows no carrier it is left after Probe, not Dwell.
	// 0 = off. A visit that shows a carrier (or an open squelch) lasts the whole Dwell and the hold as usual.
	Probe time.Duration
	// ByActivity orders the visits of non-priority windows by recent activity: the window with the largest
	// (1 + activity) x time since its last visit goes next, activity decaying with ActivityDecay. Off = round-robin.
	ByActivity bool
}

func (c *ScanConfig) defaults() {
	if c.Probe > 0 {
		c.Probe = max(c.Probe, ProbeFloor)
	}
	if c.Dwell == 0 {
		c.Dwell = DefaultDwell
	}
	c.Dwell = max(c.Dwell, MinDwell)
	if c.MaxHold == 0 {
		c.MaxHold = DefaultMaxHold
	}
	if c.PriorityRevisit == 0 {
		c.PriorityRevisit = DefaultPriorityRevisit
	}
}

// Scanner is the scan controller of one dongle. Time is passed in, so it is
// deterministic and testable; the engine calls Step on every block with the
// stream time and whether any channel of the current window has its squelch
// open (hang included), and retunes when Step reports a change.
//
// Rules: stay at least Dwell on a window; after that, hold while the squelch
// is open — a priority window as long as it stays open, any other window at
// most MaxHold; then move on. The next window is a priority window when one
// was last entered PriorityRevisit ago or more, otherwise the next
// non-priority window in round-robin order. A hold is never interrupted for a
// priority revisit (cutting every long transmission each second is worse than
// a late revisit); MaxHold bounds the wait.
type Scanner struct {
	cfg       ScanConfig
	windows   []int  // plan window indices
	prio      []bool // per entry of windows
	cur       int    // entry in windows
	entered   time.Duration
	holdStart time.Duration
	holding   bool
	lastPrio  time.Duration
	nextNorm  int // round-robin position among non-priority entries
	nextPrio  int
	hasNorm   bool
	hasPrio   bool
	started   bool
	act       []float64       // per entry: decayed count of holds (activity)
	actAt     []time.Duration // when act[i] was last decayed
	visited   []time.Duration // per entry: when it was last entered
}

// NewScanner returns a controller cycling windows (plan indices), priority[i]
// marking priority windows. It starts on the first window.
func NewScanner(windows []int, priority []bool, cfg ScanConfig) *Scanner {
	cfg.defaults()
	s := &Scanner{cfg: cfg, windows: windows, prio: priority, act: make([]float64, len(windows)),
		actAt: make([]time.Duration, len(windows)), visited: make([]time.Duration, len(windows))}
	for _, p := range priority {
		s.hasPrio = s.hasPrio || p
		s.hasNorm = s.hasNorm || !p
	}
	s.nextNorm = 1
	return s
}

// Window returns the plan index of the current window.
func (s *Scanner) Window() int { return s.windows[s.cur] }

// Holding reports whether the scanner stays past the dwell because of activity.
func (s *Scanner) Holding() bool { return s.holding }

// Step advances the schedule to now; open is the squelch state of the current
// window. It returns the window to be tuned and whether it changed.
func (s *Scanner) Step(now time.Duration, open bool) (window int, changed bool) {
	return s.StepProbe(now, open, false, true)
}

// StepProbe is Step with the probe verdict: measured says the current window's channels have data past their settling
// and carrier says one of them shows a carrier. With Probe set, a measured window without carrier is left once Probe has
// elapsed since it was entered.
func (s *Scanner) StepProbe(now time.Duration, open, measured, carrier bool) (window int, changed bool) {
	if !s.started {
		s.started, s.entered = true, now
		if s.prio[s.cur] {
			s.lastPrio = now
		}
	}
	if len(s.windows) < 2 {
		return s.Window(), false
	}
	if now-s.entered < s.cfg.Dwell {
		if s.cfg.Probe <= 0 || !measured || carrier || open || now-s.entered < s.cfg.Probe {
			return s.Window(), false
		}
	}
	if open {
		if !s.holding {
			s.holding, s.holdStart = true, now
			s.note(s.cur, now)
		}
		if s.prio[s.cur] || now-s.holdStart < s.cfg.MaxHold {
			return s.Window(), false
		}
	}
	s.holding = false
	s.cur = s.next(now)
	s.entered = now
	s.visited[s.cur] = now
	if s.prio[s.cur] {
		s.lastPrio = now
	}
	return s.Window(), true
}

// next picks the entry after the current one.
func (s *Scanner) next(now time.Duration) int {
	n := len(s.windows)
	if s.hasPrio && s.hasNorm && now-s.lastPrio >= s.cfg.PriorityRevisit && !s.prio[s.cur] {
		return s.pick(&s.nextPrio, true)
	}
	if s.hasNorm && s.cfg.ByActivity {
		return s.pickWeighted(now)
	}
	if s.hasNorm {
		return s.pick(&s.nextNorm, false)
	}
	return (s.cur + 1) % n
}

// pick returns the next entry with prio == want starting at *pos, skipping
// the current one, and advances *pos past it.
func (s *Scanner) pick(pos *int, want bool) int {
	n := len(s.windows)
	for k := range n {
		i := (*pos + k) % n
		if s.prio[i] == want && i != s.cur {
			*pos = (i + 1) % n
			return i
		}
	}
	return s.cur
}

// note records one activity (a hold started) on entry i.
func (s *Scanner) note(i int, now time.Duration) {
	s.decay(i, now)
	s.act[i]++
}

func (s *Scanner) decay(i int, now time.Duration) {
	if dt := now - s.actAt[i]; dt > 0 {
		s.act[i] *= math.Exp(-float64(dt) / float64(ActivityDecay))
		s.actAt[i] = now
	}
}

// Weight is the revisit weight of entry i now: 1 + the decayed activity, bounded by ActivityCap.
func (s *Scanner) Weight(i int, now time.Duration) float64 {
	s.decay(i, now)
	return min(1+s.act[i], ActivityCap)
}

// pickWeighted returns the non-priority entry (not the current one) with the largest weight x time since its last visit;
// ties go to the lowest index after the current one, so a quiet plan behaves like round-robin.
func (s *Scanner) pickWeighted(now time.Duration) int {
	n := len(s.windows)
	best, bestScore := s.cur, -1.0
	for k := 1; k <= n; k++ {
		i := (s.cur + k) % n
		if s.prio[i] || i == s.cur {
			continue
		}
		if sc := s.Weight(i, now) * float64(now-s.visited[i]+1); sc > bestScore {
			best, bestScore = i, sc
		}
	}
	return best
}
