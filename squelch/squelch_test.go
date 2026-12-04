package squelch

import (
	"math"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/internal/siggen"
)

const rate = 16000

func newSq(t *testing.T, cfg Config) *Squelch {
	t.Helper()
	if cfg.Rate == 0 {
		cfg.Rate = rate
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func samples(d time.Duration) int { return int(d.Seconds() * rate) }

// run feeds iq in chunks and returns the gate.
func run(s *Squelch, iq []complex64, chunk int) []float32 {
	gate := make([]float32, len(iq))
	for i := 0; i < len(iq); i += chunk {
		j := min(i+chunk, len(iq))
		s.Process(iq[i:j], 0, gate[i:j])
	}
	return gate
}

// noiseBlocks feeds n blocks of complex Gaussian noise of mean power p as block
// powers (mean of 32 exponentials = the exact distribution of a 2 ms block).
func noiseBlocks(s *Squelch, g *siggen.Gen, p float64, n int) {
	for range n {
		var sum float64
		for range s.blockLen {
			sum += g.Exp()
		}
		s.block(float32(sum / float64(s.blockLen) * p))
	}
}

func count(ev []Event, k EventKind) int {
	n := 0
	for _, e := range ev {
		if e.Kind == k {
			n++
		}
	}
	return n
}

func TestMinStats_UnbiasedOnNoise(t *testing.T) {
	for seed := uint64(1); seed <= 4; seed++ {
		s := newSq(t, Config{})
		g := siggen.New(rate, seed)
		iq := make([]complex64, samples(8*time.Second))
		g.Noise(iq, -40)
		run(s, iq, 500)
		t.Logf("seed %d: %.2f dBFS", seed, s.NoiseDBFS())
		if d := s.NoiseDBFS() + 40; math.Abs(d) > 1 {
			t.Errorf("seed %d: noise %.2f dBFS, want −40 ± 1", seed, s.NoiseDBFS())
		}
	}
}

func TestSquelch_NoFalseOpenInOneHourOfNoise(t *testing.T) {
	for _, m := range []Mode{Auto, SNR} {
		s := newSq(t, Config{Mode: m})
		g := siggen.New(rate, 7)
		const p = 1e-4
		var ev []Event
		for range 60 { // 60 × 1 min
			noiseBlocks(s, g, p, int(time.Minute/blockDur))
			ev = s.Events(ev)
		}
		if n := count(ev, EventOpen); n != 0 {
			t.Errorf("mode %v: %d false opens in 1 h of noise", m, n)
		}
		t.Logf("mode %v: threshold %.2f dB after 1 h", m, s.ThresholdDB())
	}
}

// AM carrier at SNR 10 dB after 4 s of noise: open (state and gate) < 50 ms.
func TestSquelch_OpensAt10dBWithin50ms(t *testing.T) {
	for _, m := range []Mode{Auto, SNR} {
		for seed := uint64(1); seed <= 5; seed++ {
			s := newSq(t, Config{Mode: m})
			g := siggen.New(rate, seed)
			start := samples(4 * time.Second)
			iq := make([]complex64, start+samples(time.Second))
			g.Noise(iq, -40)
			g.AM(iq[start:], 300, 1000, 0.6, siggen.DB(-30), 0, 0)
			gate := run(s, iq, 320)
			first := -1
			for i := start - samples(time.Second); i < len(gate); i++ {
				if gate[i] > 0.5 {
					first = i
					break
				}
			}
			lat := time.Duration(float64(first-start) / rate * float64(time.Second))
			if first < start || lat > 50*time.Millisecond {
				t.Errorf("mode %v seed %d: gate opened at %v from the signal start", m, seed, lat)
			}
		}
	}
}

// After the carrier goes away the gate shuts within 20 ms while the
// transmission state holds the 1 s hang, then a single close event with the
// transmission length.
func TestSquelch_TailWithoutNoiseBurst(t *testing.T) {
	s := newSq(t, Config{})
	g := siggen.New(rate, 3)
	start, end := samples(4*time.Second), samples(5500*time.Millisecond)
	iq := make([]complex64, samples(7*time.Second))
	g.Noise(iq, -40)
	g.AM(iq[start:end], 0, 1000, 0.6, siggen.DB(-20), 0, 0)
	gate := make([]float32, len(iq))
	var openAt []bool
	for i := 0; i < len(iq); i += 160 {
		s.Process(iq[i:i+160], 0, gate[i:i+160])
		openAt = append(openAt, s.Open())
	}
	shut := -1
	for i := end; i < len(gate); i++ {
		if gate[i] == 0 {
			shut = i
			break
		}
	}
	if d := time.Duration(float64(shut-end) / rate * float64(time.Second)); shut < 0 || d > 20*time.Millisecond {
		t.Errorf("gate shut %v after the carrier", d)
	}
	var noiseAfter float64
	for i := end; i < len(gate); i++ {
		noiseAfter += float64(gate[i])
	}
	if ms := noiseAfter / rate * 1000; ms > 15 {
		t.Errorf("%.1f ms of noise passed after the carrier", ms)
	}
	if !openAt[(end+samples(900*time.Millisecond))/160] || openAt[(end+samples(1100*time.Millisecond))/160] {
		t.Error("transmission state does not hold the 1 s hang")
	}
	ev := s.Events(nil)
	if count(ev, EventOpen) != 1 || count(ev, EventClose) != 1 {
		t.Fatalf("events %+v", ev)
	}
	for _, e := range ev {
		if e.Kind == EventClose && (math.Abs(e.Duration.Seconds()-1.5) > 0.04 || e.Short) {
			t.Errorf("close event %+v, want ≈1.5 s, not short", e)
		}
	}
}

func TestSquelch_HysteresisAndOpenDelay(t *testing.T) {
	s := newSq(t, Config{Mode: SNR})
	g := siggen.New(rate, 4)
	const n = 1e-4
	noiseBlocks(s, g, n, 2000)
	// 7 dB SNR stays closed (open 9 dB).
	noiseBlocks(s, g, n*(1+math.Pow(10, 0.7)), 500)
	if s.Open() {
		t.Fatal("opened at 7 dB SNR")
	}
	// A 10 ms click at +30 dB is rejected by the 20 ms open delay.
	noiseBlocks(s, g, n*1000, 5)
	noiseBlocks(s, g, n, 100)
	if count(s.Events(nil), EventOpen) != 0 {
		t.Fatal("a 10 ms click opened the squelch")
	}
	// 12 dB opens; dropping to 7.5 dB (above close = 6 dB) keeps it open.
	noiseBlocks(s, g, n*(1+math.Pow(10, 1.2)), 50)
	if !s.Open() {
		t.Fatal("did not open at 12 dB")
	}
	noiseBlocks(s, g, n*(1+math.Pow(10, 0.75)), 1000)
	if !s.Open() || !s.carrier {
		t.Fatal("closed at 7.5 dB (inside the hysteresis)")
	}
	noiseBlocks(s, g, n, 600)
	if s.Open() {
		t.Fatal("still open 1.2 s after the signal")
	}
}

func TestSquelch_ShortTransmissionFlagged(t *testing.T) {
	s := newSq(t, Config{})
	g := siggen.New(rate, 5)
	noiseBlocks(s, g, 1e-4, 2000)
	noiseBlocks(s, g, 1e-2, 50) // 100 ms
	noiseBlocks(s, g, 1e-4, 600)
	var cl *Event
	for _, e := range s.Events(nil) {
		if e.Kind == EventClose {
			cl = &e
		}
	}
	if cl == nil || !cl.Short || cl.Duration > 150*time.Millisecond {
		t.Fatalf("close event %+v, want short ≈100 ms", cl)
	}
}

func TestSquelch_LevelAndOffModes(t *testing.T) {
	s := newSq(t, Config{Mode: Level, LevelDB: -50})
	g := siggen.New(rate, 6)
	noiseBlocks(s, g, 1e-6, 1000) // −60 dBFS
	if s.Open() {
		t.Fatal("level: open at −60 dBFS")
	}
	noiseBlocks(s, g, 1e-4, 100) // −40 dBFS
	if !s.Open() {
		t.Fatal("level: closed at −40 dBFS")
	}
	off := newSq(t, Config{Mode: Off})
	iq := make([]complex64, 3200)
	gate := run(off, iq, 100)
	if !off.Open() || gate[0] != 1 || gate[len(gate)-1] != 1 {
		t.Fatal("off mode is not open")
	}
}

func TestSquelch_AutoTunesFromNoise(t *testing.T) {
	s := newSq(t, Config{})
	g := siggen.New(rate, 8)
	noiseBlocks(s, g, 1e-4, int(61*time.Second/blockDur))
	ev := s.Events(nil)
	if count(ev, EventTuned) != 1 || s.ThresholdDB() != tuneMinDB {
		t.Fatalf("threshold %.2f, events %+v; clean noise should tune to %v dB", s.ThresholdDB(), ev, tuneMinDB)
	}
}

// Found by the engine soak: the onset of every transmission (the
// open-delay blocks, above the threshold but still "closed") was counted as
// noise, so after a minute with a few transmissions the auto threshold went
// to the transmissions' SNR and the channel stopped opening.
func TestSquelch_AutoTuneIgnoresTransmissionOnsets_RegressionT015(t *testing.T) {
	s := newSq(t, Config{})
	g := siggen.New(rate, 9)
	const noise = 1e-4
	var ev []Event
	for range 30 { // 3 s of noise then 1 s at 18 dB SNR: 90 s closed
		noiseBlocks(s, g, noise, int(3*time.Second/blockDur))
		noiseBlocks(s, g, noise*64, int(time.Second/blockDur))
		ev = s.Events(ev)
	}
	noiseBlocks(s, g, noise, int(1500*time.Millisecond/blockDur)) // past the 1 s hang
	ev = s.Events(ev)
	if count(ev, EventTuned) != 1 || s.ThresholdDB() > 12 || count(ev, EventClose) != 30 {
		t.Fatalf("threshold %.2f after transmissions: %d tuned, %d closed", s.ThresholdDB(), count(ev, EventTuned), count(ev, EventClose))
	}
	noiseBlocks(s, g, noise*64, int(time.Second/blockDur))
	if !s.Open() {
		t.Fatal("an 18 dB transmission no longer opens the squelch")
	}
}

func TestSquelch_StuckCarrier(t *testing.T) {
	s := newSq(t, Config{})
	g := siggen.New(rate, 9)
	noiseBlocks(s, g, 1e-4, 2000)
	noiseBlocks(s, g, 1e-2, int(145*time.Second/blockDur)) // 20 dB carrier for 145 s
	ev := s.Events(nil)
	var steps []Event
	for _, e := range ev {
		if e.Kind == EventStuckRaised {
			steps = append(steps, e)
		}
	}
	if len(steps) < 2 || math.Abs(steps[0].At.Seconds()-124) > 0.1 || steps[0].ValueDB != 3 {
		t.Fatalf("stuck steps %+v", steps)
	}
	// Still open at +9 dB offset (threshold 18 dB < 20 dB): it keeps raising
	// until the carrier no longer holds it open.
	noiseBlocks(s, g, 1e-2, int(30*time.Second/blockDur))
	if s.Open() {
		t.Fatalf("still open with offset %.0f dB", s.StuckOffsetDB())
	}
	noiseBlocks(s, g, 1e-4, int(61*time.Second/blockDur))
	if s.StuckOffsetDB() != 0 || count(s.Events(nil), EventStuckCleared) != 1 {
		t.Fatalf("offset %.0f dB not released", s.StuckOffsetDB())
	}
}

func TestSquelch_Learn(t *testing.T) {
	s := newSq(t, Config{Mode: SNR})
	g := siggen.New(rate, 10)
	noiseBlocks(s, g, 1e-4, 2000)
	s.Learn(0)
	if !s.Learning() {
		t.Fatal("not learning")
	}
	noiseBlocks(s, g, 1e-4, int(10*time.Second/blockDur)+1)
	ev := s.Events(nil)
	if s.Learning() || count(ev, EventLearned) != 1 || s.ThresholdDB() < 3 || s.ThresholdDB() > 6 {
		t.Fatalf("threshold %.2f, events %+v", s.ThresholdDB(), ev)
	}
}

// The spectral estimate wins when it is lower (a carrier just filled the
// statistical window), and is ignored when it is higher.
func TestSquelch_SpectralNoiseCombined(t *testing.T) {
	s := newSq(t, Config{})
	g := siggen.New(rate, 11)
	iq := make([]complex64, samples(4*time.Second))
	g.Noise(iq, -40)
	gate := make([]float32, len(iq))
	s.Process(iq, 1e-6, gate) // −60 dBFS spectral
	if math.Abs(s.NoiseDBFS()+60) > 0.01 {
		t.Fatalf("noise %.2f, want the spectral −60", s.NoiseDBFS())
	}
	s2 := newSq(t, Config{})
	s2.Process(iq, 1e-2, gate)
	if math.Abs(s2.NoiseDBFS()+40) > 1 {
		t.Fatalf("noise %.2f, want minimum statistics −40", s2.NoiseDBFS())
	}
}

func TestSquelch_IndependentOfChunking(t *testing.T) {
	g := siggen.New(rate, 12)
	iq := make([]complex64, samples(6*time.Second))
	g.Noise(iq, -40)
	g.AM(iq[samples(4*time.Second):samples(5*time.Second)], 0, 1000, 0.5, 0.05, 0, 0)
	a := run(newSq(t, Config{}), iq, 7)
	b := run(newSq(t, Config{}), iq, 4096)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("gate differs at %d: %v vs %v", i, a[i], b[i])
		}
	}
}

