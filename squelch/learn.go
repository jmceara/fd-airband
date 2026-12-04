package squelch

import (
	"math"
	"time"
)

// Learn starts sampling the channel for d (0 = 10 s), which the operator
// asserts is quiet. At the end the open threshold becomes the 99.9th
// percentile of what was seen plus 3 dB — SNR in auto/snr mode (auto stops
// re-tuning: the operator anchored it), dBFS in level mode — and an
// EventLearned carries it. The squelch keeps working meanwhile.
func (s *Squelch) Learn(d time.Duration) {
	if d <= 0 {
		d = DefaultLearnFor
	}
	s.learnLeft = d
	s.learnHist.reset()
}

// Learning reports whether a Learn is in progress.
func (s *Squelch) Learning() bool { return s.learnLeft > 0 }

func (s *Squelch) learnStep(now time.Duration) {
	m := s.snrDB
	if s.cfg.Mode == Level {
		m = s.LevelDBFS()
	}
	s.learnHist.add(m)
	if s.learnLeft -= blockDur; s.learnLeft > 0 {
		return
	}
	q, ok := s.learnHist.quantile(learnQuant)
	if !ok {
		return
	}
	v := q + learnMargin
	if s.cfg.Mode != Level {
		v = min(max(v, 3), 30)
		s.tuned = true
	}
	s.baseDB = v
	s.emit(Event{Kind: EventLearned, At: now, ValueDB: v})
}

// histogram counts dB values in 0.25 dB bins over [histLo, histHi); values
// outside are clamped to the end bins.
type histogram struct {
	bins  [histBins]uint32
	total uint32
}

const (
	histLo   = -160.0
	histHi   = 60.0
	histStep = 0.25
	histBins = int((histHi - histLo) / histStep)
)

func (h *histogram) reset() { *h = histogram{} }

func (h *histogram) add(db float64) {
	i := int(math.Floor((db - histLo) / histStep))
	h.bins[min(max(i, 0), histBins-1)]++
	h.total++
}

// quantile returns the upper edge of the bin holding the q-quantile.
func (h *histogram) quantile(q float64) (float64, bool) {
	if h.total == 0 {
		return 0, false
	}
	want := uint32(math.Ceil(q * float64(h.total)))
	var c uint32
	for i, n := range h.bins {
		if c += n; c >= want {
			return histLo + float64(i+1)*histStep, true
		}
	}
	return histHi, true
}
