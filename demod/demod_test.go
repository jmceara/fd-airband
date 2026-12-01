package demod

import (
	"math"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/enhance"
	"git.jonis.com.br/jmaurin/fd-airband/internal/siggen"
	"git.jonis.com.br/jmaurin/fd-airband/squelch"
)

const rate = 16000

func runChain(t *testing.T, cfg Config, iq []complex64, block int) []float32 {
	t.Helper()
	c, err := NewChain(cfg)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]float32, 0, len(iq))
	buf := make([]float32, 4096)
	for len(iq) > 0 {
		k := min(block, len(iq))
		n := c.Process(buf[:c.OutputsFor(k)], iq[:k])
		out = append(out, buf[:n]...)
		iq = iq[k:]
	}
	return out
}

// bare turns off the squelch, the notch and the NR: the quality tests use
// steady tones from the first sample, which the auto notch rightly treats as a
// whistle, the NR as stationary noise and the squelch as the noise floor.
func bare(c Config) Config {
	c.Squelch.Mode = squelch.Off
	c.Enhance.Notch = enhance.NotchOff
	c.Enhance.NR = enhance.NROff // a steady tone from t = 0 is "noise" to a minimum tracker
	return c
}

func TestEnvelope_SINADOfAMTone(t *testing.T) {
	g := siggen.New(rate, 1)
	iq := make([]complex64, 2*rate)
	g.AM(iq, 0, 1000, 0.5, 0.3, 0, 0)
	g.Noise(iq, -50) // carrier 0.3 → −10.5 dBFS, SNR ≈ 40 dB
	for _, ar := range []int{16000, 8000} {
		out := runChain(t, bare(Config{InputRate: rate, AudioRate: ar}), iq, 333)
		s := out[len(out)/2:]
		sinad := siggen.SINAD(s, float64(ar), 1000)
		t.Logf("audio %d Hz: SINAD %.1f dB", ar, sinad)
		if sinad < 25 {
			t.Errorf("audio %d Hz: SINAD %.1f dB, want ≥ 25", ar, sinad)
		}
		if len(out) != len(iq)*ar/rate {
			t.Errorf("audio %d Hz: %d samples, want %d", ar, len(out), len(iq)*ar/rate)
		}
	}
}

func TestNFM_SINADOfTone(t *testing.T) {
	g := siggen.New(rate, 2)
	iq := make([]complex64, 2*rate)
	g.FM(iq, 0, 1000, 2500, 0.3)
	g.Noise(iq, -40)
	out := runChain(t, bare(Config{InputRate: rate, Mode: ModeNFM}), iq, 500)
	sinad := siggen.SINAD(out[len(out)/2:], rate, 1000)
	t.Logf("NFM SINAD %.1f dB", sinad)
	if sinad < 25 {
		t.Errorf("NFM SINAD %.1f dB, want ≥ 25", sinad)
	}
}

// Selective fading: the carrier fades to 20 % while the sidebands (depth 0.8)
// keep their level, so the envelope folds over; the PLL detector stays linear.
func TestSyncAM_BeatsEnvelopeUnderSelectiveFading(t *testing.T) {
	g := siggen.New(rate, 3)
	iq := make([]complex64, 4*rate)
	g.AM(iq, 180, 1000, 0.8, 0.3, 0.7, 0.8)
	g.Noise(iq, -55)
	env := runChain(t, bare(Config{InputRate: rate, Mode: ModeAM}), iq, 512)
	syn := runChain(t, bare(Config{InputRate: rate, Mode: ModeSyncAM}), iq, 512)
	se := siggen.SINAD(env[rate:], rate, 1000)
	ss := siggen.SINAD(syn[rate:], rate, 1000)
	t.Logf("selective fading: envelope SINAD %.1f dB, synchronous %.1f dB", se, ss)
	if !(ss >= se+6 && ss > 30) {
		t.Errorf("synchronous %.1f dB not ≥ 6 dB better than envelope %.1f dB", ss, se)
	}
}

func TestSyncAM_LocksOnOffsetCarrier(t *testing.T) {
	for _, off := range []float64{-400, 150, 600} {
		g := siggen.New(rate, 4)
		iq := make([]complex64, rate)
		g.AM(iq, off, 1000, 0.5, 0.3, 0, 0)
		g.Noise(iq, -50)
		s, err := NewSyncAM(rate, SyncAMConfig{})
		if err != nil {
			t.Fatal(err)
		}
		out := make([]float32, len(iq))
		s.Process(out, iq)
		if !s.Locked() || math.Abs(s.OffsetHz()-off) > 2 {
			t.Errorf("offset %v Hz: locked=%v tracking %.1f Hz", off, s.Locked(), s.OffsetHz())
		}
	}
}

