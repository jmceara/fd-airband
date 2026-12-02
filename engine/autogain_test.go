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

func TestGainController_StepsAtMostOncePerWindow(t *testing.T) {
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
	// clipping while a squelch is open: an overloaded converter spoils the transmission anyway, so it steps down
	for i := 0; i < 99; i++ {
		now += 100 * time.Millisecond
		clip(1)
		if _, _, ok := c.decide(now, true); ok {
			t.Fatal("stepped before the window ended")
		}
	}
	now += 100 * time.Millisecond
	clip(1)
	if db, _, ok := c.decide(now, true); !ok || db != 10 {
		t.Fatalf("clipping during a transmission: %v %v", db, ok)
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
	// a floor well above the ADC noise and no clipping: it stays (from the first window holding only such blocks; the
	// judgement of the last step up is dropped, the jump to -13 dBFS here is the test's, not the step's)
	c.winStart, c.clipped, c.total, c.floor, c.upJudge = now, 0, 0, 0, false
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

// TestGainController_OpenSquelchDefersAStepUpAtMost30s_Regression1202: a
// squelch that stays open (it opened on the noise of the previous step) used
// to freeze the controller for good; now it waits gainOpenDefer and decides.
func TestGainController_OpenSquelchDefersAStepUpAtMost30s_Regression1202(t *testing.T) {
	c := newGainController([]float64{10, 20, 30, 40})
	quiet := math.Pow(10, (adcNoiseDBFS+3)/10)
	var now time.Duration
	feed := func(d time.Duration, open bool) (bool, time.Duration) {
		for end := now + d; now < end; {
			now += 100 * time.Millisecond
			c.observe(0, 1000, quiet)
			if _, _, ok := c.decide(now, open); ok {
				return true, now
			}
		}
		return false, now
	}
	if ok, _ := feed(gainWindow-time.Millisecond, true); ok {
		t.Fatal("stepped before the window ended")
	}
	ok, at := feed(gainOpenDefer+2*time.Second, true)
	if !ok || c.gainDB() != 40 {
		t.Fatalf("a squelch open for good held the step up: ok %v gain %v", ok, c.gainDB())
	}
	if at < gainWindow+gainOpenDefer-time.Second {
		t.Fatalf("stepped after %v, before the defer ran out", at)
	}
}

// TestGainController_UndoesAStepUpThatOnlyRaisedTheNoise: when the floor
// follows the gain dB for dB the extra gain bought nothing; the controller
// goes back and does not try again for gainCeilHold. A step up that lifted
// the floor by less (the converter's noise still mattered) stays.
func TestGainController_UndoesAStepUpThatOnlyRaisedTheNoise(t *testing.T) {
	c := newGainController([]float64{20, 30, 33})
	floorDB := adcNoiseDBFS + 5
	var now time.Duration
	window := func() (float64, string, bool) {
		for {
			now += 100 * time.Millisecond
			c.observe(0, 1000, math.Pow(10, floorDB/10))
			if db, why, ok := c.decide(now, false); ok || now-c.winStart == 0 {
				return db, why, ok
			}
		}
	}
	if db, why, ok := window(); !ok || db != 33 || why != "floor" {
		t.Fatalf("first window: %v %q %v", db, why, ok)
	}
	floorDB += 2.9 // the 3 dB step lifted the floor 2.9 dB: the antenna's noise
	if db, why, ok := window(); !ok || db != 30 || why != "ceiling" {
		t.Fatalf("judge window: %v %q %v", db, why, ok)
	}
	if c.upAfter != now+gainCeilHold {
		t.Fatalf("hold %v", c.upAfter-now)
	}
	floorDB -= 2.9
	for now < c.upAfter-gainWindow {
		if _, _, ok := window(); ok {
			t.Fatalf("stepped up during the ceiling hold (%v)", now)
		}
	}

	// the same step lifting the floor 1 dB: the converter's noise still dominated, the step stays
	d := newGainController([]float64{20, 30, 33})
	c, now, floorDB = d, 0, adcNoiseDBFS+2
	if _, why, ok := window(); !ok || why != "floor" {
		t.Fatalf("second controller first window: %q %v", why, ok)
	}
	floorDB += 1
	if _, why, ok := window(); ok {
		t.Fatalf("a useful step was undone (%q)", why)
	}
	if c.gainDB() != 33 {
		t.Fatalf("gain %v", c.gainDB())
	}
}

// TestEngine_SmartGainStepUpDoesNotOpenTheSquelch_Regression1202: a quiet
// 8-bit dongle is stepped up 10 dB (its floor sits under the converter's noise
// + 10 dB) and back down when the floor follows (the ceiling); every chain of
// the dongle hears of each step, so the noise that is now 10 dB louder does not
// open the channel's squelch (9 dB in auto mode).
// Before, the squelch floor rose at most 0.5 dB/s, opened on noise and held the
// gain there for good.
func TestEngine_SmartGainStepUpDoesNotOpenTheSquelch_Regression1202(t *testing.T) {
	checkGoroutines(t)
	dev := newSynth("d0", testRate, 4096)
	dev.cu8, dev.gains = true, []float64{0, 10, 20, 30, 40, 50}
	dev.noise = 1.8e-4 // the floor ~-40 dBFS at 30 dB (just under the converter's noise + 10 dB), 10 dB more at 40 dB
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 4})
	ev, cancel := e.Subscribe(4096)
	defer cancel()
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("twr", 100_050_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "40 s of stream", func() bool { return k.at("d0") >= 40*time.Second })
	var gains []Event
	opens := 0
	for len(ev) > 0 {
		switch x := <-ev; {
		case x.Kind == EventGain:
			gains = append(gains, x)
		case x.Kind == EventSquelch && x.Open:
			opens++
		}
	}
	// up to 40 dB, and back: the floor followed the step dB for dB (the noise is the "antenna's")
	if len(gains) != 2 || gains[0].ValueDB != 40 || gains[0].State != "floor" || gains[1].ValueDB != 30 ||
		gains[1].State != "ceiling" {
		t.Fatalf("gain events %+v", gains)
	}
	if opens != 0 {
		t.Fatalf("the squelch opened %d times on noise after the gain step", opens)
	}
}
