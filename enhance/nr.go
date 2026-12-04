package enhance

import (
	"math"

	"git.jonis.com.br/jmaurin/fd-sdr/dsp/fft"
)

// NRStrength selects the noise reduction (airband.json "nr").
type NRStrength uint8

const (
	// NRLight is the default: gain floor −8 dB, no over-subtraction.
	NRLight NRStrength = iota
	// NROff bypasses it (no cost, no latency).
	NROff
	// NRMedium: floor −12 dB, over-subtraction 1.5.
	NRMedium
	// NRStrong: floor −18 dB, over-subtraction 2.
	NRStrong
)

// ParseNR maps "light" (or ""), "off", "medium", "strong".
func ParseNR(s string) (NRStrength, bool) {
	switch s {
	case "", "light":
		return NRLight, true
	case "off":
		return NROff, true
	case "medium":
		return NRMedium, true
	case "strong":
		return NRStrong, true
	}
	return 0, false
}

// NR frame size: 256 points with 50 % overlap (16 ms latency at 16 kHz).
const (
	NRFrame      = 256
	nrHop        = NRFrame / 2
	nrBins       = NRFrame/2 + 1
	nrDD         = 0.98  // decision-directed smoothing (Ephraim–Malah)
	nrPowSmooth  = 0.7   // per-bin power smoothing over frames
	nrRisePerSec = 1.5   // dB/s the noise estimate may rise
	nrNoiseFloor = 1e-12 // keeps the ratios finite on digital silence
	// nrNoiseBias lifts the minimum-tracked noise (it sits below the mean
	// noise power) by 3 dB; measured on white noise, it brings the reduction
	// from −4.8/−7.6/−10.0 dB to −6.1/−8.9/−11.7 dB (light/medium/strong).
	nrNoiseBias = 2
)

// NR is single-channel noise reduction by a Wiener gain with a
// decision-directed a-priori SNR (Y. Ephraim, D. Malah, IEEE TASSP 32(6),
// 1984, light version) over a 256-point STFT with √Hann analysis and
// synthesis windows (perfect reconstruction at 50 % overlap). The noise
// spectrum is tracked per bin by continuous minimum tracking: it falls at
// once to a lower smoothed power and rises at most 1.5 dB/s (then ×2 for the
// bias of tracking a minimum), so speech
// (bursty) never becomes "noise" while a slowly changing floor is followed.
// It runs on audio after the squelch decision, so it can never open it.
type NR struct {
	strength  NRStrength
	floor     float32
	over      float32
	rise      float32
	plan      *fft.RealPlan
	win       [NRFrame]float32
	winOut    [NRFrame]float32 // win/NRFrame: synthesis window and inverse FFT scale
	frame     [NRFrame]float32
	in        [nrHop]float32
	out       [nrHop]float32
	ola       [NRFrame]float32
	buf       [NRFrame]float32
	spec      [nrBins]complex64
	pow       [nrBins]float32
	noise     [nrBins]float32
	prevClean [nrBins]float32 // |G·X|² of the previous frame
	idx       int
	frames    int
}

// NewNR returns a noise reducer at rate samples/s.
func NewNR(rate float64, strength NRStrength) (*NR, error) {
	if !(rate >= 4000) || math.IsInf(rate, 0) || strength > NRStrong {
		return nil, ErrInvalidParameter
	}
	p, err := fft.NewRealPlan(NRFrame)
	if err != nil {
		return nil, err
	}
	n := &NR{strength: strength, plan: p}
	floorDB, over := -8.0, 1.0
	switch strength {
	case NRMedium:
		floorDB, over = -12, 1.5
	case NRStrong:
		floorDB, over = -18, 2
	}
	n.floor = float32(math.Pow(10, floorDB/20))
	n.over = float32(over)
	frameRate := rate / nrHop
	n.rise = float32(math.Pow(10, nrRisePerSec/10/frameRate))
	for i := range n.win {
		// √(periodic Hann); its square sums to 1 at 50 % overlap.
		n.win[i] = float32(math.Sin(math.Pi * float64(i) / NRFrame))
		n.winOut[i] = n.win[i] * (1.0 / NRFrame)
	}
	return n, nil
}

// Latency returns the delay the reducer adds, in samples (0 when off).
func (n *NR) Latency() int {
	if n.strength == NROff {
		return 0
	}
	return NRFrame
}

// Reset clears the buffers and the noise estimate.
func (n *NR) Reset() {
	s, f, o, r, p, w, wo := n.strength, n.floor, n.over, n.rise, n.plan, n.win, n.winOut
	*n = NR{strength: s, floor: f, over: o, rise: r, plan: p, win: w, winOut: wo}
}

// Process reduces the noise of x in place; the output is delayed by Latency.
func (n *NR) Process(x []float32) {
	if n.strength == NROff {
		return
	}
	for len(x) > 0 {
		// Swap a run up to the end of the hop: the input goes in, the
		// output of the previous frame comes out.
		k := min(len(x), nrHop-n.idx)
		in, out := n.in[n.idx:n.idx+k], n.out[n.idx:n.idx+k]
		for i, v := range x[:k] {
			x[i], in[i] = out[i], v
		}
		x = x[k:]
		if n.idx += k; n.idx == nrHop {
			n.idx = 0
			n.frameStep()
		}
	}
}

func (n *NR) frameStep() {
	// Slide the analysis frame by one hop.
	copy(n.frame[:nrHop], n.frame[nrHop:])
	copy(n.frame[nrHop:], n.in[:])
	buf := &n.buf
	for i, v := range n.frame {
		buf[i] = v * n.win[i]
	}
	n.plan.Forward(n.spec[:], buf[:])
	first := n.frames == 0
	n.frames++
	over, rise, floor := n.over*nrNoiseBias, n.rise, n.floor
	for k, c := range n.spec {
		p := real(c)*real(c) + imag(c)*imag(c)
		pw, nz := n.pow[k], n.noise[k]
		if first {
			pw = p
			nz = max(p, nrNoiseFloor)
		} else {
			pw += (1 - nrPowSmooth) * (p - pw)
		}
		if pw < nz {
			nz = max(pw, nrNoiseFloor)
		} else {
			nz *= rise
		}
		n.pow[k], n.noise[k] = pw, nz
		// Wiener gain prio/(1+prio) of the decision-directed a-priori SNR
		// prio = nrDD·prevClean/D + (1−nrDD)·max(p/D − 1, 0), D = nz·over:
		// with A = prio·D it is A/(D+A), one division per bin.
		d := nz * over
		a := nrDD*n.prevClean[k] + (1-nrDD)*max(p-d, 0)
		g := a / (d + a)
		if g < floor {
			g = floor
		}
		n.spec[k] = complex(real(c)*g, imag(c)*g)
		n.prevClean[k] = g * g * p
	}
	n.plan.Inverse(buf[:], n.spec[:])
	for i := range n.ola {
		n.ola[i] += buf[i] * n.winOut[i]
	}
	copy(n.out[:], n.ola[:nrHop])
	copy(n.ola[:nrHop], n.ola[nrHop:])
	clear(n.ola[nrHop:])
}
