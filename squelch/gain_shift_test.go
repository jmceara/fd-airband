package squelch

import (
	"math"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/internal/siggen"
)

// TestSquelch_GainStepsDoNotOpenOnNoise_Regression1202: the smart gain stepped
// up ~3.5 dB every 10 s while the floor rose at most 0.5 dB/s of channel time
// (a quarter of that on a scanning dongle), so three steps put plain noise
// 9 dB over the floor and the squelch opened and stayed open. Told about each
// step, it stays closed; without being told, the same steps open it (the
// test would not catch the bug otherwise).
func TestSquelch_GainStepsDoNotOpenOnNoise_Regression1202(t *testing.T) {
	for _, m := range []Mode{Auto, SNR} {
		for _, told := range []bool{true, false} {
			s := newSq(t, Config{Mode: m})
			g := siggen.New(rate, 3)
			p := 1e-5
			noiseBlocks(s, g, p, int(10*time.Second/blockDur))
			var ev []Event
			ev = s.Events(ev)
			for range 4 {
				const step = 3.5
				p *= math.Pow(10, step/10)
				if told {
					s.ShiftGain(step)
				}
				// a scanning dongle: 2.5 s of channel time between steps
				noiseBlocks(s, g, p, int(2500*time.Millisecond/blockDur))
				ev = s.Events(ev)
			}
			opens := count(ev, EventOpen)
			if told && opens != 0 {
				t.Errorf("mode %v: opened %d times on noise across gain steps", m, opens)
			}
			if !told && opens == 0 {
				t.Errorf("mode %v: the untold steps did not open it: the test does not reproduce the bug", m)
			}
			if told {
				if d := s.NoiseDBFS() - 10*math.Log10(p); math.Abs(d) > 1.5 {
					t.Errorf("mode %v: floor %.1f dBFS, want %.1f", m, s.NoiseDBFS(), 10*math.Log10(p))
				}
			}
		}
	}
}

// TestSquelch_ShiftGainMovesTheLevelThreshold: in level mode the threshold is
// a dBFS value at the old gain, so it moves with the step and survives a Reset
// (a retune), and a carrier that opened before the step still does after it.
func TestSquelch_ShiftGainMovesTheLevelThreshold(t *testing.T) {
	s := newSq(t, Config{Mode: Level, LevelDB: -60})
	s.ShiftGain(6)
	if got := s.ThresholdDB(); got != -54 {
		t.Fatalf("threshold %v, want -54", got)
	}
	s.Reset()
	if got := s.ThresholdDB(); got != -54 {
		t.Fatalf("after Reset %v, want -54", got)
	}
	s.ShiftGain(-6)
	if got := s.ThresholdDB(); got != -60 {
		t.Fatalf("back %v, want -60", got)
	}
	before := s.ThresholdDB()
	s.ShiftGain(math.NaN())
	s.ShiftGain(0)
	if s.ThresholdDB() != before {
		t.Fatal("a NaN or zero step moved the threshold")
	}
}

func TestMinStats_ScaleMovesEveryMinimum(t *testing.T) {
	m := NewMinStats(10, 5)
	for _, v := range []float32{4, 3, 5, 2, 6, 7} {
		m.Update(v)
	}
	before := m.Value()
	m.Scale(2)
	if got := m.Value(); math.Abs(float64(got-2*before)) > 1e-6 {
		t.Fatalf("value %v, want %v", got, 2*before)
	}
	e := NewMinStats(10, 5)
	e.Scale(2)
	if e.Value() != 0 {
		t.Fatal("an empty estimator gained a value")
	}
}
