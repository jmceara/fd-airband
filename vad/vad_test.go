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

// judgeMin is judge with a minimum audio time.
func judgeMin(x []float32, ms int) bool {
	d := New(rate)
	d.SetMinAudio(ms)
	d.Start()
	for i := 0; i < len(x); i += 128 {
		d.Feed(x[i:min(i+128, len(x))])
	}
	return d.Stop()
}

// A short burst that sounds like speech is a voice only when no minimum is set; a long one is a voice either way; the
// minimum survives the next Start (the detector is reused for every opening).
func TestVAD_MinAudio(t *testing.T) {
	g := siggen.New(rate, 5)
	// speech over a noise floor, as on the air: the gate is open all through (exact silence would be skipped, not counted)
	short := noise(g, rate*4/10, -45) // 0.4 s
	g.Speech(short, 0, 0.3)
	long := noise(g, 2*rate, -45)
	g.Speech(long, 0, 0.3)
	if !judgeMin(short, 0) || !judgeMin(long, 0) {
		t.Fatal("the synthetic speech is not taken for a voice even without a minimum")
	}
	if judgeMin(short, 1500) {
		t.Error("0.4 s kept with a 1.5 s minimum")
	}
	if !judgeMin(long, 1500) {
		t.Error("2 s of speech dropped with a 1.5 s minimum")
	}
	if judgeMin(long, 5000) {
		t.Error("2 s kept with a 5 s minimum")
	}
	d := New(rate)
	d.SetMinAudio(1500)
	for range 2 { // the second opening must still have the minimum
		d.Start()
		for i := 0; i < len(short); i += 128 {
			d.Feed(short[i:min(i+128, len(short))])
		}
		if d.Stop() {
			t.Error("a short opening kept after a restart")
		}
	}
}

// Under 300 ms nothing can be judged and the opening is kept, unless a minimum says it is too short.
func TestVAD_MinAudioOverridesUndecided(t *testing.T) {
	g := siggen.New(rate, 6)
	x := noise(g, rate/4, -20)
	if !judgeMin(x, 0) {
		t.Fatal("a 250 ms opening was judged with no minimum")
	}
	if judgeMin(x, 1000) {
		t.Error("a 250 ms opening kept with a 1 s minimum")
	}
}

// A short opening (under 1.5 s) needs a stronger rhythm than a long one: speech passes, steady-level noise with the
// odd jump does not, while the same noise in a long opening is judged by the ordinary rule.
func TestVAD_ShortOpeningNeedsStrongerRhythm(t *testing.T) {
	g := siggen.New(rate, 6)
	speech := noise(g, rate*8/10, -45) // 0.8 s
	g.Speech(speech, 0, 0.3)
	if !judgeMin(speech, 240) {
		t.Fatal("0.8 s of speech dropped")
	}
	// 0.8 s of noise with 6 dB steps in 3 of its 40 frames (7 %): the ordinary rule needs 5 jumps, so build one that
	// passes it with 5 jumps in 35 frames (14 %) but is far from the 20 % a short opening needs
	x := noise(g, rate*8/10, -30)
	fr := int(rate * FrameS)
	for _, f := range []int{8, 14, 20, 26, 32} {
		for i := f * fr; i < (f+1)*fr; i++ {
			x[i] *= 3
		}
	}
	d := New(rate)
	d.Start()
	d.Feed(x)
	_, n, _, jumps := d.Counts()
	if got := d.Stop(); got && float64(jumps) < shortJumpShare*float64(n) {
		t.Errorf("short noise with %d/%d jumping frames kept", jumps, n)
	}
	// the length is configurable: with the stronger rule off the same short noise is judged by the ordinary rule
	d2 := New(rate)
	d2.SetShortOpen(0)
	d2.Start()
	d2.Feed(x)
	if jumps < int(shortJumpShare*float64(n)) && !d2.Stop() {
		t.Error("with the short-opening rule off, the ordinary rule must decide")
	}
}
