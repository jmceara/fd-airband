package demod

import "math"

// SyncAMConfig tunes the synchronous AM detector.
type SyncAMConfig struct {
	// LoopBWHz is the PLL noise bandwidth B_L once locked (default 25 Hz).
	LoopBWHz float64
	// MaxOffsetHz bounds the frequency the loop may pull to (default 3000 Hz).
	MaxOffsetHz float64
	// CarrierLPHz is the corner of the two one-pole low-passes that strip the
	// modulation from the phase detector input (default 100 Hz).
	CarrierLPHz float64
}

// DefaultSyncAMConfig is the configuration used when a field is zero.
var DefaultSyncAMConfig = SyncAMConfig{LoopBWHz: 25, MaxOffsetHz: 3000, CarrierLPHz: 100}

// SyncAM is a synchronous AM detector: a second-order (type 2) PLL locks a
// local oscillator to the carrier and the output is the in-phase component of
// the signal mixed down by it (Lyons, Understanding DSP, ch. 13). Unlike the
// envelope it stays linear when the carrier fades below the sidebands
// (selective fading) and it ignores a quadrature interferer.
//
// The phase detector works on the mixed signal low-passed twice at
// CarrierLPHz, so speech never reaches the loop; a frequency-locked loop term
// (phase difference of that low-passed carrier over one sample) assists the
// pull-in from offsets of hundreds of Hz and fades out once locked. Gains
// follow ζ = 0.707: α = 2ζω_nT, β = (ω_nT)², ω_n = 2·B_L/(ζ + 1/(4ζ)).
type SyncAM struct {
	rate       float64
	alpha      float64 // proportional gain
	beta       float64 // integral gain
	fll        float64 // frequency-assist gain
	maxW       float64 // |freq| bound, rad/sample
	lpA        float32
	phase      uint32  // oscillator phase, one turn = 2^32
	freq       float64 // loop frequency, rad/sample
	l1, l2     complex64
	count      int
	lockMetric float64 // smoothed cos(phase error)
}

// NewSyncAM returns a detector at rate samples/s; zero fields of cfg take
// DefaultSyncAMConfig.
func NewSyncAM(rate float64, cfg SyncAMConfig) (*SyncAM, error) {
	if cfg.LoopBWHz == 0 {
		cfg.LoopBWHz = DefaultSyncAMConfig.LoopBWHz
	}
	if cfg.MaxOffsetHz == 0 {
		cfg.MaxOffsetHz = DefaultSyncAMConfig.MaxOffsetHz
	}
	if cfg.CarrierLPHz == 0 {
		cfg.CarrierLPHz = DefaultSyncAMConfig.CarrierLPHz
	}
	if !(rate > 0) || math.IsInf(rate, 0) || !(cfg.LoopBWHz > 0) || cfg.LoopBWHz > rate/20 ||
		!(cfg.MaxOffsetHz > 0) || cfg.MaxOffsetHz >= rate/2 ||
		!(cfg.CarrierLPHz > cfg.LoopBWHz) || cfg.CarrierLPHz >= rate/4 {
		return nil, ErrInvalidParameter
	}
	const zeta = 0.7071067811865476
	// B_L = (ω_n/2)(ζ + 1/(4ζ)) with B_L in Hz and ω_n in rad/s.
	wnT := 2 * cfg.LoopBWHz / (zeta + 1/(4*zeta)) / rate
	s := &SyncAM{
		rate:  rate,
		alpha: 2 * zeta * wnT,
		beta:  wnT * wnT,
		fll:   wnT,
		maxW:  2 * math.Pi * cfg.MaxOffsetHz / rate,
		lpA:   float32(1 - math.Exp(-2*math.Pi*cfg.CarrierLPHz/rate)),
	}
	return s, nil
}

// Reset unlocks the loop and clears the state.
func (s *SyncAM) Reset() {
	s.phase, s.freq, s.l1, s.l2, s.lockMetric, s.count = 0, 0, 0, 0, 0, 0
}

// OffsetHz returns the carrier offset the loop is tracking.
func (s *SyncAM) OffsetHz() float64 { return s.freq * s.rate / (2 * math.Pi) }

// Locked reports whether the loop has held its phase near zero lately
// (smoothed cos of the phase error above 0.9).
func (s *SyncAM) Locked() bool { return s.lockMetric > 0.9 }

// radToTurn converts radians to the 32-bit phase scale.
const radToTurn = (1 << 32) / (2 * math.Pi)

// loopDecim is the number of samples per loop update. The loop bandwidth
// (25 Hz) and the carrier low-pass (100 Hz) are far below rate/loopDecim, so
// updating the error every 4th sample changes nothing measurable and saves
// three quarters of the atan2 calls.
const loopDecim = 4

// Process demodulates src into dst and returns min(len(dst), len(src)).
func (s *SyncAM) Process(dst []float32, src []complex64) int {
	n := min(len(dst), len(src))
	ph, fr := s.phase, s.freq
	l1, l2 := s.l1, s.l2
	a := s.lpA
	lm := s.lockMetric
	k := s.count
	step := uint32(int32(fr * radToTurn))
	for i, x := range src[:n] {
		sn, cs := sincosTurn(ph)
		y := x * complex(cs, -sn) // mix down by e^(−jφ)
		dst[i] = real(y)
		p := l2
		l1 += complex(a, 0) * (y - l1)
		l2 += complex(a, 0) * (l1 - l2)
		ph += step
		if k++; k < loopDecim {
			continue
		}
		k = 0
		// Phase error of the carrier; the FLL term is the carrier rotation
		// over one sample, both from the modulation-free low-passed phasor.
		e := float64(atan2f(imag(l2), real(l2)))
		d := l2 * complex(real(p), -imag(p))
		fe := float64(atan2f(imag(d), real(d)))
		lm += 0.004 * (1 - e*e/2 - lm) // ≈ smoothed cos(e)
		fr += loopDecim * (s.beta*e + s.fll*fe)
		fr = max(-s.maxW, min(s.maxW, fr))
		ph += uint32(int32(loopDecim * s.alpha * e * radToTurn))
		step = uint32(int32(fr * radToTurn))
	}
	s.phase, s.freq, s.l1, s.l2, s.lockMetric, s.count = ph, fr, l1, l2, lm, k
	return n
}
