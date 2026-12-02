package vad

import (
	"math"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/internal/siggen"
)

const rate = 8000

func judge(x []float32) bool {
	d := New(rate)
	d.Start()
	for i := 0; i < len(x); i += 128 { // the chain hands blocks of a few ms
		d.Feed(x[i:min(i+128, len(x))])
	}
	return d.Stop()
}

func noise(g *siggen.Gen, n int, db float64) []float32 {
	x := make([]float32, n)
	s := math.Pow(10, db/20)
	for i := range x {
		x[i] = float32(g.Norm() * s)
	}
	return x
}

func TestVAD_RejectsNoiseCarrierAndTone(t *testing.T) {
	g := siggen.New(rate, 3)
	cases := map[string][]float32{}
	cases["noise after the AGC"] = noise(g, 3*rate, -20)
	quiet := noise(g, 3*rate, -75) // an empty strong carrier: its demodulated audio is almost silent
	cases["silent carrier"] = quiet
	ramp := noise(g, 4*rate, -35) // the AGC pulling noise up by 15 dB over a second
	for i := range ramp {
		ramp[i] *= float32(math.Pow(10, min(float64(i)/rate, 1)*15/20))
	}
	cases["noise under a moving gain"] = ramp
	tone := make([]float32, 3*rate)
	for i := range tone {
		tone[i] = float32(0.12 * math.Sin(2*math.Pi*1000*float64(i)/rate))
	}
	cases["steady tone"] = tone
	gated := append(make([]float32, rate/2), noise(g, 2*rate, -20)...) // the gate shut first: skipped
	cases["gated, then noise"] = gated
	for name, x := range cases {
		if judge(x) {
			t.Errorf("%s: taken for a voice", name)
		}
	}
}

func TestVAD_KeepsSpeech(t *testing.T) {
	g := siggen.New(rate, 4)
	clean := make([]float32, 3*rate)
	g.Speech(clean, 0, 0.3)
	if !judge(clean) {
		t.Error("clean speech rejected")
	}
	noisy := noise(g, 3*rate, -30) // speech about 10 dB over the noise
	g.Speech(noisy, 0.35, 0.3)
	if !judge(noisy) {
		t.Error("noisy speech rejected")
	}
	// one word inside a long empty carrier still counts as a voice
	long := noise(g, 8*rate, -45)
	word := make([]float32, rate)
	g.Speech(word, 0, 0.3)
	copy(long[3*rate:], word)
	if !judge(long) {
		t.Error("a word in a long carrier rejected")
	}
	// too short to judge: kept
	if !judge(noise(g, rate/4, -20)) {
		t.Error("a 250 ms opening was judged")
	}
	d := New(rate)
	if !d.Stop() || d.Active() {
		t.Error("a detector never started decides voice")
	}
}

func TestVAD_FeedAllocatesNothing(t *testing.T) {
	d := New(rate)
	d.Start()
	x := make([]float32, 128)
	if a := testing.AllocsPerRun(100, func() { d.Feed(x) }); a != 0 {
		t.Fatalf("%v allocations", a)
	}
}
