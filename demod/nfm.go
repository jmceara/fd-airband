package demod

import "math"

// DefaultNFMDeviationHz is the peak deviation mapped to full scale.
const DefaultNFMDeviationHz = 5000

// NFM is a narrow-FM quadrature discriminator: y[n] = arg(x[n]·x*[n−1])
// scaled so that a deviation of DeviationHz gives ±1.
type NFM struct {
	gain float32
	prev complex64
}

// NewNFM returns a discriminator at rate samples/s; deviationHz 0 selects
// DefaultNFMDeviationHz.
func NewNFM(rate, deviationHz float64) (*NFM, error) {
	if deviationHz == 0 {
		deviationHz = DefaultNFMDeviationHz
	}
	if !(rate > 0) || math.IsInf(rate, 0) || !(deviationHz > 0) || deviationHz >= rate/2 {
		return nil, ErrInvalidParameter
	}
	return &NFM{gain: float32(rate / (2 * math.Pi * deviationHz))}, nil
}

// Reset forgets the previous sample.
func (f *NFM) Reset() { f.prev = 0 }

// Process demodulates src into dst and returns min(len(dst), len(src)).
func (f *NFM) Process(dst []float32, src []complex64) int {
	n := min(len(dst), len(src))
	p := f.prev
	for i, x := range src[:n] {
		d := x * complex(real(p), -imag(p))
		dst[i] = atan2f(imag(d), real(d)) * f.gain
		p = x
	}
	f.prev = p
	return n
}
