package enhance

import "math"

// Blanker is the IQ impulse noise blanker (ignition, pulse noise near
// airports). It tracks the mean power of the channel (τ = 20 ms, impulses
// excluded) and zeroes every sample whose power exceeds ThresholdDB above
// it, plus the next HoldSamples (the channel filter spreads a pulse over a
// few samples). Voice AM never peaks more than ~6 dB over its mean power, and
// Gaussian noise exceeds 12 dB once in ~10⁷ samples, so the default leaves
// both alone.
type Blanker struct {
	alpha  float32
	thr    float32
	hold   int
	left   int
	mean   float32
	primed bool
	count  int // samples blanked since construction (for metrics/tests)
}

// Blanker defaults.
const (
	DefaultBlankerDB   = 12
	DefaultBlankerHold = 3
	blankerTauS        = 0.02
)

// NewBlanker returns a blanker at rate samples/s; thresholdDB 0 and hold 0
// take the defaults.
func NewBlanker(rate, thresholdDB float64, hold int) (*Blanker, error) {
	if thresholdDB == 0 {
		thresholdDB = DefaultBlankerDB
	}
	if hold == 0 {
		hold = DefaultBlankerHold
	}
	if !(rate > 0) || math.IsInf(rate, 0) || !(thresholdDB > 3) || hold < 0 || rate*blankerTauS < 1 {
		return nil, ErrInvalidParameter
	}
	return &Blanker{alpha: float32(1 - math.Exp(-1/(blankerTauS*rate))),
		thr: float32(math.Pow(10, thresholdDB/10)), hold: hold}, nil
}

// Blanked returns how many samples were zeroed so far.
func (b *Blanker) Blanked() int { return b.count }

// Reset forgets the mean.
func (b *Blanker) Reset() { b.mean, b.primed, b.left = 0, false, 0 }

// Process blanks x in place.
func (b *Blanker) Process(x []complex64) {
	m, a, thr, left := b.mean, b.alpha, b.thr, b.left
	if !b.primed && len(x) > 0 {
		m = real(x[0])*real(x[0]) + imag(x[0])*imag(x[0])
		b.primed = true
	}
	for i, v := range x {
		p := real(v)*real(v) + imag(v)*imag(v)
		if p > thr*m {
			left = b.hold + 1
		}
		if left > 0 {
			left--
			x[i] = 0
			b.count++
			continue
		}
		m += a * (p - m)
	}
	b.mean, b.left = m, left
}
