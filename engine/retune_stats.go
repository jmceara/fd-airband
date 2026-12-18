package engine

import (
	"slices"
	"sync"
	"time"
)

// retuneKeep is how many of the latest retunes the statistics remember per device.
const retuneKeep = 512

// RetuneStats is what one dongle's window changes cost, in milliseconds: the three intervals a scan visit pays before
// it can hear a channel (median, 95th percentile and maximum of the latest retunes).
type RetuneStats struct {
	Count uint64 `json:"count"` // retunes measured
	// SetCenter is the duration of the driver's SetCenter call (PLL and USB writes).
	SetCenter Quantiles `json:"set_center_ms"`
	// FirstValid is the time from the end of SetCenter to the first block the pipeline keeps.
	FirstValid Quantiles `json:"first_valid_ms"`
	// Squelch is the time from that block to the channels measuring (filters filled, squelch started).
	Squelch Quantiles `json:"squelch_ms"`
	// StaleMs is the stream time of the blocks discarded as the previous tuning, per retune.
	StaleMs Quantiles `json:"stale_ms"`
	// StaleBlocks is how many blocks were discarded per retune.
	StaleBlocks Quantiles `json:"stale_blocks"`
}

// Quantiles is a median, a 95th percentile and a maximum.
type Quantiles struct {
	P50 float64 `json:"p50"`
	P95 float64 `json:"p95"`
	Max float64 `json:"max"`
}

// retuneLog keeps the latest retune measurements of one device.
type retuneLog struct {
	mu                                   sync.Mutex
	n                                    uint64
	set, first, sq, staleMs, staleBlocks []float64
}

func push(s []float64, v float64) []float64 {
	if len(s) >= retuneKeep {
		copy(s, s[1:])
		s = s[:len(s)-1]
	}
	return append(s, v)
}

// add records one finished retune (all intervals known).
func (l *retuneLog) add(set, first, sq time.Duration, staleDur time.Duration, staleBlocks int) {
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	l.mu.Lock()
	l.n++
	l.set = push(l.set, ms(set))
	l.first = push(l.first, ms(first))
	l.sq = push(l.sq, ms(sq))
	l.staleMs = push(l.staleMs, ms(staleDur))
	l.staleBlocks = push(l.staleBlocks, float64(staleBlocks))
	l.mu.Unlock()
}

func quantiles(v []float64) Quantiles {
	if len(v) == 0 {
		return Quantiles{}
	}
	s := slices.Clone(v)
	slices.Sort(s)
	at := func(q float64) float64 { return s[min(len(s)-1, int(q*float64(len(s))))] }
	return Quantiles{P50: at(0.5), P95: at(0.95), Max: s[len(s)-1]}
}

// snapshot returns the statistics, nil before the first measured retune.
func (l *retuneLog) snapshot() *RetuneStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n == 0 {
		return nil
	}
	return &RetuneStats{Count: l.n, SetCenter: quantiles(l.set), FirstValid: quantiles(l.first), Squelch: quantiles(l.sq),
		StaleMs: quantiles(l.staleMs), StaleBlocks: quantiles(l.staleBlocks)}
}

// retuneTrack is the pipeline goroutine's state while one retune is being measured.
type retuneTrack struct {
	pending     bool          // a retune started and its first valid block has not come
	waitSq      bool          // first valid block seen; the channels are not measuring yet
	setDur      time.Duration // SetCenter duration
	setEnd      time.Time     // when SetCenter returned
	validAt     time.Time     // first block kept
	firstDur    time.Duration
	staleDur    time.Duration
	staleBlocks int
}
