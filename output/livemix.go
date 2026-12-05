package output

import (
	"encoding/binary"
	"math"

	"github.com/jmceara/fd-airband/audio"
)

// LiveMix constants: the same values as the browser's mixer core.
const (
	// LiveMixRate is the sample rate of the mixed stereo stream.
	LiveMixRate = 16000

	liveMixPrebuffer = 0.2 // seconds queued before a transmission starts to play
	liveMixMaxQueue  = 1.2 // seconds; beyond this the oldest audio is skipped
	liveMixHold      = 0.4 // seconds a priority channel keeps ducking after its audio ends
	liveMixMaster    = 0.9
)

// LiveMixInput is how one followed channel sounds in a LiveMix.
type LiveMixInput struct {
	Gain     float64 // linear, 0..1
	Pan      float64 // -1 (left) .. 1 (right)
	Priority bool    // ducks the others while it is heard
}

type liveVoice struct {
	in      LiveMixInput
	rate    int
	buf     []float32
	w       int     // samples written (absolute)
	r       float64 // read position (absolute)
	primed  bool
	curGain float64
	hold    float64
}

// LiveMix turns the live frames of several channels into one continuous
// interleaved stereo stream at LiveMixRate, silent while nobody talks. It is
// the server side of the browser mixer, for players that cannot run it (a
// phone with the screen off). Not safe for concurrent use.
type LiveMix struct {
	voices map[uint16]*liveVoice
	duckDB float64
	duck   float64
	dec    audio.ADPCMDecoder
	pcm    []int16
	acc    []float64
}

// NewLiveMix returns an empty mix.
func NewLiveMix() *LiveMix { return &LiveMix{voices: map[uint16]*liveVoice{}, duck: 1} }

// Set replaces the channels of the mix, keyed by the chIdx of their frames,
// and the ducking depth in dB (0 = no ducking). Audio already queued for a
// channel that stays is kept.
func (m *LiveMix) Set(inputs map[uint16]LiveMixInput, duckDB float64) {
	for idx := range m.voices {
		if _, ok := inputs[idx]; !ok {
			delete(m.voices, idx)
		}
	}
	for idx, in := range inputs {
		v := m.voices[idx]
		if v == nil {
			v = &liveVoice{}
			m.voices[idx] = v
		}
		v.in = in
	}
	m.duckDB = max(0, duckDB)
}

// Push queues one frame produced by a LiveHub; unknown or malformed frames
// are ignored.
func (m *LiveMix) Push(f []byte) {
	if len(f) < LiveHeaderLen || f[0] != LiveFrameVersion {
		return
	}
	v := m.voices[binary.LittleEndian.Uint16(f[2:])]
	rate := int(binary.LittleEndian.Uint16(f[8:])) * 100
	if v == nil || rate <= 0 {
		return
	}
	payload := f[LiveHeaderLen:]
	m.pcm = m.pcm[:0]
	switch f[1] {
	case CodecADPCM:
		m.dec.SetState(audio.ADPCMState{Predictor: int16(binary.LittleEndian.Uint16(f[12:])), Index: min(f[14], 88)})
		m.pcm = m.dec.Decode(m.pcm, payload, 2*len(payload))
	case CodecPCM16:
		for i := 0; i+1 < len(payload); i += 2 {
			m.pcm = append(m.pcm, int16(binary.LittleEndian.Uint16(payload[i:])))
		}
	default:
		return
	}
	if rate != v.rate {
		v.rate, v.w, v.r, v.primed = rate, 0, 0, false
		v.buf = make([]float32, int(float64(rate)*(liveMixMaxQueue+0.8)))
	}
	if f[10]&LiveFlagFirst != 0 && float64(v.w)-v.r <= 1 {
		v.primed = false
	}
	for _, s := range m.pcm {
		v.buf[v.w%len(v.buf)] = float32(s) / 32768
		v.w++
	}
	if over := float64(v.w) - v.r - float64(v.rate)*liveMixMaxQueue; over > 0 {
		v.r += over
	}
}

// Mix fills dst (interleaved left, right; even length) with the next samples.
func (m *LiveMix) Mix(dst []int16) {
	n := len(dst) / 2
	if n == 0 {
		return
	}
	dt := float64(n) / LiveMixRate
	prio := false
	for _, v := range m.voices {
		if v.rate == 0 {
			continue
		}
		queued := float64(v.w) - v.r
		if !v.primed && queued >= float64(v.rate)*liveMixPrebuffer {
			v.primed = true
		}
		if v.primed && queued <= 1 {
			v.primed = false
		}
		if v.primed {
			v.hold = liveMixHold
		} else if v.hold > 0 {
			v.hold -= dt
		}
		if v.in.Priority && v.hold > 0 {
			prio = true
		}
	}
	target := 1.0
	if prio {
		target = math.Pow(10, -m.duckDB/20)
	}
	tc := 0.4 // slow release
	if target < m.duck {
		tc = 0.02 // fast attack
	}
	m.duck += (target - m.duck) * (1 - math.Exp(-dt/tc))

	if cap(m.acc) < 2*n {
		m.acc = make([]float64, 2*n)
	}
	acc := m.acc[:2*n]
	clear(acc)
	for _, v := range m.voices {
		if !v.primed {
			continue
		}
		g1 := v.in.Gain * liveMixMaster
		if !v.in.Priority {
			g1 *= m.duck
		}
		g0 := v.curGain
		pan := max(-1, min(1, v.in.Pan))
		l, r := min(1, 1-pan), min(1, 1+pan)
		step := float64(v.rate) / LiveMixRate
		pos := v.r
		ramp := min(n, LiveMixRate/100) // 10 ms: a change never clicks
		for i := range n {
			i0 := int(pos)
			if i0+1 >= v.w {
				v.primed = false
				pos = max(pos, float64(v.w-1))
				break
			}
			fr := pos - float64(i0)
			s := float64(v.buf[i0%len(v.buf)])*(1-fr) + float64(v.buf[(i0+1)%len(v.buf)])*fr
			s *= g0 + (g1-g0)*min(1, float64(i)/float64(ramp))
			acc[2*i] += s * l
			acc[2*i+1] += s * r
			pos += step
		}
		v.r, v.curGain = pos, g1
	}
	for i, s := range acc {
		dst[i] = int16(max(-32768, min(32767, math.Round(s*32767))))
	}
}
