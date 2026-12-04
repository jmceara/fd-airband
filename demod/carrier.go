package demod

import (
	"math"
	"slices"

	"git.jonis.com.br/jmaurin/fd-sdr/dsp"
	"git.jonis.com.br/jmaurin/fd-sdr/dsp/fft"
	"git.jonis.com.br/jmaurin/fd-sdr/dsp/simd"
)

// Offset-carrier (climax) detector parameters. A 256-point Hann FFT every
// other 256-sample frame, 16 frames averaged per analysis (0.5 s at 16 kS/s).
const (
	carrierFFT      = 256
	carrierSkip     = 2  // analyse one frame in carrierSkip
	carrierAverage  = 16 // analysed frames per decision
	carrierPeakDB   = 20 // a carrier stands this far above the median bin
	carrierPairDB   = 15 // the weaker carrier is at most this far below the stronger
	carrierMinSepHz = 1500
	carrierEdgeHz   = 7500 // ignore the filter roll-off of the channelizer
	widenAfter      = 2    // consecutive positive decisions before widening
	narrowAfter     = 60   // consecutive negative decisions before narrowing (30 s)
)

// CarrierDetector finds two carriers inside one channel (offset-carrier /
// climax systems, typically ±2.5 to ±7.5 kHz apart). It averages a 256-point
// power spectrum over 0.5 s and looks for two narrow peaks ≥ 20 dB above the
// median bin, at least 1.5 kHz apart, within 15 dB of each other, and not a
// mirrored pair around a third peak (the two sidebands of a tone). Two
// consecutive positive decisions widen; 30 s of negatives narrow again.
type CarrierDetector struct {
	rate     float64
	plan     *fft.Plan
	win      []complex64 // Hann window as complex, for simd.Mul
	frame    []complex64
	pow      []float32
	fill     int
	frameNo  int
	acc      []float32
	frames   int
	sorted   []float32
	pos, neg int
	wide     bool
	spacing  float64
}

// NewCarrierDetector returns a detector at rate samples/s.
func NewCarrierDetector(rate float64) (*CarrierDetector, error) {
	if !(rate > 0) || math.IsInf(rate, 0) {
		return nil, ErrInvalidParameter
	}
	p, err := fft.NewPlan(carrierFFT)
	if err != nil {
		return nil, err
	}
	w := make([]complex64, carrierFFT)
	for i, v := range dsp.WindowHann.Coefficients(carrierFFT) {
		w[i] = complex(v, 0)
	}
	return &CarrierDetector{rate: rate, plan: p, win: w, frame: make([]complex64, carrierFFT),
		pow: make([]float32, carrierFFT), acc: make([]float32, carrierFFT),
		sorted: make([]float32, carrierFFT)}, nil
}

// Wide reports whether two carriers were found (the channel filter should
// open to ±8 kHz).
func (d *CarrierDetector) Wide() bool { return d.wide }

// SpacingHz returns the spacing of the last detected carrier pair.
func (d *CarrierDetector) SpacingHz() float64 { return d.spacing }

// Reset forgets the averages and the decision.
func (d *CarrierDetector) Reset() {
	d.fill, d.frameNo, d.frames, d.pos, d.neg, d.wide, d.spacing = 0, 0, 0, 0, 0, false, 0
	clear(d.acc)
}

// Process feeds channel samples.
func (d *CarrierDetector) Process(x []complex64) {
	for len(x) > 0 {
		k := min(len(x), carrierFFT-d.fill)
		if d.frameNo%carrierSkip == 0 {
			copy(d.frame[d.fill:], x[:k])
		}
		d.fill += k
		x = x[k:]
		if d.fill < carrierFFT {
			continue
		}
		d.fill = 0
		if d.frameNo%carrierSkip == 0 {
			d.analyseFrame()
		}
		d.frameNo++
	}
}

func (d *CarrierDetector) analyseFrame() {
	f := d.frame
	simd.Mul(f, f, d.win)
	d.plan.Forward(f, f)
	simd.Power(d.pow, f, 1)
	acc := d.acc[:len(d.pow)]
	for i, p := range d.pow {
		acc[i] += p
	}
	d.frames++
	if d.frames < carrierAverage {
		return
	}
	found := d.decide()
	clear(d.acc)
	d.frames = 0
	if found {
		d.pos, d.neg = d.pos+1, 0
		if d.pos >= widenAfter {
			d.wide = true
		}
	} else {
		d.pos, d.neg = 0, d.neg+1
		if d.neg >= narrowAfter {
			d.wide = false
		}
	}
}

func (d *CarrierDetector) binHz(k int) float64 {
	if k >= carrierFFT/2 {
		k -= carrierFFT
	}
	return float64(k) * d.rate / carrierFFT
}

func (d *CarrierDetector) isPeak(k int, floor float32) bool {
	p := d.acc[k]
	l, r := d.acc[(k+carrierFFT-1)%carrierFFT], d.acc[(k+1)%carrierFFT]
	return p > floor && p >= l && p >= r && math.Abs(d.binHz(k)) <= carrierEdgeHz
}

// decide looks for a carrier pair in the averaged spectrum.
func (d *CarrierDetector) decide() bool {
	copy(d.sorted, d.acc)
	slices.Sort(d.sorted)
	median := d.sorted[carrierFFT/2]
	floor := median * float32(math.Pow(10, carrierPeakDB/10.0))
	minSep := int(math.Ceil(carrierMinSepHz * carrierFFT / d.rate))
	k1, k2 := -1, -1
	for k := range carrierFFT {
		if d.isPeak(k, floor) && (k1 < 0 || d.acc[k] > d.acc[k1]) {
			k1 = k
		}
	}
	if k1 < 0 {
		return false
	}
	for k := range carrierFFT {
		if binDist(k, k1) >= minSep && d.isPeak(k, floor) && (k2 < 0 || d.acc[k] > d.acc[k2]) {
			k2 = k
		}
	}
	if k2 < 0 || d.acc[k2] < d.acc[k1]*float32(math.Pow(10, -carrierPairDB/10.0)) {
		return false
	}
	// A tone's two sidebands mirror around the carrier: k2 is then matched by
	// a peak of similar power at 2·k1 − k2.
	m := ((2*k1-k2)%carrierFFT + carrierFFT) % carrierFFT
	for dk := -1; dk <= 1; dk++ {
		j := (m + dk + carrierFFT) % carrierFFT
		if d.acc[j] > d.acc[k2]/4 {
			return false
		}
	}
	d.spacing = math.Abs(d.binHz(k1) - d.binHz(k2))
	return true
}

func binDist(a, b int) int {
	d := a - b
	if d < 0 {
		d = -d
	}
	return min(d, carrierFFT-d)
}
