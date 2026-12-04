package enhance

import (
	"math"
	"math/rand/v2"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/internal/siggen"
)

const rate = 16000

func realNoise(g *siggen.Gen, x []float32, db float64) {
	s := math.Pow(10, db/20)
	for i := range x {
		x[i] += float32(g.Norm() * s)
	}
}

func tone(x []float32, hz, amp float64) {
	for i := range x {
		x[i] += float32(amp * math.Cos(2*math.Pi*hz*float64(i)/rate))
	}
}

func TestBandPassAndEQ_Response(t *testing.T) {
	eq, _ := NewPresenceEQ(rate)
	if d := eq.ResponseDB(rate, PresenceHz); math.Abs(d-PresenceGainDB) > 0.01 {
		t.Errorf("EQ at centre %.2f dB", d)
	}
	if d := eq.ResponseDB(rate, 200); math.Abs(d) > 0.5 {
		t.Errorf("EQ at 200 Hz %.2f dB", d)
	}
	if _, err := NewPeaking(rate, 9000, 1, 3); err == nil {
		t.Error("peaking above Nyquist accepted")
	}
}

// A 1 kHz whistle (offset-carrier beat) is attenuated ≥ 30 dB within 0.5 s.
func TestNotch_KillsWhistleWithinHalfSecond(t *testing.T) {
	for _, hz := range []float64{440, 1000, 2350} {
		n, _ := NewNotch(rate, NotchAuto)
		g := siggen.New(rate, 1)
		x := make([]float32, rate)
		tone(x, hz, 0.3)
		realNoise(g, x, -40)
		in := append([]float32(nil), x...)
		for i := 0; i < len(x); i += 160 {
			n.Process(x[i : i+160])
		}
		a0, _ := siggen.ToneFit(in[rate/2:], rate, hz)
		a1, _ := siggen.ToneFit(x[rate/2:], rate, hz)
		att := 20 * math.Log10(a0/a1)
		t.Logf("%v Hz: %.1f dB from 0.5 s", hz, att)
		if att < 30 || !n.Active() {
			t.Errorf("%v Hz: attenuation %.1f dB (active %v), want ≥ 30", hz, att, n.Active())
		}
	}
}

// Noise alone (voice-like broadband) does not engage the auto notch.
func TestNotch_AutoStaysOffWithoutWhistle(t *testing.T) {
	n, _ := NewNotch(rate, NotchAuto)
	g := siggen.New(rate, 2)
	x := make([]float32, 2*rate)
	realNoise(g, x, -20)
	bp, _ := NewBandPass(rate, 300, 3000)
	bp.Process(x)
	in := append([]float32(nil), x...)
	n.Process(x)
	if n.Active() {
		t.Fatal("notch engaged on band-limited noise")
	}
	for i := range x {
		if x[i] != in[i] {
			t.Fatalf("sample %d altered while inactive", i)
		}
	}
	off, _ := NewNotch(rate, NotchOff)
	off.Process(x)
	if mode, ok := ParseNotch("on"); !ok || mode != NotchOn {
		t.Error("ParseNotch")
	}
}

func TestBlanker_RemovesImpulses(t *testing.T) {
	g := siggen.New(rate, 3)
	clean := make([]complex64, 2*rate)
	g.AM(clean, 0, 1000, 0.6, 0.1, 0, 0)
	g.Noise(clean, -50)
	dirty := append([]complex64(nil), clean...)
	g.Impulses(dirty, 100, 1600, 2, 3.0) // 10 pulses/s, +30 dB over the carrier
	b, _ := NewBlanker(rate, 0, 0)
	x := append([]complex64(nil), dirty...)
	for i := 0; i < len(x); i += 400 {
		b.Process(x[i : i+400])
	}
	errBefore, errAfter := 0.0, 0.0
	for i := range clean {
		d0, d1 := dirty[i]-clean[i], x[i]-clean[i]
		errBefore += float64(real(d0)*real(d0) + imag(d0)*imag(d0))
		errAfter += float64(real(d1)*real(d1) + imag(d1)*imag(d1))
	}
	red := 10 * math.Log10(errBefore/errAfter)
	t.Logf("impulse error reduced %.1f dB, %d samples blanked", red, b.Blanked())
	if red < 20 || b.Blanked() > len(x)/100 {
		t.Errorf("reduction %.1f dB with %d samples blanked", red, b.Blanked())
	}
	// Without impulses a voice-modulated carrier is left alone.
	b2, _ := NewBlanker(rate, 0, 0)
	y := append([]complex64(nil), clean...)
	b2.Process(y)
	if b2.Blanked() != 0 {
		t.Errorf("%d samples blanked on a clean AM signal", b2.Blanked())
	}
}

