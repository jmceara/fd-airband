// Package siggen generates deterministic synthetic channel signals for the
// voice-chain tests: AM carriers with tones, selective fading, offset
// carriers, whistles, impulses and complex Gaussian noise, plus the
// measurement helpers the tests share (power, tone fit, SINAD).
//
// Everything is seeded: the same seed gives the same samples on every
// platform. All levels are in dBFS with full scale 1.0 (|x| = 1).
package siggen

import (
	"math"
	"math/rand/v2"
)

// Gen adds signal components into complex baseband buffers at Rate samples/s.
type Gen struct {
	Rate float64
	rng  *rand.Rand
}

// New returns a generator at rate samples/s with a fixed seed.
func New(rate float64, seed uint64) *Gen {
	return &Gen{Rate: rate, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

// DB converts dB to a linear amplitude ratio.
func DB(db float64) float64 { return math.Pow(10, db/20) }

// Noise adds complex Gaussian noise of total power powerDB dBFS (I and Q each
// carry half of it).
func (g *Gen) Noise(dst []complex64, powerDB float64) {
	s := math.Sqrt(math.Pow(10, powerDB/10) / 2)
	for i := range dst {
		dst[i] += complex(float32(g.rng.NormFloat64()*s), float32(g.rng.NormFloat64()*s))
	}
}

// Norm returns one standard normal variate (for tests that need raw draws).
func (g *Gen) Norm() float64 { return g.rng.NormFloat64() }

// Exp returns one unit-mean exponential variate.
func (g *Gen) Exp() float64 { return g.rng.ExpFloat64() }

// Carrier adds an unmodulated carrier of amplitude amp at offsetHz.
func (g *Gen) Carrier(dst []complex64, offsetHz, amp float64) {
	g.AM(dst, offsetHz, 0, 0, amp, 0, 0)
}

// AM adds a double-sideband AM carrier at offsetHz, amplitude amp, modulated by
// a cosine tone of toneHz with depth (0..1). fadeHz > 0 makes the carrier
// alone fade (selective fading: the sidebands keep their level) with
// carrier gain 1 − fadeDepth·(1 + sin 2π·fadeHz·t)/2.
func (g *Gen) AM(dst []complex64, offsetHz, toneHz, depth, amp, fadeHz, fadeDepth float64) {
	wc := 2 * math.Pi * offsetHz / g.Rate
	wt := 2 * math.Pi * toneHz / g.Rate
	wf := 2 * math.Pi * fadeHz / g.Rate
	for i := range dst {
		t := float64(i)
		c := 1.0
		if fadeHz > 0 {
			c = 1 - fadeDepth*(1+math.Sin(wf*t))/2
		}
		env := amp * (c + depth*math.Cos(wt*t))
		s, co := math.Sincos(wc * t)
		dst[i] += complex(float32(env*co), float32(env*s))
	}
}

// Sidebands adds only the two sidebands of AM (no carrier): amp·cos(2π·toneHz·t)
// mixed to offsetHz. Added to a steady carrier it keys modulation on and off.
func (g *Gen) Sidebands(dst []complex64, offsetHz, toneHz, amp float64) {
	g.AM(dst, offsetHz, toneHz, 1, amp, 1e-9, 0)
	g.AM(dst, offsetHz, 0, 0, -amp, 0, 0)
}

// VoiceLike adds random in-phase modulation of rms amp to a carrier at offset
// 0 (white Gaussian audio: unpredictable like speech, so neither a notch nor a
// noise reducer should take it for a whistle or for noise).
func (g *Gen) VoiceLike(dst []complex64, amp float64) {
	for i := range dst {
		dst[i] += complex(float32(g.rng.NormFloat64()*amp), 0)
	}
}

// FM adds a constant-envelope FM carrier at offsetHz with a tone of toneHz and
// peak deviation devHz.
func (g *Gen) FM(dst []complex64, offsetHz, toneHz, devHz, amp float64) {
	ph := 0.0
	for i := range dst {
		f := offsetHz + devHz*math.Cos(2*math.Pi*toneHz*float64(i)/g.Rate)
		s, co := math.Sincos(ph)
		dst[i] += complex(float32(amp*co), float32(amp*s))
		ph += 2 * math.Pi * f / g.Rate
	}
}

// Impulses adds one impulse of amplitude amp (random phase) every `every`
// samples starting at `first`, each `width` samples long.
func (g *Gen) Impulses(dst []complex64, first, every, width int, amp float64) {
	for i := first; i < len(dst); i += every {
		ph := g.rng.Float64() * 2 * math.Pi
		s, co := math.Sincos(ph)
		for k := i; k < min(i+width, len(dst)); k++ {
			dst[k] += complex(float32(amp*co), float32(amp*s))
		}
	}
}

// SpeechAt is a deterministic speech-like waveform at time t seconds, peak
// about 1: a voiced buzz (a 130 Hz pitch with a slow vibrato and twelve
// harmonics falling 6 dB per octave) shaped by syllables (about 4 per second)
// grouped in words of 0.7 s with 0.3 s pauses between them. What matters for
// a voice-activity test is what speech has and noise or a steady carrier has
// not: an envelope that comes and goes at the syllable rate, with silences.
func SpeechAt(t float64) float64 {
	word := math.Mod(t, 1.0)
	if word >= 0.7 {
		return 0
	}
	syl := math.Sin(math.Pi * math.Mod(word, 0.7/3) / (0.7 / 3)) // three syllables per word
	env := syl * syl
	f0 := 130 * (1 + 0.05*math.Sin(2*math.Pi*1.3*t))
	var v float64
	for k := 1; k <= 12; k++ {
		v += math.Sin(2*math.Pi*f0*float64(k)*t+float64(k)) / float64(k)
	}
	return env * v / 2.2
}

// Speech adds SpeechAt of amplitude amp, starting at stream time t0 seconds,
// plus a little breath noise (2 % of amp) while the envelope is up.
func (g *Gen) Speech(dst []float32, t0, amp float64) {
	for i := range dst {
		s := SpeechAt(t0 + float64(i)/g.Rate)
		dst[i] += float32(amp * (s + 0.02*g.rng.NormFloat64()*math.Abs(s)))
	}
}

// Power returns the mean |x|² of x.
func Power(x []complex64) float64 {
	var p float64
	for _, v := range x {
		p += float64(real(v))*float64(real(v)) + float64(imag(v))*float64(imag(v))
	}
	return p / float64(max(len(x), 1))
}

// PowerReal returns the mean x² of x.
func PowerReal(x []float32) float64 {
	var p float64
	for _, v := range x {
		p += float64(v) * float64(v)
	}
	return p / float64(max(len(x), 1))
}

// ToneFit fits a + b·cos(ωn) + c·sin(ωn) to x by least squares (ω from
// toneHz at rate) and returns the tone amplitude √(b²+c²) and the residual
// power (mean square of what the fit does not explain, DC excluded).
func ToneFit(x []float32, rate, toneHz float64) (amp, residual float64) {
	w := 2 * math.Pi * toneHz / rate
	// Normal equations of the 3-parameter fit.
	var m [3][3]float64
	var v [3]float64
	for i, s := range x {
		sn, cs := math.Sincos(w * float64(i))
		b := [3]float64{1, cs, sn}
		for r := range 3 {
			for c := range 3 {
				m[r][c] += b[r] * b[c]
			}
			v[r] += b[r] * float64(s)
		}
	}
	p := solve3(m, v)
	var res float64
	for i, s := range x {
		sn, cs := math.Sincos(w * float64(i))
		e := float64(s) - p[0] - p[1]*cs - p[2]*sn
		res += e * e
	}
	return math.Hypot(p[1], p[2]), res / float64(max(len(x), 1))
}

// SINAD returns 10·log10((tone + residual) / residual) of a tone at toneHz.
func SINAD(x []float32, rate, toneHz float64) float64 {
	amp, res := ToneFit(x, rate, toneHz)
	sig := amp * amp / 2
	return 10 * math.Log10((sig+res)/math.Max(res, 1e-30))
}

func solve3(m [3][3]float64, v [3]float64) [3]float64 {
	// Gaussian elimination with partial pivoting.
	for c := range 3 {
		p := c
		for r := c + 1; r < 3; r++ {
			if math.Abs(m[r][c]) > math.Abs(m[p][c]) {
				p = r
			}
		}
		m[c], m[p] = m[p], m[c]
		v[c], v[p] = v[p], v[c]
		for r := c + 1; r < 3; r++ {
			f := m[r][c] / m[c][c]
			for k := c; k < 3; k++ {
				m[r][k] -= f * m[c][k]
			}
			v[r] -= f * v[c]
		}
	}
	var x [3]float64
	for r := 2; r >= 0; r-- {
		s := v[r]
		for k := r + 1; k < 3; k++ {
			s -= m[r][k] * x[k]
		}
		x[r] = s / m[r][r]
	}
	return x
}
