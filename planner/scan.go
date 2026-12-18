package planner

import "time"

// Scan defaults (airband.json "scan").
const (
	DefaultDwell           = 120 * time.Millisecond
	DefaultMaxHold         = 30 * time.Second
	DefaultPriorityRevisit = time.Second
	MinDwell               = 50 * time.Millisecond
	ProbeFloor             = 10 * time.Millisecond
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
}

// NewScanner returns a controller cycling windows (plan indices), priority[i]
// marking priority windows. It starts on the first window.
func NewScanner(windows []int, priority []bool, cfg ScanConfig) *Scanner {
	cfg.defaults()
	s := &Scanner{cfg: cfg, windows: windows, prio: priority}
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
		}
		if s.prio[s.cur] || now-s.holdStart < s.cfg.MaxHold {
			return s.Window(), false
		}
	}
	s.holding = false
	s.cur = s.next(now)
	s.entered = now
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