func TestNR_ReducesNoiseKeepsTone(t *testing.T) {
	for _, s := range []NRStrength{NRLight, NRMedium, NRStrong} {
		nr, _ := NewNR(rate, s)
		g := siggen.New(rate, 4)
		x := make([]float32, 4*rate)
		realNoise(g, x, -30)
		tone(x[2*rate:], 1000, 0.3)
		in := append([]float32(nil), x...)
		nr.Process(x)
		lat := nr.Latency()
		pin := siggen.PowerReal(in[rate : 2*rate])
		pout := siggen.PowerReal(x[rate+lat : 2*rate+lat])
		red := 10 * math.Log10(pin/pout)
		a0, _ := siggen.ToneFit(in[3*rate:4*rate-lat], rate, 1000)
		a1, _ := siggen.ToneFit(x[3*rate+lat:], rate, 1000)
		keep := 20 * math.Log10(a1/a0)
		t.Logf("strength %d: noise −%.1f dB, tone %.2f dB", s, red, keep)
		want := map[NRStrength]float64{NRLight: 5, NRMedium: 8, NRStrong: 11}[s]
		if red < want || math.Abs(keep) > 1 {
			t.Errorf("strength %d: noise reduced %.1f dB (want ≥ %v), tone %.2f dB", s, red, want, keep)
		}
	}
}

func TestNR_PerfectReconstructionWhenGainIsOne(t *testing.T) {
	nr, _ := NewNR(rate, NRLight)
	nr.floor = 1 // every gain clamps to 1
	g := siggen.New(rate, 5)
	x := make([]float32, rate)
	realNoise(g, x, -20)
	in := append([]float32(nil), x...)
	nr.Process(x)
	for i := NRFrame; i < len(x); i++ {
		if d := math.Abs(float64(x[i] - in[i-NRFrame])); d > 1e-5 {
			t.Fatalf("sample %d differs by %g", i, d)
		}
	}
}

func TestLimiter(t *testing.T) {
	l, _ := NewLimiter(rate)
	loud := make([]float32, rate)
	tone(loud, 700, 2)
	l.Process(loud)
	for i, v := range loud {
		if v > 1 || v < -1 {
			t.Fatalf("sample %d = %v outside ±1", i, v)
		}
	}
	l2, _ := NewLimiter(rate)
	quiet := make([]float32, rate)
	tone(quiet, 700, 0.1)
	in := append([]float32(nil), quiet...)
	l2.Process(quiet)
	for i := range quiet {
		if quiet[i] != in[i] {
			t.Fatalf("quiet sample %d changed", i)
		}
	}
}

// The tail eliminator drops the 30 ms before each close and leaves the opening.
func TestTail_DropsLast30ms(t *testing.T) {
	tl, _ := NewTail(rate, 0)
	d := tl.Latency()
	n := rate
	audio := make([]float32, n)
	gate := make([]float32, n)
	for i := range audio {
		audio[i] = 1
	}
	// Gate: closed, ramp up at 1000 over 32 samples, open, ramp down ending at 12000.
	for i := 1000; i < 12000; i++ {
		gate[i] = 1
	}
	for k := range 32 {
		gate[1000+k] = float32(k) / 32
		gate[11968+k] = 1 - float32(k+1)/32
	}
	for i := 0; i < n; i += 100 {
		tl.Process(audio[i:i+100], gate[i:i+100])
	}
	// Output index j carries input j−d.
	if audio[1000+d+16] < 0.4 || audio[1000+d+40] != 1 {
		t.Errorf("opening altered: %v %v", audio[1000+d+16], audio[1000+d+40])
	}
	last := -1
	for j := range audio {
		if audio[j] != 0 {
			last = j - d
		}
	}
	if cut := 11999 - last; cut < d-40 || cut > d+40 {
		t.Errorf("last audible input sample %d, %d samples before the close (want ≈%d)", last, cut, d)
	}
}

