package demod

import "math"

// atan2f is a float32 atan2 with a degree-11 odd minimax polynomial for
// atan on [−1, 1] (max error ≈ 1e-5 rad), about 5× cheaper than math.Atan2
// on the A72. atan2f(0, 0) = 0.
func atan2f(y, x float32) float32 {
	ax, ay := x, y
	if ax < 0 {
		ax = -ax
	}
	if ay < 0 {
		ay = -ay
	}
	if ax == 0 && ay == 0 {
		return 0
	}
	var z float32
	swap := ay > ax
	if swap {
		z = ax / ay
	} else {
		z = ay / ax
	}
	z2 := z * z
	r := z * (0.99997726 + z2*(-0.33262347+z2*(0.19354346+z2*(-0.11643287+z2*(0.05265332+z2*-0.01172120)))))
	if swap {
		r = math.Pi/2 - r
	}
	if x < 0 {
		r = math.Pi - r
	}
	if y < 0 {
		r = -r
	}
	return r
}

// sinTableBits sizes the oscillator table (1024 entries per turn).
const sinTableBits = 10

// sinTable holds sin over one turn plus a guard entry for interpolation.
var sinTable = func() [1<<sinTableBits + 1]float32 {
	var t [1<<sinTableBits + 1]float32
	for i := range t {
		t[i] = float32(math.Sin(2 * math.Pi * float64(i) / (1 << sinTableBits)))
	}
	return t
}()

// sincosTurn returns sin and cos of 2π·u for a 32-bit phase u (one turn = 2^32),
// by linear interpolation in sinTable (max error ≈ 5e-6).
func sincosTurn(u uint32) (s, c float32) {
	const shift = 32 - sinTableBits
	const fracScale = 1.0 / (1 << shift)
	i := u >> shift
	f := float32(u&(1<<shift-1)) * fracScale
	s = sinTable[i] + f*(sinTable[i+1]-sinTable[i])
	j := (u + 1<<30) >> shift // cos = sin(+quarter turn)
	f2 := float32((u+1<<30)&(1<<shift-1)) * fracScale
	c = sinTable[j] + f2*(sinTable[j+1]-sinTable[j])
	return s, c
}
