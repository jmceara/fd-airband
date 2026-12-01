package audio

import (
	"math"
	"testing"
)

func constant(n int, v float32) []float32 {
	s := make([]float32, n)
	for i := range s {
		s[i] = v
	}
	return s
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-4 }

// Gain and pan per input: a centred input reaches both sides unchanged, a
// hard-panned one reaches one side only, and the sum of inputs adds.
func TestMixer_GainAndPan(t *testing.T) {
	m := NewMixer([]MixInput{{Gain: 1, Pan: 0}, {Gain: DBToGain(-6.0206), Pan: 1}, {Gain: 1, Pan: -0.5}}, 0, 1000)
	m.Push(0, constant(10, 0.2), true)
	m.Push(1, constant(10, 0.4), true)
	m.Push(2, constant(10, 0.1), true)
	out, sound := m.Mix(nil, 10)
	if !sound || len(out) != 20 {
		t.Fatalf("sound=%v len=%d", sound, len(out))
	}
	// L = 0.2 + 0 + 0.1·1 ; R = 0.2 + 0.4·0.5 + 0.1·0.5
	if wantL, wantR := float32(0.3), float32(0.2+0.2+0.05); !near(out[0], wantL) || !near(out[1], wantR) {
		t.Fatalf("frame 0 = (%v, %v), want (%v, %v)", out[0], out[1], wantL, wantR)
	}
}

// A squelched input contributes silence (not its noise); an input with
// nothing queued contributes silence; nothing heard reports no sound.
func TestMixer_SquelchedAndStarvedAreSilent(t *testing.T) {
	m := NewMixer([]MixInput{{Gain: 1}, {Gain: 1}}, 0, 1000)
	m.Push(0, constant(8, 0.5), false)
	out, sound := m.Mix(nil, 8)
	if sound {
		t.Fatal("a squelched input made sound")
	}
	for _, v := range out {
		if v != 0 {
			t.Fatalf("output %v, want silence", v)
		}
	}
	if m.Buffered(0) != 0 {
		t.Fatalf("squelched samples were not consumed: %d left", m.Buffered(0))
	}
}

// While the priority input is heard the others fall by the ducking depth;
// they come back to unity a few pulls after it stops.
func TestMixer_PriorityDucking(t *testing.T) {
	m := NewMixer([]MixInput{{Gain: 1, Priority: true}, {Gain: 1}}, 20, 10000)
	const n = 160
	m.Push(1, constant(n, 0.5), true)
	out, _ := m.Mix(nil, n)
	if !near(out[2*(n-1)], 0.5) {
		t.Fatalf("undocked level %v, want 0.5", out[2*(n-1)])
	}
	m.Push(0, constant(n, 0.0001), true)
	m.Push(1, constant(n, 0.5), true)
	out, _ = m.Mix(out, n)
	if got := out[2*(n-1)] - 0.0001; !near(got, 0.05) {
		t.Fatalf("ducked level %v, want 0.05 (−20 dB)", got)
	}
	level := float32(0)
	for range 60 {
		m.Push(1, constant(n, 0.5), true)
		out, _ = m.Mix(out, n)
		level = out[2*(n-1)]
	}
	if !near(level, 0.5) {
		t.Fatalf("level after release %v, want 0.5", level)
	}
}

// A producer ahead of the clock loses its oldest samples: the queue is bounded.
func TestMixer_QueueBounded(t *testing.T) {
	m := NewMixer([]MixInput{{Gain: 1}}, 0, 100)
	for range 50 {
		m.Push(0, constant(40, 0.1), true)
	}
	if b := m.Buffered(0); b != 100 {
		t.Fatalf("buffered %d, want 100", b)
	}
	m.Skip(30)
	if b := m.Buffered(0); b != 70 {
		t.Fatalf("buffered after skip %d, want 70", b)
	}
}

func TestDownmix(t *testing.T) {
	got := Downmix(nil, []float32{1, 0, 0.5, 0.5, -1, 1})
	want := []float32{0.5, 0.5, 0}
	for i := range want {
		if !near(got[i], want[i]) {
			t.Fatalf("Downmix = %v, want %v", got, want)
		}
	}
}