func TestCarrierDetector_WidensOnTwoCarriersOnly(t *testing.T) {
	cases := []struct {
		name string
		gen  func(g *siggen.Gen, iq []complex64)
		want bool
	}{
		{"climax ±2.5 kHz", func(g *siggen.Gen, iq []complex64) {
			g.AM(iq, -2500, 800, 0.5, 0.2, 0, 0)
			g.AM(iq, 2500, 1300, 0.5, 0.15, 0, 0)
		}, true},
		{"single AM 2 kHz tone", func(g *siggen.Gen, iq []complex64) {
			g.AM(iq, 0, 2000, 0.9, 0.3, 0, 0)
		}, false},
		{"noise", func(g *siggen.Gen, iq []complex64) {}, false},
	}
	for _, tc := range cases {
		g := siggen.New(rate, 5)
		iq := make([]complex64, 2*rate)
		tc.gen(g, iq)
		g.Noise(iq, -50)
		c, _ := NewChain(Config{InputRate: rate})
		out := make([]float32, len(iq))
		c.Process(out, iq)
		if c.Wide() != tc.want {
			t.Errorf("%s: wide=%v, want %v", tc.name, c.Wide(), tc.want)
		}
		if tc.want && (c.BandwidthHz() != WideBandwidthHz || math.Abs(c.carriers.SpacingHz()-5000) > 100) {
			t.Errorf("%s: bandwidth %v spacing %v", tc.name, c.BandwidthHz(), c.carriers.SpacingHz())
		}
	}
}

func TestBandPass_Response(t *testing.T) {
	c, _ := NewChain(Config{InputRate: rate})
	for _, p := range []struct{ hz, lo, hi float64 }{
		{100, -100, -25}, {1000, -1, 1}, {2500, -1.5, 1}, {6000, -100, -25},
	} {
		db := c.band.ResponseDB(rate, p.hz)
		if db < p.lo || db > p.hi {
			t.Errorf("%v Hz: %.1f dB, want %v..%v", p.hz, db, p.lo, p.hi)
		}
	}
}

func TestChain_RejectsInvalidConfig(t *testing.T) {
	for _, cfg := range []Config{{}, {InputRate: rate, AudioRate: 11025}, {InputRate: rate, Mode: 9},
		{InputRate: rate, BandwidthHz: 3000}} {
		if _, err := NewChain(cfg); err == nil {
			t.Errorf("%+v accepted", cfg)
		}
	}
}

func TestChain_ArbitraryInputRate(t *testing.T) {
	const in = 19531.25 // 2.5 MS/s Airspy with N/M = 128
	g := siggen.New(in, 6)
	iq := make([]complex64, 39062)
	g.AM(iq, 0, 1000, 0.5, 0.3, 0, 0)
	g.Noise(iq, -50)
	out := runChain(t, bare(Config{InputRate: in, AudioRate: 8000}), iq, 400)
	if math.Abs(float64(len(out))-2*8000) > 4 {
		t.Errorf("%d samples, want ≈16000", len(out))
	}
	if s := siggen.SINAD(out[len(out)/2:], 8000, 1000); s < 25 {
		t.Errorf("SINAD %.1f dB", s)
	}
}

func TestChain_ZeroAllocs(t *testing.T) {
	for _, m := range []Mode{ModeAM, ModeSyncAM, ModeNFM} {
		c, err := NewChain(Config{InputRate: rate, AudioRate: 8000, Mode: m,
			Enhance: Enhance{Blanker: true, NR: enhance.NRStrong, EQ: true}})
		if err != nil {
			t.Fatal(err)
		}
		g := siggen.New(rate, 7)
		iq := make([]complex64, 2000)
		g.AM(iq, 0, 1000, 0.5, 0.3, 0, 0)
		out := make([]float32, 2000)
		allocs := testing.AllocsPerRun(50, func() { c.Process(out[:c.OutputsFor(len(iq))], iq) })
		if allocs != 0 {
			t.Errorf("mode %d: %v allocs per Process", m, allocs)
		}
	}
}

