// Package enhance holds the optional voice enhancements of the airband chain:
// IQ noise blanker, adaptive notch, noise reduction, limiter,
// presence EQ and squelch-tail elimination, plus the real-valued biquad the
// audio filters are built from. Every stage works in place on float32 audio
// (or complex64 IQ for the blanker), allocates only in its constructor and is
// deterministic.
package enhance

import (
	"errors"
	"math"
)

// ErrInvalidParameter is returned by constructors given a value outside its range.
var ErrInvalidParameter = errors.New("enhance: invalid parameter")

// Biquad is a second-order IIR section in transposed direct form II with
// coefficients normalised by a0 (R. Bristow-Johnson, "Audio EQ Cookbook").
// The state is kept in float64 so low cut-offs at 16 kHz stay stable.
type Biquad struct {
	b0, b1, b2, a1, a2 float64
	z1, z2             float64
}

func validBiquad(rate, f0, q float64) bool {
	return rate > 0 && !math.IsInf(rate, 0) && f0 > 0 && f0 < rate/2 && q > 0
}

// NewLowpass returns a 2nd-order low-pass at f0 Hz with quality q.
func NewLowpass(rate, f0, q float64) (*Biquad, error) {
	if !validBiquad(rate, f0, q) {
		return nil, ErrInvalidParameter
	}
	w := 2 * math.Pi * f0 / rate
	s, c := math.Sincos(w)
	al := s / (2 * q)
	return normalise((1-c)/2, 1-c, (1-c)/2, 1+al, -2*c, 1-al), nil
}

// NewHighpass returns a 2nd-order high-pass at f0 Hz with quality q.
func NewHighpass(rate, f0, q float64) (*Biquad, error) {
	if !validBiquad(rate, f0, q) {
		return nil, ErrInvalidParameter
	}
	w := 2 * math.Pi * f0 / rate
	s, c := math.Sincos(w)
	al := s / (2 * q)
	return normalise((1+c)/2, -(1 + c), (1+c)/2, 1+al, -2*c, 1-al), nil
}

// NewPeaking returns a peaking EQ at f0 Hz with quality q and gainDB.
func NewPeaking(rate, f0, q, gainDB float64) (*Biquad, error) {
	if !validBiquad(rate, f0, q) || math.IsNaN(gainDB) || math.Abs(gainDB) > 40 {
		return nil, ErrInvalidParameter
	}
	a := math.Pow(10, gainDB/40)
	w := 2 * math.Pi * f0 / rate
	s, c := math.Sincos(w)
	al := s / (2 * q)
	return normalise(1+al*a, -2*c, 1-al*a, 1+al/a, -2*c, 1-al/a), nil
}

func normalise(b0, b1, b2, a0, a1, a2 float64) *Biquad {
	return &Biquad{b0: b0 / a0, b1: b1 / a0, b2: b2 / a0, a1: a1 / a0, a2: a2 / a0}
}

// Reset clears the state.
func (f *Biquad) Reset() { f.z1, f.z2 = 0, 0 }

// Process filters x in place.
func (f *Biquad) Process(x []float32) {
	b0, b1, b2, a1, a2 := f.b0, f.b1, f.b2, f.a1, f.a2
	z1, z2 := f.z1, f.z2
	for i, v := range x {
		in := float64(v)
		y := b0*in + z1
		z1 = b1*in - a1*y + z2
		z2 = b2*in - a2*y
		x[i] = float32(y)
	}
	f.z1, f.z2 = Flush(z1), Flush(z2)
}

// Flush returns 0 for |v| < 1e-30 so decaying state never reaches the
// subnormal range (subnormal arithmetic is ~100× slower on x86 and A72).
// Called once per block: from 1e-30 a stable pole needs far more than one
// block to decay to 1e-308.
func Flush(v float64) float64 {
	if v > -1e-30 && v < 1e-30 {
		return 0
	}
	return v
}

// ResponseDB returns the magnitude response in dB at f Hz for rate.
func (f *Biquad) ResponseDB(rate, hz float64) float64 {
	w := 2 * math.Pi * hz / rate
	z1 := complex(math.Cos(w), -math.Sin(w))
	z2 := z1 * z1
	num := complex(f.b0, 0) + complex(f.b1, 0)*z1 + complex(f.b2, 0)*z2
	den := 1 + complex(f.a1, 0)*z1 + complex(f.a2, 0)*z2
	return 20 * math.Log10(cmplxAbs(num/den))
}

func cmplxAbs(z complex128) float64 { return math.Hypot(real(z), imag(z)) }

// Butterworth Q values of the two sections of a 4th-order filter.
const (
	butterQ1 = 0.5411961001461969
	butterQ2 = 1.3065629648763766
)

// BandPass is the 300–3000 Hz voice band-pass of the chain: a 4th-order
// Butterworth high-pass followed by a 4th-order Butterworth low-pass.
type BandPass struct {
	s [4]*Biquad
}

// NewBandPass returns a band-pass from lowHz to highHz at rate.
func NewBandPass(rate, lowHz, highHz float64) (*BandPass, error) {
	if !(lowHz > 0 && highHz > lowHz && highHz < rate/2) {
		return nil, ErrInvalidParameter
	}
	h1, _ := NewHighpass(rate, lowHz, butterQ1)
	h2, _ := NewHighpass(rate, lowHz, butterQ2)
	l1, _ := NewLowpass(rate, highHz, butterQ1)
	l2, _ := NewLowpass(rate, highHz, butterQ2)
	return &BandPass{s: [4]*Biquad{h1, h2, l1, l2}}, nil
}

// Process filters x in place.
func (b *BandPass) Process(x []float32) {
	for _, s := range b.s {
		s.Process(x)
	}
}

// Reset clears the state.
func (b *BandPass) Reset() {
	for _, s := range b.s {
		s.Reset()
	}
}

// ResponseDB returns the magnitude response in dB at hz.
func (b *BandPass) ResponseDB(rate, hz float64) float64 {
	var db float64
	for _, s := range b.s {
		db += s.ResponseDB(rate, hz)
	}
	return db
}
