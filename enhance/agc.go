package enhance

import "math"

// agcGroup is the number of samples per gain computation.
const agcGroup = 8

// AGC is the audio AGC of the voice chain (attack 5 ms, decay
// 300 ms, target −18 dBFS). It follows the mean |x| with a fast attack and a
// slow decay and computes target/level once per group of 8 samples, like
// dsp.AGC, but ramps the gain linearly across the group instead of stepping
// it: a stepped gain is a 2 kHz "zipper" at 16 kHz, a tone the adaptive notch
// would chase.
type AGC struct {
	target           float32
	att, dec         float32
	minG, maxG       float32
	level            float32
	gain, prev, step float32
	n                int
	primed           bool
}

// NewAGC returns an AGC at rate samples/s with the given target mean |x|,
// time constants (seconds) and gain bounds (linear).
func NewAGC(rate float64, target float32, attackS, decayS float64, minGain, maxGain float32) (*AGC, error) {
	if !(rate >= 1000) || math.IsInf(rate, 0) || !(target > 0 && target <= 1) ||
		!(attackS*rate >= 1) || !(decayS*rate >= 1) || !(minGain > 0 && minGain <= maxGain) ||
		math.IsInf(float64(maxGain), 0) {
		return nil, ErrInvalidParameter
	}
	return &AGC{target: target, att: float32(1 - math.Exp(-1/(attackS*rate))),
		dec: float32(1 - math.Exp(-1/(decayS*rate))), minG: minGain, maxG: maxGain,
		gain: maxGain, prev: maxGain}, nil
}

// Gain returns the gain at the end of the last call.
func (a *AGC) Gain() float32 { return a.gain }

// Reset forgets the level; the next sample seeds it.
func (a *AGC) Reset() {
	a.level, a.primed, a.n = 0, false, 0
	a.gain, a.prev, a.step = a.maxG, a.maxG, 0
}

func (a *AGC) gainOf(l float32) float32 {
	if l > 0 {
		return min(max(a.target/l, a.minG), a.maxG)
	}
	return a.maxG
}

// Process applies the AGC to x in place.
func (a *AGC) Process(x []float32) {
	if len(x) == 0 {
		return
	}
	if !a.primed {
		v := x[0]
		if v < 0 {
			v = -v
		}
		a.level, a.primed = v, true
		a.gain = a.gainOf(v)
		a.prev, a.step = a.gain, 0
	}
	l, g, st, n := a.level, a.prev, a.step, a.n
	for i, v := range x {
		m := v
		if m < 0 {
			m = -m
		}
		if m > l {
			l += a.att * (m - l)
		} else {
			l += a.dec * (m - l)
		}
		x[i] = v * g
		g += st
		if n++; n == agcGroup {
			n = 0
			next := a.gainOf(l)
			st = (next - g) / agcGroup
		}
	}
	a.level, a.prev, a.step, a.n = l, g, st, n
	a.gain = g
}
