package enhance

import "math"

// Limiter is the soft limiter / compressor: a peak envelope
// (attack 1 ms, release 100 ms) drives a 4:1 compressor above ThresholdDB
// (default −6 dBFS), gain recomputed every 8 samples, and a soft clipper
// keeps every sample inside ±1 (linear up to 0.9, tanh knee above).
type Limiter struct {
	att, rel float32
	thr      float32
	expo     float64 // 1/ratio − 1
	env      float32
	gain     float32
	n        int
}

// Limiter defaults.
const (
	DefaultLimiterDB    = -6
	DefaultLimiterRatio = 4
	limiterAttackS      = 0.001
	limiterReleaseS     = 0.1
	limiterGroup        = 8
	clipKnee            = 0.9
)

// NewLimiter returns a limiter at rate samples/s.
func NewLimiter(rate float64) (*Limiter, error) {
	if !(rate >= 1000) || math.IsInf(rate, 0) {
		return nil, ErrInvalidParameter
	}
	return &Limiter{
		att:  float32(1 - math.Exp(-1/(limiterAttackS*rate))),
		rel:  float32(1 - math.Exp(-1/(limiterReleaseS*rate))),
		thr:  float32(math.Pow(10, DefaultLimiterDB/20.0)),
		expo: 1.0/DefaultLimiterRatio - 1,
		gain: 1,
	}, nil
}

// Reset clears the envelope.
func (l *Limiter) Reset() { l.env, l.gain, l.n = 0, 1, 0 }

// Process limits x in place.
func (l *Limiter) Process(x []float32) {
	env, g, n := l.env, l.gain, l.n
	for i, v := range x {
		a := v
		if a < 0 {
			a = -a
		}
		if a > env {
			env += l.att * (a - env)
		} else {
			env += l.rel * (a - env)
		}
		if n++; n == limiterGroup {
			n = 0
			if env > l.thr {
				g = float32(math.Pow(float64(env/l.thr), l.expo))
			} else {
				g = 1
			}
		}
		x[i] = softClip(v * g)
	}
	l.env, l.gain, l.n = env, g, n
}

func softClip(v float32) float32 {
	switch {
	case v > clipKnee:
		return clipKnee + (1-clipKnee)*float32(math.Tanh(float64((v-clipKnee)/(1-clipKnee))))
	case v < -clipKnee:
		return -clipKnee - (1-clipKnee)*float32(math.Tanh(float64((-v-clipKnee)/(1-clipKnee))))
	}
	return v
}
