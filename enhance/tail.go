package enhance

import "math"

// DefaultTailS is how much audio before a squelch close is dropped.
const DefaultTailS = 0.03

// Tail is the squelch-tail eliminator: it delays audio and gate
// by D (30 ms) and mutes a sample when the gate reaches 0 within the D that
// follows it, so the noise between the carrier dropping and the squelch
// noticing (the "kssh") never comes out. The mute ramps over 2 ms. Openings
// are untouched: the zeros lie before the ramp, not after.
type Tail struct {
	audio, gate []float32
	pos         int
	n           int64 // samples seen
	lastZero    int64 // index of the last gate == 0 (−∞ at start)
	mute        float32
	step        float32
}

// NewTail returns an eliminator dropping tailS seconds (0 = 30 ms) at rate.
func NewTail(rate, tailS float64) (*Tail, error) {
	if tailS == 0 {
		tailS = DefaultTailS
	}
	d := int(math.Round(rate * tailS))
	if !(rate >= 1000) || math.IsInf(rate, 0) || d < 1 {
		return nil, ErrInvalidParameter
	}
	return &Tail{audio: make([]float32, d), gate: make([]float32, d), lastZero: math.MinInt64 / 2,
		step: float32(1 / (0.002 * rate))}, nil
}

// Latency returns the delay in samples.
func (t *Tail) Latency() int { return len(t.audio) }

// Reset clears the delay line.
func (t *Tail) Reset() {
	clear(t.audio)
	clear(t.gate)
	t.pos, t.n, t.lastZero, t.mute = 0, 0, math.MinInt64/2, 0
}

// Process multiplies audio by the gate, delays both by Latency and applies the
// tail mute, in place. gate must be as long as audio.
func (t *Tail) Process(audio, gate []float32) {
	d := int64(len(t.audio))
	pos, n, lz, m := t.pos, t.n, t.lastZero, t.mute
	for i, a := range audio {
		g := gate[i]
		if g == 0 {
			lz = n
		}
		oa, og := t.audio[pos], t.gate[pos]
		t.audio[pos], t.gate[pos] = a, g
		if pos++; pos == len(t.audio) {
			pos = 0
		}
		// The sample leaving now is n−d; mute it if a zero followed it. The
		// mute ramps, except while the gate is shut anyway (so an opening is
		// never ramped twice).
		target := float32(1)
		if lz > n-d {
			target = 0
		}
		switch {
		case og == 0:
			m = target
		case m > target:
			m = max(m-t.step, target)
		case m < target:
			m = min(m+t.step, target)
		}
		audio[i] = oa * og * m
		n++
	}
	t.pos, t.n, t.lastZero, t.mute = pos, n, lz, m
}