func BenchmarkChain(b *testing.B) {
	minimal := Enhance{Notch: enhance.NotchOff, NR: enhance.NROff, NoLimiter: true, NoTail: true}
	full := Enhance{Blanker: true, NR: enhance.NRStrong, EQ: true}
	for _, m := range []struct {
		name string
		mode Mode
		enh  Enhance
	}{{"am-bare", ModeAM, minimal}, {"am-default", ModeAM, Enhance{}}, {"am-all", ModeAM, full},
		{"syncam-default", ModeSyncAM, Enhance{}}, {"syncam-all", ModeSyncAM, full}, {"nfm-default", ModeNFM, Enhance{}}} {
		b.Run(m.name, func(b *testing.B) {
			c, _ := NewChain(Config{InputRate: rate, AudioRate: 8000, Mode: m.mode, Enhance: m.enh})
			g := siggen.New(rate, 8)
			iq := make([]complex64, rate/10)
			g.AM(iq, 0, 1000, 0.5, 0.3, 0, 0)
			g.Noise(iq, -50) // real signals are never noise-free (subnormals)
			out := make([]float32, len(iq))
			b.SetBytes(int64(len(iq)) * 8)
			b.ResetTimer()
			for range b.N {
				c.Process(out[:c.OutputsFor(len(iq))], iq)
			}
			// ns per second of audio = ns/op × 10; report % of one core.
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)*10/1e7, "%core")
		})
	}
}

// The loop must lock on the carrier, never on a sideband, whatever the fade
// phase at start-up and the carrier offset.
func TestSyncAM_NeverLocksOnSideband(t *testing.T) {
	for seed := uint64(10); seed < 16; seed++ {
		for _, off := range []float64{-500, -100, 0, 250, 700} {
			g := siggen.New(rate, seed)
			iq := make([]complex64, rate)
			g.AM(iq, off, 600+float64(seed)*100, 0.8, 0.3, 0.3+float64(seed)/10, 0.8)
			g.Noise(iq, -50)
			c, _ := NewChain(Config{InputRate: rate, Mode: ModeSyncAM})
			out := make([]float32, len(iq))
			for i := 0; i+256 <= len(iq); i += 256 {
				c.Process(out, iq[i:i+256])
			}
			if d := c.CarrierOffsetHz() - off; math.Abs(d) > 3 {
				t.Errorf("seed %d offset %v: tracking %.1f Hz", seed, off, c.CarrierOffsetHz())
			}
		}
	}
}

func TestFastMath_Accuracy(t *testing.T) {
	var worst float64
	for i := range 3600 {
		th := float64(i)/10*math.Pi/180 - math.Pi
		for _, r := range []float64{1e-3, 1, 7} {
			y, x := r*math.Sin(th), r*math.Cos(th)
			d := math.Abs(float64(atan2f(float32(y), float32(x))) - math.Atan2(y, x))
			worst = max(worst, min(d, 2*math.Pi-d))
		}
		s, c := sincosTurn(uint32(int64(th / (2 * math.Pi) * (1 << 32))))
		worst = max(worst, math.Abs(float64(s)-math.Sin(th)), math.Abs(float64(c)-math.Cos(th)))
	}
	if worst > 2e-5 {
		t.Errorf("worst error %g", worst)
	}
}

// The chain mutes noise and passes a transmission through its squelch.
func TestChain_SquelchGatesAudio(t *testing.T) {
	g := siggen.New(rate, 20)
	start, end := 3*rate, 4*rate
	iq := make([]complex64, 5*rate)
	g.Noise(iq, -45)
	g.AM(iq[start:end], 0, 1000, 0.5, 0.1, 0, 0) // ≈ 24 dB SNR in the channel
	c, _ := NewChain(Config{InputRate: rate, Enhance: Enhance{Notch: enhance.NotchOff}})
	out := make([]float32, len(iq))
	var opened bool
	for i := 0; i < len(iq); i += 320 {
		c.Process(out[i:i+320], iq[i:i+320])
		opened = opened || c.Squelch().Open()
	}
	if !opened {
		t.Fatal("squelch never opened")
	}
	if p := siggen.PowerReal(out[rate:start]); p != 0 {
		t.Errorf("noise passed before the transmission: power %g", p)
	}
	if s := siggen.SINAD(out[start+rate/10:end], rate, 1000); s < 15 {
		t.Errorf("transmission SINAD %.1f dB", s)
	}
	if p := siggen.PowerReal(out[end+rate/10:]); p != 0 {
		t.Errorf("noise passed after the transmission: power %g", p)
	}
}

