package fingerprint

import (
	"math"
	"math/rand"
	"testing"
)

const rate = 8000

// bulletin synthesises a voice-like signal: one tone burst of a given frequency per "word" (0.5 s on, 0.5 s off).
// words[i] picks the frequency; noiseAmp adds white noise (a different reception of the same broadcast).
func bulletin(words []int, noiseAmp float64, seed int64, lead int) []float32 {
	rng := rand.New(rand.NewSource(seed))
	freqs := []float64{500, 650, 1000, 1200, 1800, 2100, 2800, 3100}
	var out []float32
	for i := 0; i < lead; i++ {
		out = append(out, float32(noiseAmp*rng.NormFloat64()))
	}
	for _, w := range words {
		f := freqs[w%len(freqs)]
		for n := 0; n < rate; n++ {
			var s float64
			if n < rate/2 {
				env := 0.5 * (1 - math.Cos(2*math.Pi*float64(n)/float64(rate/2)))
				s = 0.5 * env * math.Sin(2*math.Pi*f*float64(n)/rate)
				s += 0.25 * env * math.Sin(2*math.Pi*f*1.7*float64(n)/rate)
			}
			out = append(out, float32(s+noiseAmp*rng.NormFloat64()))
		}
	}
	return out
}

func fp(t *testing.T, audio []float32) FP {
	t.Helper()
	b := NewBuilder(rate)
	for i := 0; i < len(audio); i += 999 { // odd block sizes, as the recorder delivers them
		b.Feed(audio[i:min(i+999, len(audio))])
	}
	f := b.Finish()
	if f == nil {
		t.Fatal("no fingerprint")
	}
	return f
}

var text = []int{0, 3, 5, 1, 7, 2, 6, 4, 0, 5, 3, 1, 6, 2, 7, 4, 1, 3, 5, 0, 2, 6, 4, 7, 3, 1, 5, 2} // 28 s

func TestMatch_SameBulletinWithDifferentNoiseAndStart(t *testing.T) {
	a := fp(t, bulletin(text, 0.02, 1, 0))
	b := fp(t, bulletin(text, 0.05, 2, 1500)) // noisier, opened 0.19 s earlier
	if !Match(a, b) {
		t.Error("the same bulletin received twice does not match")
	}
}

func TestMatch_NewInformationLetterDoesNot(t *testing.T) {
	a := fp(t, bulletin(text, 0.03, 1, 0))
	other := append([]int(nil), text...)
	other[4], other[5] = 4, 0 // one second of speech differs ("information bravo" -> "information charlie")
	if Match(a, fp(t, bulletin(other, 0.03, 2, 0))) {
		t.Error("a bulletin with a changed word matched the old one")
	}
}

func TestMatch_DifferentBulletinsAndLengths(t *testing.T) {
	a := fp(t, bulletin(text, 0.03, 1, 0))
	rev := make([]int, len(text))
	for i, w := range text {
		rev[len(text)-1-i] = w
	}
	if Match(a, fp(t, bulletin(rev, 0.03, 3, 0))) {
		t.Error("a different bulletin matched")
	}
	if Match(a, fp(t, bulletin(text[:20], 0.03, 4, 0))) {
		t.Error("a bulletin of another length matched")
	}
}

func TestFinish_ShortTransmissionHasNone(t *testing.T) {
	b := NewBuilder(rate)
	b.Feed(bulletin(text[:4], 0.01, 1, 0)) // 4 s
	if b.Finish() != nil {
		t.Error("a 4 s transmission is not a bulletin")
	}
}

func TestMemory_RepeatPointsAtTheOriginal(t *testing.T) {
	m := NewMemory(3)
	a := fp(t, bulletin(text, 0.03, 1, 0))
	if _, rep := m.Check(a, "first"); rep {
		t.Fatal("the first is never a repeat")
	}
	orig, rep := m.Check(fp(t, bulletin(text, 0.04, 2, 400)), "second")
	if !rep || orig != "first" {
		t.Errorf("repeat %v of %v", rep, orig)
	}
	if _, rep := m.Check(nil, "x"); rep {
		t.Error("nil is never a repeat")
	}
	for i := 0; i < 5; i++ { // a bounded memory forgets the oldest
		other := append([]int(nil), text...)
		other[0], other[1], other[2] = i, i+1, i+2
		m.Check(fp(t, bulletin(other[:24], 0.03, int64(10+i), 0)), i)
	}
	if len(m.items) > 3 {
		t.Errorf("%d remembered", len(m.items))
	}
}