func TestSquelch_ZeroAllocs(t *testing.T) {
	s := newSq(t, Config{})
	g := siggen.New(rate, 13)
	iq := make([]complex64, 1000)
	g.Noise(iq, -40)
	gate := make([]float32, len(iq))
	if a := testing.AllocsPerRun(100, func() { s.Process(iq, 0, gate) }); a != 0 {
		t.Errorf("%v allocs per Process", a)
	}
}

func TestSquelch_InvalidConfig(t *testing.T) {
	for _, c := range []Config{{}, {Rate: rate, Mode: 7}, {Rate: rate, Hang: -1}, {Rate: rate, TuneEvery: time.Millisecond}} {
		if _, err := New(c); err == nil {
			t.Errorf("%+v accepted", c)
		}
	}
	if m, ok := ParseMode("level"); !ok || m != Level || m.String() != "level" {
		t.Error("ParseMode")
	}
	if _, ok := ParseMode("bogus"); ok {
		t.Error("ParseMode accepted bogus")
	}
}

func TestBirdies(t *testing.T) {
	b := RTLBirdies(100e6, 150e6)
	if len(b) != 2 || b[0] != 115.2e6 || b[1] != 144e6 {
		t.Fatalf("birdies %v", b)
	}
	if len(RTLBirdies(118e6, 137e6)) != 0 {
		t.Fatal("no RTL harmonic falls in 118–137 MHz")
	}
	mask := make([]bool, 16)
	BirdieMask(mask, 115.2e6-2000, 1000, b, 0) // bin 2 is 115.2 MHz
	for k, m := range mask {
		if m != (k == 2) {
			t.Fatalf("mask %v", mask)
		}
	}
	pow := []float32{1, 1, 1000, 1, 2, 1, 1, 1}
	var nn NeighborNoise
	if v := nn.Estimate(pow, []bool{false, false, true, false, false, false, false, false}, 2); v != 2 {
		t.Fatalf("neighbour noise %v, want 2", v)
	}
	if a := testing.AllocsPerRun(20, func() { nn.Estimate(pow, nil, 1) }); a != 0 {
		t.Errorf("%v allocs", a)
	}
	tr := NewBirdieTracker(8)
	g := siggen.New(rate, 14)
	spec := make([]float32, 8)
	for range 4 * birdieMemory {
		for i := range spec {
			spec[i] = float32(g.Exp())
		}
		spec[5] = 100
		tr.Update(spec)
	}
	for k, m := range tr.Mask() {
		if m != (k == 5) {
			t.Fatalf("tracker mask %v", tr.Mask())
		}
	}
}