// Noise reduction runs after the squelch decision: even at "strong" on pure
// noise it cannot open it, and nothing reaches the output.
func TestChain_NRDoesNotOpenSquelch(t *testing.T) {
	g := siggen.New(rate, 21)
	iq := make([]complex64, 10*rate)
	g.Noise(iq, -45)
	c, _ := NewChain(Config{InputRate: rate, Enhance: Enhance{NR: enhance.NRStrong}})
	out := make([]float32, len(iq))
	for i := 0; i < len(iq); i += 400 {
		c.Process(out[i:i+400], iq[i:i+400])
		if c.Squelch().Open() {
			t.Fatalf("squelch opened at %.2f s", float64(i)/rate)
		}
	}
	if p := siggen.PowerReal(out); p != 0 {
		t.Errorf("output power %g on noise", p)
	}
}

// With the tail eliminator, nothing of the noise between the carrier going
// away and the squelch noticing reaches the output (no "kssh").
func TestChain_NoSquelchTail(t *testing.T) {
	for _, ar := range []int{8000, 16000} {
		for seed := uint64(30); seed < 35; seed++ {
			g := siggen.New(rate, seed)
			start, end := 3*rate, 4*rate
			iq := make([]complex64, 5*rate)
			g.Noise(iq, -45)
			g.AM(iq[start:end], 0, 1000, 0.5, 0.1, 0, 0)
			c, _ := NewChain(Config{InputRate: rate, AudioRate: ar, Enhance: Enhance{Notch: enhance.NotchOff}})
			out := make([]float32, len(iq))
			n := 0
			for i := 0; i < len(iq); i += 320 {
				n += c.Process(out[n:], iq[i:i+320])
			}
			last := -1
			for i, v := range out[:n] {
				if v != 0 {
					last = i
				}
			}
			// The last audible sample lies inside the transmission (up to
			// 30 ms early), never in the noise after it. In input samples:
			over := last*rate/ar - c.Latency() - end
			if over > rate/500 || over < -rate/20 {
				t.Errorf("audio %d seed %d: last audio sample %d input samples after the carrier end", ar, seed, over)
			}
		}
	}
}

// Widening must not move the audio in time (it would click): the wide path
// has the delay of the filter. A climax pair is switched on mid-stream.
func TestChain_WideningKeepsTiming(t *testing.T) {
	g := siggen.New(rate, 40)
	iq := make([]complex64, 3*rate)
	g.AM(iq, -2500, 1000, 0.5, 0.2, 0, 0)
	g.Carrier(iq[rate:], 2500, 0.15) // second carrier appears at 1 s
	g.Noise(iq, -55)
	c, _ := NewChain(bare(Config{InputRate: rate}))
	out := make([]float32, len(iq))
	for i := 0; i < len(iq); i += 500 {
		c.Process(out[i:i+500], iq[i:i+500])
	}
	if !c.Wide() {
		t.Fatal("second carrier not detected")
	}
	if c.wide.Taps() != c.filter.Taps() {
		t.Fatalf("wide path %d taps, filter %d", c.wide.Taps(), c.filter.Taps())
	}
}

func TestChain_NFMNeverWidens(t *testing.T) {
	g := siggen.New(rate, 41)
	iq := make([]complex64, 3*rate)
	g.FM(iq, 0, 1000, 2500, 0.3) // Bessel lines at ±1 kHz look like a pair
	c, _ := NewChain(bare(Config{InputRate: rate, Mode: ModeNFM}))
	out := make([]float32, len(iq))
	c.Process(out, iq)
	if c.Wide() {
		t.Fatal("NFM channel widened")
	}
}

// Default enhancements on a voice-like signal (bursts of random modulation on
// a steady carrier): the bursts come through, the notch stays out.
func TestChain_DefaultEnhancementsKeepVoice(t *testing.T) {
	g := siggen.New(rate, 42)
	iq := make([]complex64, 8*rate)
	g.Noise(iq, -45)
	for b := range 8 { // 300 ms bursts every 600 ms, on a steady carrier
		s := 2*rate + b*rate*6/10
		g.VoiceLike(iq[s:s+rate*3/10], 0.03)
	}
	g.Carrier(iq[2*rate:], 0, 0.1)
	c, _ := NewChain(Config{InputRate: rate})
	out := make([]float32, len(iq))
	for i := 0; i < len(iq); i += 320 {
		c.Process(out[i:i+320], iq[i:i+320])
	}
	lat := c.Latency()
	var on, off float64
	for b := range 8 {
		s := 2*rate + b*rate*6/10 + lat
		on += siggen.PowerReal(out[s+rate/20 : s+rate/4])
		off += siggen.PowerReal(out[s+rate*35/100 : s+rate*55/100])
	}
	if r := 10 * math.Log10(on/off); r < 20 {
		t.Errorf("tone bursts only %.1f dB over the pauses", r)
	}
	if c.NotchActive() {
		t.Error("notch engaged on bursts")
	}
}
