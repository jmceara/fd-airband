package squelch

import (
	"math"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/internal/siggen"
)

// Reported on real hardware: the auto squelch closed in the middle
// of a transmission ("audio cutting"); the status showed the noise floor
// risen to the signal itself. A 20 s AM transmission over noise — deep
// low-pitched modulation and carrier fading — must keep the squelch and the
// audio gate open from the open to the end, with a single open/close pair.
func TestSquelch_LongTransmissionStaysOpen_RegressionT055(t *testing.T) {
	cases := []struct {
		name              string
		snrDB             float64
		toneHz, depth     float64
		fadeHz, fadeDepth float64
	}{
		{"steady 12 dB, deep 150 Hz modulation", 12, 150, 1, 0, 0},
		{"10 dB with carrier fading", 10, 400, 0.9, 0.3, 0.5},
		{"20 dB overmodulated 120 Hz", 20, 120, 1.2, 0, 0},
	}
	for _, c := range cases {
		for _, m := range []Mode{Auto, SNR} {
			s := newSq(t, Config{Mode: m})
			g := siggen.New(rate, 21)
			start, end := samples(4*time.Second), samples(24*time.Second)
			iq := make([]complex64, samples(25*time.Second))
			g.Noise(iq, -40)
			g.AM(iq[start:end], 0, c.toneHz, c.depth, siggen.DB(-40+c.snrDB), c.fadeHz, c.fadeDepth)
			gate := make([]float32, len(iq))
			const chunk = 320
			closedAt := -1
			for i := 0; i < len(iq); i += chunk {
				s.Process(iq[i:i+chunk], 0, gate[i:i+chunk])
				if i > start+samples(100*time.Millisecond) && i+chunk < end && !s.Open() && closedAt < 0 {
					closedAt = i
				}
			}
			var low int
			for i := start + samples(100*time.Millisecond); i < end; i++ {
				if gate[i] < 0.5 {
					low++
				}
			}
			ev := s.Events(nil)
			if closedAt >= 0 || low > 0 || count(ev, EventOpen) != 1 {
				t.Errorf("%s, mode %v: closed at %.2f s, gate low for %.0f ms, %d opens, noise %.1f dBFS",
					c.name, m, float64(closedAt)/rate, float64(low)/rate*1000, count(ev, EventOpen), s.NoiseDBFS())
			}
		}
	}
}

// A transmission that fades below the close threshold for 4 s (closed, with
// its weak carrier still there) used to become the noise floor within the 3 s
// minimum-statistics window, so the channel did not reopen when the carrier
// came back: the floor must rise only slowly, and not at all just after a close.
func TestSquelch_FloorDoesNotLearnAWeakCarrier_RegressionT055(t *testing.T) {
	for _, m := range []Mode{Auto, SNR} {
		s := newSq(t, Config{Mode: m})
		g := siggen.New(rate, 22)
		const n = 1e-4
		snr := func(db float64) float64 { return n * (1 + math.Pow(10, db/10)) }
		noiseBlocks(s, g, n, int(4*time.Second/blockDur))
		noiseBlocks(s, g, snr(12), int(2*time.Second/blockDur))
		noiseBlocks(s, g, snr(3), int(4*time.Second/blockDur))
		if s.Open() {
			t.Fatalf("mode %v: still open at 3 dB SNR", m)
		}
		if rise := s.NoiseDBFS() + 40; rise > 1.5 {
			t.Errorf("mode %v: the floor rose %.1f dB on a 3 dB carrier in 4 s", m, rise)
		}
		noiseBlocks(s, g, snr(12), int(200*time.Millisecond/blockDur))
		if !s.Open() {
			t.Errorf("mode %v: the 12 dB carrier did not reopen (noise %.1f dBFS)", m, s.NoiseDBFS())
		}
	}
}

// A channel that just started (filters still filling: the first 100 ms far
// below the real noise) must not open on its own noise: for the first 0.5 s the
// squelch only measures, and the warm-up does not anchor the floor.
func TestSquelch_NoOpenWhileSettling_RegressionT055(t *testing.T) {
	for _, m := range []Mode{Auto, SNR} {
		s := newSq(t, Config{Mode: m})
		g := siggen.New(rate, 23)
		noiseBlocks(s, g, 5e-6, int(100*time.Millisecond/blockDur))
		noiseBlocks(s, g, 1e-4, int(4*time.Second/blockDur))
		if n := count(s.Events(nil), EventOpen); n != 0 {
			t.Errorf("mode %v: %d opens on noise after a start", m, n)
		}
	}
}
