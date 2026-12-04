package demod

import (
	"math"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/enhance"
	"git.jonis.com.br/jmaurin/fd-airband/internal/siggen"
)

// The idle path (stages after the resampler skipped while the gate is shut)
// changes nothing while the gate is shut — the output is exactly zero either
// way. After a reopening the audio matches the chain that never skipped
// within −80 dB when NR and the auto notch are off (the skipped stages are
// warmed with the last second of audio; what remains is the slow AGC memory
// of the transmission before, seen through the limiter, since the idle path
// starts idleHold = 0.5 s after the gate shut: −89 dB here, inaudible), and
// within −30 dB with them on: the NR's
// minimum-tracked noise estimate and the notch's LMS weights depend on which
// noise they saw, so they differ slightly, as they do between two receivers
// started at different times. Default enhancements,
// 8 kHz audio, gaps of 3 and 8 s.
func TestChain_IdlePathMatchesFullChain(t *testing.T) {
	g := siggen.New(rate, 30)
	iq := make([]complex64, 19*rate)
	g.Noise(iq, -45)
	bursts := [][2]int{{4 * rate, 6 * rate}, {9 * rate, 10*rate + rate/2}, {18 * rate, 19 * rate}}
	for i, b := range bursts {
		g.AM(iq[b[0]:b[1]], 0, 700+300*float64(i), 0.5, 0.1, 0, 0)
	}
	for _, tc := range []struct {
		name  string
		nr    enhance.NRStrength
		limit float64
	}{{"nr-notch-off", enhance.NROff, -80}, {"default", enhance.NRLight, -30}} {
		cfg := Config{InputRate: rate, AudioRate: 8000}
		cfg.Enhance.NR = tc.nr
		if tc.nr == enhance.NROff {
			cfg.Enhance.Notch = enhance.NotchOff // it adapts slowly too (and locks on test tones)
		}
		run := func(skip bool) ([]float32, int) {
			c, err := NewChain(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !skip {
				c.idleAfter = math.MaxInt
			}
			out := make([]float32, 0, len(iq))
			buf := make([]float32, 4096)
			skipped := 0
			for p := iq; len(p) > 0; p = p[min(len(p), 320):] {
				k := min(len(p), 320)
				if c.idle >= c.idleAfter {
					skipped++
				}
				n := c.Process(buf[:c.OutputsFor(k)], p[:k])
				out = append(out, buf[:n]...)
			}
			return out, skipped
		}
		full, _ := run(false)
		fast, skipped := run(true)
		if len(full) != len(fast) {
			t.Fatalf("%s: lengths %d vs %d", tc.name, len(full), len(fast))
		}
		if skipped < len(iq)/320/3 {
			t.Fatalf("%s: the idle path ran for %d blocks only", tc.name, skipped)
		}
		var errPow, sigPow float64
		for i := range full {
			e := float64(full[i] - fast[i])
			errPow += e * e
			sigPow += float64(full[i]) * float64(full[i])
			if full[i] == 0 && fast[i] != 0 && tc.nr == enhance.NROff {
				t.Fatalf("%s: sample %d is %g where the full chain is silent", tc.name, i, fast[i])
			}
		}
		rel := 10 * math.Log10(max(errPow, 1e-300)/sigPow)
		t.Logf("%s: %d of %d blocks skipped, difference %.1f dB", tc.name, skipped, len(iq)/320, rel)
		if rel > tc.limit {
			t.Errorf("%s: idle path output differs by %.1f dB, want ≤ %v", tc.name, rel, tc.limit)
		}
	}
}

// BenchmarkChainIdle runs a chain on noise with the gate shut, with the idle
// path ("idle") and without it ("full").
func BenchmarkChainIdle(b *testing.B) {
	g := siggen.New(rate, 31)
	iq := make([]complex64, 8*rate)
	g.Noise(iq, -45)
	for _, mode := range []string{"idle", "full"} {
		b.Run(mode, func(b *testing.B) {
			c, err := NewChain(Config{InputRate: rate, AudioRate: 8000})
			if err != nil {
				b.Fatal(err)
			}
			if mode == "full" {
				c.idleAfter = math.MaxInt
			}
			buf := make([]float32, 4096)
			for p := iq; len(p) > 0; p = p[320:] { // learn the floor, go idle
				c.Process(buf[:c.OutputsFor(320)], p[:320])
			}
			if mode == "idle" && c.idle < c.idleAfter {
				b.Fatalf("not idle after 8 s of noise (%d of %d)", c.idle, c.idleAfter)
			}
			b.SetBytes(320 * 8)
			for i := 0; b.Loop(); i++ {
				p := iq[(i*320)%len(iq):]
				c.Process(buf[:c.OutputsFor(320)], p[:320])
			}
		})
	}
}
