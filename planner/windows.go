// Package planner decides how the enabled channels are received with the
// dongles available: it covers the channels with the fewest tuner
// windows (greedy interval cover, optimal in one dimension), gives each window
// a dongle when there are enough, otherwise lets the remaining dongles scan
// window groups, and runs the per-dongle scan schedule (dwell, hold while a
// squelch is open, max hold, priority revisit). The planner only decides; the
// engine retunes. Plans are plain data, serialisable for GET /plan and the UI.
package planner

import (
	"cmp"
	"math"
	"slices"
	"strings"
)

// Channel is one enabled channel to cover.
type Channel struct {
	ID       string `json:"id"`
	FreqHz   int64  `json:"freq_hz"`
	Priority bool   `json:"priority"`
	// Diversity asks for a second dongle (another antenna) on the channel's window when one is left over.
	Diversity bool `json:"diversity,omitempty"`
}

// Window is one tuner setting and the channels it receives at once.
type Window struct {
	CentreHz int64    `json:"centre_hz"`
	LoHz     int64    `json:"lo_hz"` // lowest channel edge
	HiHz     int64    `json:"hi_hz"` // highest channel edge
	Channels []string `json:"channels"`
	Priority bool     `json:"priority"`
}

// geometry is the usable band of a tuner: channel edges must lie within
// ±half of the centre and outside ±guard of it (the DC spike of zero-IF tuners).
type geometry struct {
	half  int64 // half the usable span
	guard int64 // DC guard
	width int64 // channel width (the channelizer output band)
}

func (g geometry) edges(f int64) (lo, hi int64) { return f - g.width/2, f + g.width/2 }

// fits reports whether centre c receives every channel of fs (sorted).
func (g geometry) fits(c int64, fs []int64) bool {
	lo, _ := g.edges(fs[0])
	_, hi := g.edges(fs[len(fs)-1])
	if lo < c-g.half || hi > c+g.half {
		return false
	}
	for _, f := range fs {
		l, h := g.edges(f)
		if h > c-g.guard && l < c+g.guard {
			return false
		}
	}
	return true
}

// place returns the centre for the channels fs (sorted) closest to the middle
// of their span, or false when none exists.
func (g geometry) place(fs []int64) (int64, bool) {
	lo, _ := g.edges(fs[0])
	_, hi := g.edges(fs[len(fs)-1])
	mid := lo + (hi-lo)/2
	if g.fits(mid, fs) {
		return mid, true
	}
	// The only places worth trying sit just outside a channel's DC zone.
	best, found := int64(0), false
	for _, f := range fs {
		l, h := g.edges(f)
		for _, c := range []int64{l - g.guard, h + g.guard} {
			if g.fits(c, fs) && (!found || abs(c-mid) < abs(best-mid)) {
				best, found = c, true
			}
		}
	}
	return best, found
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

// windows covers chs with the fewest windows: sort by frequency, open a
// window at the lowest uncovered channel and take every channel whose band
// fits in the span; if the DC guard leaves no valid centre, give up the
// highest channels one by one (a single channel always fits, tuned off-centre).
func windows(chs []Channel, g geometry) []Window {
	cs := slices.Clone(chs)
	slices.SortStableFunc(cs, func(a, b Channel) int {
		return cmp.Or(cmp.Compare(a.FreqHz, b.FreqHz), strings.Compare(a.ID, b.ID))
	})
	var out []Window
	fs := make([]int64, 0, len(cs))
	for i := 0; i < len(cs); {
		lo, _ := g.edges(cs[i].FreqHz)
		j := i
		for j < len(cs) {
			if _, hi := g.edges(cs[j].FreqHz); hi-lo > 2*g.half {
				break
			}
			j++
		}
		for ; j > i; j-- {
			fs = fs[:0]
			for _, c := range cs[i:j] {
				fs = append(fs, c.FreqHz)
			}
			if c, ok := g.place(fs); ok {
				w := Window{CentreHz: c, LoHz: lo}
				_, w.HiHz = g.edges(cs[j-1].FreqHz)
				for _, ch := range cs[i:j] {
					w.Channels = append(w.Channels, ch.ID)
					w.Priority = w.Priority || ch.Priority
				}
				out = append(out, w)
				break
			}
		}
		if j == i { // unreachable: one channel always fits; guard anyway
			j = i + 1
		}
		i = j
	}
	return out
}

// usableHalfSpan returns half of 0.8 × the sample rate.
func usableHalfSpan(sampleRate int, fraction float64) int64 {
	return int64(math.Floor(float64(sampleRate) * fraction / 2))
}