func TestSquelch_Reset(t *testing.T) {
	s := newSq(t, Config{})
	g := siggen.New(rate, 15)
	noiseBlocks(s, g, 1e-4, 2000)
	noiseBlocks(s, g, 1e-2, 100)
	s.Reset()
	if s.Open() || s.Now() != 0 || s.NoiseDBFS() != floorDB || len(s.Events(nil)) != 0 {
		t.Fatalf("not reset: open %v now %v noise %v", s.Open(), s.Now(), s.NoiseDBFS())
	}
}

// Shut reports exactly whether the last Process wrote zeros only, on noise,
// through an opening (the ramp) and in chunks of any size.
func TestSquelch_ShutMatchesTheGate(t *testing.T) {
	for _, chunk := range []int{1, 31, 320, 1000} {
		s := newSq(t, Config{Mode: SNR})
		g := siggen.New(rate, 7)
		start := samples(4 * time.Second)
		iq := make([]complex64, start+samples(time.Second))
		g.Noise(iq, -40)
		g.AM(iq[start:], 300, 1000, 0.6, siggen.DB(-30), 0, 0)
		gate := make([]float32, chunk)
		var shut, open int
		for i := 0; i < len(iq); i += chunk {
			j := min(i+chunk, len(iq))
			s.Process(iq[i:j], 0, gate[:j-i])
			zero := true
			for _, v := range gate[:j-i] {
				zero = zero && v == 0
			}
			if s.Shut() != zero {
				t.Fatalf("chunk %d at %d: Shut %v, gate all zero %v", chunk, i, s.Shut(), zero)
			}
			if zero {
				shut++
			} else {
				open++
			}
		}
		if shut == 0 || open == 0 {
			t.Errorf("chunk %d: %d shut and %d open calls, want both", chunk, shut, open)
		}
	}
}