func TestEnhance_ZeroAllocs(t *testing.T) {
	x := make([]float32, 1000)
	iq := make([]complex64, 1000)
	gate := make([]float32, 1000)
	tone(x, 1000, 0.2)
	n, _ := NewNotch(rate, NotchOn)
	nr, _ := NewNR(rate, NRStrong)
	l, _ := NewLimiter(rate)
	tl, _ := NewTail(rate, 0)
	b, _ := NewBlanker(rate, 0, 0)
	eq, _ := NewPresenceEQ(rate)
	a := testing.AllocsPerRun(50, func() {
		n.Process(x)
		nr.Process(x)
		l.Process(x)
		eq.Process(x)
		tl.Process(x, gate)
		b.Process(iq)
	})
	if a != 0 {
		t.Errorf("%v allocs", a)
	}
}

// A sudden level jump (an AGC transient, a click after silence) must not blow
// the NLMS weights up: before the step regularisation the predicted share
// reached thousands and the auto notch engaged on noise.
func TestNotch_StableOnLevelJump_Regression2026(t *testing.T) {
	n, _ := NewNotch(rate, NotchAuto)
	g := siggen.New(rate, 6)
	x := make([]float32, 2*rate)
	realNoise(g, x[:rate/10], -60)
	realNoise(g, x[rate/10:], 14) // +74 dB at 100 ms
	var worst float32
	for i := 0; i < len(x); i += 32 {
		n.Process(x[i : i+32])
		worst = max(worst, n.Share())
	}
	if worst > 0.5 || n.Active() {
		t.Fatalf("predicted share reached %.2f (active %v)", worst, n.Active())
	}
}

func TestAGC_ReachesTargetWithoutSteps(t *testing.T) {
	// The level follows the envelope peaks (5 ms attack, 300 ms decay), so a
	// target of 0.17 puts a sine at −18 dBFS RMS, the AGC target.
	a, err := NewAGC(rate, 0.17, 0.005, 0.3, 1e-2, 1e3)
	if err != nil {
		t.Fatal(err)
	}
	x := make([]float32, 2*rate)
	tone(x, 700, 0.01)
	a.Process(x)
	rms := 10 * math.Log10(siggen.PowerReal(x[rate:]))
	if math.Abs(rms+18) > 1.5 {
		t.Errorf("output %.1f dBFS RMS, want −18 ± 1.5", rms)
	}
	// No gain steps: the per-sample gain change is tiny once settled.
	y := make([]float32, rate)
	for i := range y {
		y[i] = 0.01
	}
	a.Process(y)
	for i := 1; i < len(y); i++ {
		if d := math.Abs(float64(y[i] - y[i-1])); d > 1e-4 {
			t.Fatalf("gain step %g at %d", d, i)
		}
	}
	if _, err := NewAGC(rate, 2, 0.005, 0.3, 1e-2, 1e3); err == nil {
		t.Error("target 2 accepted")
	}
}

// The band-pass runs its four sections as a pipeline (section s on sample
// i−s): the same bits as running them one after the other over the block,
// for any block split, including blocks shorter than the pipeline.
func TestBandPass_PipelineMatchesSections(t *testing.T) {
	r := rand.New(rand.NewPCG(41, 42))
	x := make([]float32, 3000)
	for i := range x {
		x[i] = float32(r.NormFloat64())
	}
	want := append([]float32(nil), x...)
	ref, _ := NewBandPass(8000, AudioLowHzTest, AudioHighHzTest)
	for off := 0; off < len(want); {
		k := min(len(want)-off, 1+off%173)
		for _, s := range ref.s {
			s.Process(want[off : off+k])
		}
		off += k
	}
	got := append([]float32(nil), x...)
	bp, _ := NewBandPass(8000, AudioLowHzTest, AudioHighHzTest)
	for off := 0; off < len(got); {
		k := min(len(got)-off, 1+off%173)
		bp.Process(got[off : off+k])
		off += k
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("sample %d: %v, want %v", i, got[i], want[i])
		}
	}
}

const (
	AudioLowHzTest  = 300
	AudioHighHzTest = 3000
)
