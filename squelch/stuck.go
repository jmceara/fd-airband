package squelch

import "time"

// Stuck-carrier protection. A transmission that stays open longer
// than StuckAfter (default 120 s) is a stuck carrier, a jammer or a spur the
// noise estimate cannot see (it is frozen while open): the open threshold
// rises by 3 dB, and by 3 dB more every 10 s while it stays open, up to
// +45 dB, each step logged as EventStuckRaised. After 60 s closed the offset
// returns to 0 (EventStuckCleared). A continuous broadcast such as ATIS trips
// it too; such a channel belongs in "level" mode or with StuckAfter < 0.

// stuckOpen runs while the transmission is open.
func (s *Squelch) stuckOpen(now time.Duration) {
	if s.cfg.StuckAfter <= 0 || now < s.stuckAt || s.stuckDB >= stuckMaxDB {
		return
	}
	s.stuckDB = min(s.stuckDB+stuckStepDB, stuckMaxDB)
	s.stuckAt = now + stuckStep
	s.emit(Event{Kind: EventStuckRaised, At: now, ValueDB: s.stuckDB})
}

// stuckClosed runs while closed and releases the offset after stuckRelease.
func (s *Squelch) stuckClosed(now time.Duration) {
	if s.stuckDB > 0 && now-s.closedAt >= stuckRelease {
		s.stuckDB = 0
		s.emit(Event{Kind: EventStuckCleared, At: now})
	}
}
