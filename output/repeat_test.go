package output

import (
	"math"
	"math/rand"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
)

// bulletin is a voice-like signal: a tone burst per word, 0.5 s on and 0.5 s off.
func bulletin(words []int, noise float64, seed int64) []float32 {
	rng := rand.New(rand.NewSource(seed))
	freqs := []float64{500, 650, 1000, 1200, 1800, 2100, 2800, 3100}
	var out []float32
	for _, w := range words {
		for n := 0; n < 8000; n++ {
			var s float64
			if n < 4000 {
				s = 0.4 * math.Sin(2*math.Pi*freqs[w%8]*float64(n)/8000)
			}
			out = append(out, float32(s+noise*rng.NormFloat64()))
		}
	}
	return out
}

var atisWords = []int{0, 3, 5, 1, 7, 2, 6, 4, 0, 5, 3, 1, 6, 2, 7, 4, 1, 3, 5, 0}

type repeatRig struct {
	r       *Recorder
	sink    *recSink
	mu      sync.Mutex
	repeats [][2]Recording
}

func newRepeatRig(t *testing.T, skip func(string) bool) *repeatRig {
	g := &repeatRig{}
	o := RecorderOptions{SkipRepeats: skip, OnRepeat: func(rep, orig Recording) {
		g.mu.Lock()
		g.repeats = append(g.repeats, [2]Recording{rep, orig})
		g.mu.Unlock()
	}}
	g.r, g.sink = newRec(t, config.FileOut{PerTransmission: true, Format: "wav"}, o)
	return g
}

// send records one transmission of audio on src starting at at.
func (g *repeatRig) send(t *testing.T, src string, at time.Time, audio []float32) {
	t.Helper()
	for i := 0; i < len(audio); i += 800 {
		end := min(i+800, len(audio))
		f := &Frame{Source: src, Rate: 8000, Samples: audio[i:end], Open: end < len(audio), First: i == 0, Closed: end == len(audio), At: at}
		if err := g.r.Write(f); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecorder_RepeatedBulletinIsNotKept(t *testing.T) {
	g := newRepeatRig(t, func(string) bool { return true })
	g.send(t, "atis", t0, bulletin(atisWords, 0.02, 1))
	g.send(t, "atis", t0.Add(time.Minute), bulletin(atisWords, 0.05, 2))
	files := g.sink.list()
	if len(files) != 1 {
		t.Fatalf("%d recordings kept, want only the first", len(files))
	}
	if len(g.repeats) != 1 || !g.repeats[0][1].Start.Equal(files[0].Start) || !g.repeats[0][0].Start.Equal(t0.Add(time.Minute)) {
		t.Fatalf("repeats %+v", g.repeats)
	}
	if _, err := os.Stat(g.repeats[0][0].Path); !os.IsNotExist(err) {
		t.Error("the repeat's file is still on disk")
	}
	if g.r.Status().Repeats != 1 {
		t.Errorf("status %+v", g.r.Status())
	}
}

func TestRecorder_NewInformationLetterIsKept(t *testing.T) {
	g := newRepeatRig(t, func(string) bool { return true })
	changed := append([]int(nil), atisWords...)
	changed[4], changed[5] = 4, 0
	g.send(t, "atis", t0, bulletin(atisWords, 0.03, 1))
	g.send(t, "atis", t0.Add(time.Minute), bulletin(changed, 0.03, 2))
	if n := len(g.sink.list()); n != 2 || len(g.repeats) != 0 {
		t.Errorf("%d kept, %d repeats: a bulletin with a new letter must be kept", n, len(g.repeats))
	}
}

// Regression: without the option, and on a channel that may not skip (an emergency watch channel), every
// transmission is recorded.
func TestRecorder_RepeatsAreKeptWhenNotAllowed_Regression2026(t *testing.T) {
	g := newRepeatRig(t, func(src string) bool { return src == "atis" })
	for i := 0; i < 3; i++ {
		g.send(t, "guard", t0.Add(time.Duration(i)*time.Minute), bulletin(atisWords, 0.03, int64(i)))
	}
	if n := len(g.sink.list()); n != 3 || len(g.repeats) != 0 {
		t.Errorf("%d kept, %d repeats on a channel that must always record", n, len(g.repeats))
	}
}

func TestRecorder_ShortCallsAreNeverRepeats(t *testing.T) {
	g := newRepeatRig(t, func(string) bool { return true })
	g.send(t, "twr", t0, bulletin(atisWords[:3], 0.02, 1))
	g.send(t, "twr", t0.Add(time.Minute), bulletin(atisWords[:3], 0.02, 2))
	if n := len(g.sink.list()); n != 2 {
		t.Errorf("%d kept: a 3 s call is not a bulletin", n)
	}
}
