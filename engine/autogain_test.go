package engine

import (
	"math"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-sdr/driver"
)

func TestCU8Stats_CountsClippedAndPower(t *testing.T) {
	b := []byte{0, 255, 128, 127, 255, 1}
	c, pw := cu8Stats(b)
	if c != 3 {
		t.Fatalf("clipped %d", c)
	}
	// (127.5² + 127.5² + 0.5² + 0.5² + 127.5² + 126.5²) / 127.5² / 3 pairs
	want := (3*127.5*127.5 + 0.25 + 0.25 + 126.5*126.5) / (127.5 * 127.5) / 3
	if math.Abs(pw-want) > 1e-12 {
		t.Fatalf("power %v want %v", pw, want)
	}
	if c, pw := cu8Stats(nil); c != 0 || pw != 0 {
		t.Fatal("empty block")
	}
}

func TestGainController_StepsAtMostOncePerWindowAndNeverWhileOpen(t *testing.T) {
	if newGainController([]float64{10}) != nil {
		t.Fatal("a one-entry table cannot be stepped")
	}
	c := newGainController([]float64{40, 0, 10, 20, 30}) // unsorted on purpose
	if c.gainDB() != 30 {
		t.Fatalf("start %v", c.gainDB())
	}
	noisy := 0.05 // -13 dBFS: far above the ADC noise
	clip := func(n int) { c.observe(n*2, 1000, noisy) }
	var now time.Duration
	// clipping 0.2 %: one step down per 10 s window, not more
	for i := 0; i < 99; i++ {
		now += 100 * time.Millisecond
		clip(1)
		if _, _, ok := c.decide(now, false); ok {
			t.Fatalf("stepped before the window ended (%v)", now)
		}
	}
	now += 100 * time.Millisecond
	clip(1)
	if db, why, ok := c.decide(now, false); !ok || db != 20 || why != "clip" {
		t.Fatalf("step %v %q %v", db, why, ok)
	}
	// clipping while a squelch is open: the window ends but nothing moves until it closes
	for i := 0; i < 120; i++ {
		now += 100 * time.Millisecond
		clip(1)
		if _, _, ok := c.decide(now, true); ok {
			t.Fatal("stepped during a transmission")
		}
	}
	if db, _, ok := c.decide(now, false); !ok || db != 10 {
		t.Fatalf("after the transmission: %v %v", db, ok)
	}
	// no clipping and a floor under the ADC noise: up — but only after the hold that follows a step down
	quiet := math.Pow(10, (adcNoiseDBFS+3)/10)
	steps := c.steps
	for now+100*time.Millisecond < c.upAfter {
		now += 100 * time.Millisecond
		c.observe(0, 1000, quiet)
		if _, _, ok := c.decide(now, false); ok {
			t.Fatalf("stepped up during the hold (%v)", now)
		}
	}
	for i := 0; i < 100; i++ {
		now += 100 * time.Millisecond
		c.observe(0, 1000, quiet)
		c.decide(now, false)
	}
	if c.gainDB() != 20 || c.steps != steps+1 {
		t.Fatalf("up step: gain %v steps %d", c.gainDB(), c.steps)
	}
	m := c.metrics()
	if m.Mode != GainModeSmart || m.DB != 20 || m.FloorDBFS > adcNoiseDBFS+gainFloorMarginDB {
		t.Fatalf("metrics %+v", m)
	}
	// a floor well above the ADC noise and no clipping: it stays (from the first window holding only such blocks)
	c.winStart, c.clipped, c.total, c.floor = now, 0, 0, 0
	for i := 0; i < 200; i++ {
		now += 100 * time.Millisecond
		c.observe(0, 1000, noisy)
		if _, _, ok := c.decide(now, false); ok {
			t.Fatal("stepped without a reason")
		}
	}
}

// TestEngine_SmartGainStepsDownOnSimulatedSaturation: an 8-bit dongle whose noise clips the ADC at the starting gain
// (30 dB) is stepped down once, after the first 10 s window, and then left alone; the step is published as an event and
// the metrics say who controls the gain. With the switch off, "auto" is the tuner's AGC again.
func TestEngine_SmartGainStepsDownOnSimulatedSaturation(t *testing.T) {
	checkGoroutines(t)
	dev := newSynth("d0", testRate, 4096)
	dev.cu8, dev.gains = true, []float64{0, 10, 20, 30, 40}
	dev.noise = 0.02 // σ = 0.63 of full scale at 30 dB: about 11 % of the samples clip; at 20 dB none
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 4})
	ev, cancel := e.Subscribe(256)
	defer cancel()
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("twr", 100_050_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "25 s of stream", func() bool { return k.at("d0") >= 25*time.Second })
	calls := dev.gainCalls()
	if len(calls) != 2 || calls[0].Mode != driver.GainDB || calls[0].DB != 30 || calls[1].DB != 20 {
		t.Fatalf("gain calls %+v", calls)
	}
	var got []Event
	for len(ev) > 0 {
		if x := <-ev; x.Kind == EventGain {
			got = append(got, x)
		}
	}
	if len(got) != 1 || got[0].ValueDB != 20 || got[0].State != "clip" || got[0].Device != "d0" {
		t.Fatalf("gain events %+v", got)
	}
	// Gaussian noise still clips a 5σ sample now and then at 20 dB: the window after the step must only stay under the
	// "no clipping" bound, and must not count the blocks captured at 30 dB before the step reached the tuner.
	if g := devMetrics(e, "d0").Gain; g == nil || g.Mode != GainModeSmart || g.DB != 20 || g.Steps != 1 || g.ClipPct >= gainClipLow*100 {
		t.Fatalf("metrics %+v", g)
	}

	off := false
	cfg.Devices[0].SmartGain = &off
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "the switch", func() bool {
		g := devMetrics(e, "d0").Gain
		return g != nil && g.Mode == GainModeTuner
	})
	if calls := dev.gainCalls(); calls[len(calls)-1].Mode != driver.GainAuto {
		t.Fatalf("switch off: %+v", calls)
	}
}

// TestEngine_SmartGainLeavesFixedGainAndWideFormats: a fixed gain is never stepped, and a receiver that is not 8-bit
// (no table) keeps the tuner's AGC.
func TestEngine_SmartGainLeavesFixedGainAndWideFormats(t *testing.T) {
	checkGoroutines(t)
	dev := newSynth("d0", testRate, 4096)
	dev.cu8, dev.gains, dev.noise = true, []float64{0, 10, 20, 30, 40}, 0.02
	wide := newSynth("d1", testRate, 4096) // cf32, no gain table
	e, k := newEngine(t, Options{Opener: synthOpener(dev, wide), Lossless: true, QueueBlocks: 4})
	cfg := baseConfig(testRate, "d0", "d1")
	cfg.Devices[0].Gain = "40"
	cfg.Channels = []config.Channel{channel("twr", 100_050_000), channel("app", 110_050_000)} // one window per dongle
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "15 s of stream", func() bool { return k.at("d0") >= 15*time.Second })
	if calls := dev.gainCalls(); len(calls) != 1 || calls[0].DB != 40 {
		t.Fatalf("fixed gain touched: %+v", calls)
	}
	if g := devMetrics(e, "d0").Gain; g == nil || g.Mode != GainModeFixed || g.DB != 40 {
		t.Fatalf("metrics %+v", g)
	}
	if calls := wide.gainCalls(); len(calls) != 1 || calls[0].Mode != driver.GainAuto {
		t.Fatalf("cf32 receiver: %+v", calls)
	}
}
