package audio

import "math"

// MixInput is one channel inside a Mixer.
type MixInput struct {
	Gain     float32 // linear amplitude factor (1 = unity)
	Pan      float32 // -1 left .. 0 centre .. 1 right
	Priority bool    // while it is heard, the other inputs are ducked
}

// Mixer sums several mono inputs into one interleaved stereo stream with a
// gain and a pan per input and priority ducking. It is pure
// DSP with no clock: the caller pushes each input's samples as they arrive
// and pulls n output frames when they are due; an input with nothing queued
// contributes silence. Not safe for concurrent use.
//
// Pan is a linear balance with unity at the centre: left gain
// min(1, 1-pan), right gain min(1, 1+pan) — a centred input passes unchanged
// to both sides and a hard-panned one reaches one side only.
type Mixer struct {
	in      []mixIn
	duck    float32 // linear gain applied to non-priority inputs while ducked
	maxBuf  int
	release float32 // per-pull fraction of the way back to unity after ducking
}

type mixIn struct {
	MixInput
	l, r float32
	buf  []float32
	head int
	cur  float32 // current ducking gain (1 = not ducked)
}

// NewMixer returns a mixer of the given inputs. duckDB is the ducking depth
// (0 = off); maxBuf bounds each input's queue in samples (older ones are
// dropped when a producer runs ahead of the clock).
func NewMixer(inputs []MixInput, duckDB float64, maxBuf int) *Mixer {
	m := &Mixer{in: make([]mixIn, len(inputs)), duck: 1, maxBuf: max(maxBuf, 1), release: 0.15}
	if duckDB > 0 {
		m.duck = float32(math.Pow(10, -duckDB/20))
	}
	for i, c := range inputs {
		p := min(max(c.Pan, -1), 1)
		m.in[i] = mixIn{MixInput: c, l: min(1, 1-p) * c.Gain, r: min(1, 1+p) * c.Gain, cur: 1}
	}
	return m
}

// Inputs is the number of inputs.
func (m *Mixer) Inputs() int { return len(m.in) }

// Buffered is the number of samples queued for input i.
func (m *Mixer) Buffered(i int) int { return len(m.in[i].buf) - m.in[i].head }

// Push queues samples for input i; audible false queues as much silence
// (a squelched channel contributes nothing, not its noise).
func (m *Mixer) Push(i int, samples []float32, audible bool) {
	c := &m.in[i]
	if c.head > 0 && c.head >= len(c.buf)/2 {
		n := copy(c.buf, c.buf[c.head:])
		c.buf, c.head = c.buf[:n], 0
	}
	if audible {
		c.buf = append(c.buf, samples...)
	} else {
		for range samples {
			c.buf = append(c.buf, 0)
		}
	}
	if over := len(c.buf) - c.head - m.maxBuf; over > 0 {
		c.head += over
	}
}

// Mix writes n interleaved stereo frames into dst (grown as needed) and
// reports whether any input contributed sound. While a priority input is
// heard the other inputs fall to the ducking gain within this pull, and
// climb back over a few pulls after it stops.
func (m *Mixer) Mix(dst []float32, n int) ([]float32, bool) {
	if cap(dst) < 2*n {
		dst = make([]float32, 2*n)
	}
	dst = dst[:2*n]
	clear(dst)
	ducked := false
	for i := range m.in {
		c := &m.in[i]
		if c.Priority && hasSound(c.window(n)) {
			ducked = true
			break
		}
	}
	sound := false
	for i := range m.in {
		c := &m.in[i]
		w := c.window(n)
		target := float32(1)
		if ducked && !c.Priority {
			target = m.duck
		}
		start := c.cur
		end := target
		if target > start {
			end = start + (target-start)*m.release
			if target-end < 1e-3 {
				end = target
			}
		}
		c.cur = end
		if len(w) == 0 {
			continue
		}
		step := (end - start) / float32(n)
		g := start
		for k, s := range w {
			if s != 0 {
				sound = true
			}
			g += step
			dst[2*k] += s * c.l * g
			dst[2*k+1] += s * c.r * g
		}
		c.head += len(w)
	}
	for k, s := range dst {
		dst[k] = min(max(s, -1), 1)
	}
	return dst, sound
}

// Skip drops up to n queued samples of every input without mixing them.
func (m *Mixer) Skip(n int) {
	for i := range m.in {
		c := &m.in[i]
		c.head += len(c.window(n))
		c.cur = 1
	}
}

// window is up to n queued samples of the input, not consumed.
func (c *mixIn) window(n int) []float32 {
	return c.buf[c.head:min(c.head+n, len(c.buf))]
}

func hasSound(s []float32) bool {
	for _, v := range s {
		if v != 0 {
			return true
		}
	}
	return false
}

// Downmix writes the mono average of interleaved stereo src into dst.
func Downmix(dst, src []float32) []float32 {
	dst = dst[:0]
	for k := 0; k+1 < len(src); k += 2 {
		dst = append(dst, (src[k]+src[k+1])/2)
	}
	return dst
}

// DBToGain converts decibels to a linear amplitude factor.
func DBToGain(db float64) float32 { return float32(math.Pow(10, db/20)) }
