package squelch

import (
	"math"
	"slices"
)

// MinStats estimates the noise power of a channel by minimum statistics
// (R. Martin, "Noise power spectral density estimation based on optimal
// smoothing and minimum statistics", IEEE Trans. Speech Audio Proc. 9(5),
// 2001), reduced to one band: the smoothed power is tracked over a window
// split into sub-windows; the estimate is the smallest sub-window minimum
// times a bias correction. It follows a falling floor within one sub-window
// and a rising one within the whole window.
type MinStats struct {
	perSub int       // updates per sub-window
	mins   []float32 // ring of finished sub-window minima
	next   int
	filled int
	cur    float32 // minimum of the sub-window in progress
	count  int
	bias   float32
}

// MinStatsBias corrects the downward bias of the minimum of the 20 ms
// smoothed power over 3 s of complex Gaussian noise (measured by
// TestMinStats_UnbiasedOnNoise).
const MinStatsBias = 1.16

// NewMinStats returns an estimator over window updates split into subs sub-windows.
func NewMinStats(window, subs int) *MinStats {
	subs = max(subs, 1)
	return &MinStats{perSub: max(window/subs, 1), mins: make([]float32, subs), cur: math.MaxFloat32,
		bias: MinStatsBias}
}

// Reset forgets every minimum.
func (m *MinStats) Reset() {
	m.next, m.filled, m.cur, m.count = 0, 0, math.MaxFloat32, 0
}

// Scale multiplies every minimum kept so far by k (the input moved by a known
// factor, e.g. a receiver gain step), so the estimate follows at once instead
// of waiting for a whole window.
func (m *MinStats) Scale(k float32) {
	if m.cur != math.MaxFloat32 {
		m.cur *= k
	}
	for i := range m.mins[:m.filled] {
		m.mins[i] *= k
	}
}

// Update feeds one smoothed power value.
func (m *MinStats) Update(p float32) {
	m.cur = min(m.cur, p)
	if m.count++; m.count < m.perSub {
		return
	}
	m.mins[m.next] = m.cur
	m.next = (m.next + 1) % len(m.mins)
	m.filled = min(m.filled+1, len(m.mins))
	m.cur, m.count = math.MaxFloat32, 0
}

// Value returns the noise estimate (0 before the first update).
func (m *MinStats) Value() float32 {
	v := m.cur
	for _, x := range m.mins[:m.filled] {
		v = min(v, x)
	}
	if v == math.MaxFloat32 {
		return 0
	}
	return v * m.bias
}

// RTLBirdieStepHz is the spacing of the RTL-SDR reference-clock harmonics.
const RTLBirdieStepHz = 28.8e6

// RTLBirdies returns the harmonics of the 28.8 MHz RTL-SDR crystal inside
// [loHz, hiHz] (e.g. 115.2 and 144.0 MHz around the airband).
func RTLBirdies(loHz, hiHz float64) []float64 {
	var out []float64
	for n := math.Ceil(loHz / RTLBirdieStepHz); n*RTLBirdieStepHz <= hiHz; n++ {
		out = append(out, n*RTLBirdieStepHz)
	}
	return out
}

// BirdieMask marks the bins of a spectrum (centreHz, binHz, n bins in FFT
// order: bin 0 at the centre, the upper half negative) within guardHz of one of
// the birdie frequencies. mask must have n entries; it is overwritten.
func BirdieMask(mask []bool, centreHz, binHz float64, birdies []float64, guardHz float64) {
	n := len(mask)
	for k := range mask {
		kk := k
		if kk >= n/2 {
			kk -= n
		}
		f := centreHz + float64(kk)*binHz
		mask[k] = false
		for _, b := range birdies {
			if math.Abs(f-b) <= guardHz+binHz/2 {
				mask[k] = true
				break
			}
		}
	}
}

// NeighborNoise turns the channelizer bins just outside a channel into a
// noise power for the squelch: the median of the bins not masked as birdies
// (median, so a neighbouring transmission or a spur in some bins does not lift
// it), scaled by `scale` (bins → channel bandwidth). It keeps its own scratch
// so the call does not allocate after the first use at a given size.
type NeighborNoise struct {
	scratch []float32
}

// Estimate returns the scaled median of power[i] where mask is nil or
// mask[i] is false; 0 when no bin is left.
func (n *NeighborNoise) Estimate(power []float32, mask []bool, scale float32) float32 {
	s := n.scratch[:0]
	for i, p := range power {
		if mask == nil || !mask[i] {
			s = append(s, p)
		}
	}
	n.scratch = s
	if len(s) == 0 {
		return 0
	}
	slices.Sort(s)
	return s[len(s)/2] * scale
}

// BirdieTracker finds stationary spurs automatically: a bin that stays ≥ 10 dB
// above the median bin in ≥ 95 % of the updates (exponential memory of 200
// updates) is marked. A continuous real carrier (ATIS) may be marked too; the
// mask only removes bins from the noise estimate, so that is harmless.
type BirdieTracker struct {
	persist []float32
	mask    []bool
	sorted  []float32
	updates int
}

const (
	birdieAboveDB = 10
	birdieMemory  = 200
	birdieShare   = 0.95
)

// NewBirdieTracker returns a tracker for n bins.
func NewBirdieTracker(n int) *BirdieTracker {
	return &BirdieTracker{persist: make([]float32, n), mask: make([]bool, n), sorted: make([]float32, n)}
}

// Update feeds one power spectrum (len = the n of the constructor).
func (b *BirdieTracker) Update(power []float32) {
	copy(b.sorted, power)
	slices.Sort(b.sorted)
	lim := b.sorted[len(b.sorted)/2] * float32(math.Pow(10, birdieAboveDB/10.0))
	const a = 1.0 / birdieMemory
	b.updates++
	for i, p := range power {
		v := float32(0)
		if p >= lim {
			v = 1
		}
		b.persist[i] += a * (v - b.persist[i])
		b.mask[i] = b.updates >= birdieMemory && b.persist[i] >= birdieShare
	}
}

// Mask returns the bins currently marked (shared; valid until the next Update).
func (b *BirdieTracker) Mask() []bool { return b.mask }
