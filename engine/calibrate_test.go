package engine

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/calib"
	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// TestEngine_MeasureCarrierOnShiftedDongle: a dongle whose reference runs 7.3 ppm fast shows a known carrier 7.3 ppm
// low; MeasureCarrier finds it to better than 0.2 ppm. The drift tracker measures the same error from the 12 s
// transmissions without moving the correction (2 ppm a day). Frequencies outside the tuned band and unknown devices fail.
func TestEngine_MeasureCarrierOnShiftedDongle(t *testing.T) {
	checkGoroutines(t)
	const nominal = 118_050_000
	dev := newSynth("d0", testRate, 4096, carrier{freqHz: nominal, amp: 0.1, toneHz: 1000, from: 1, to: 13, periodS: 15})
	dev.ppmCaps, dev.xtalPPM = true, 7.3
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 4})
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("atis", nominal)}
	cfg.Devices[0].PPM = 2 // configured: the residual error is 7.3 − 2
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "the carrier", func() bool { return k.at("d0") > 1500*time.Millisecond })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	m, err := e.MeasureCarrier(ctx, "d0", nominal, 0)
	if err != nil {
		t.Fatal(err)
	}
	errPPM := calib.ErrorPPM(m.MeasuredHz, nominal)
	if math.Abs(errPPM-(-5.3)) >= 0.2 || m.PPM != 2 || m.SNRDB < 30 {
		t.Fatalf("measurement %+v: error %.3f ppm", m, errPPM)
	}
	if c := calib.Correction(float64(m.PPM), errPPM); math.Abs(c-7.3) >= 0.2 {
		t.Fatalf("correction %.2f", c)
	}

	if _, err := e.MeasureCarrier(ctx, "d0", 125_000_000, 0); !errors.Is(err, ErrNotTuned) {
		t.Fatalf("outside the band: %v", err)
	}
	if _, err := e.MeasureCarrier(ctx, "nope", nominal, 0); !errors.Is(err, ErrDeviceNotRunning) {
		t.Fatalf("unknown device: %v", err)
	}

	k.waitFor(t, "two drift measurements", func() bool {
		p := devMetrics(e, "d0").PPM
		return p != nil && p.Observations >= 2
	})
	p := devMetrics(e, "d0").PPM
	if !p.Tracking || p.Applied != 2 || p.Offset != 0 || math.Abs(p.MeasuredPPM-(-5.3)) > 0.3 || math.Abs(p.DriftPPM) > 0.1 {
		t.Fatalf("ppm metrics %+v", p)
	}
	if calls := dev.ppmCalls(); len(calls) != 1 || calls[0] != 2 {
		t.Fatalf("ppm calls %v", calls)
	}

	// a new configured correction (what "apply" of a calibration writes) starts the tracking over
	cfg.Devices[0].PPM = 7
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "the new correction", func() bool {
		p := devMetrics(e, "d0").PPM
		return p != nil && p.Applied == 7 && p.Observations == 0
	})
	off := false
	cfg.Devices[0].PPMTracking = &off
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "tracking off", func() bool {
		p := devMetrics(e, "d0").PPM
		return p != nil && !p.Tracking
	})
}

// TestPipeline_FollowDriftMovesTheCorrectionByWholePPM: once the slow estimate reaches a whole ppm the correction moves
// against it, the tracker is shifted and an event says so; it never goes further than driftMaxOffset.
func TestPipeline_FollowDriftMovesTheCorrectionByWholePPM(t *testing.T) {
	dev := newSynth("d0", testRate, 1024)
	dev.ppmCaps = true
	e, err := New(Options{Opener: synthOpener(dev)})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	ev, unsub := e.Subscribe(16)
	defer unsub()
	p := &pipeline{e: e, id: "d0", dev: dev, devCfg: config.Device{PPM: 3}, ppmApplied: 3, drift: calib.NewDrift(calib.DriftConfig{})}
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tm := t0
	for i := 0; i < 3*24*60; i++ { // three days of transmissions 2.4 ppm high
		tm = t0.Add(time.Duration(i) * time.Minute)
		p.drift.Observe(tm, 2.4+float64(p.ppmOffset), 10*time.Second, 30)
		p.followDrift(tm)
	}
	if p.ppmOffset != -2 || p.ppmApplied != 1 {
		t.Fatalf("offset %d applied %d", p.ppmOffset, p.ppmApplied)
	}
	if calls := dev.ppmCalls(); len(calls) != 2 || calls[0] != 2 || calls[1] != 1 {
		t.Fatalf("ppm calls %v", calls)
	}
	n := 0
	for len(ev) > 0 {
		if x := <-ev; x.Kind == EventPPM && x.Device == "d0" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("%d ppm events", n)
	}
	p.ppmOffset = driftMaxOffset
	p.drift.Shift(-5)
	p.followDrift(tm.Add(48 * time.Hour))
	if p.ppmOffset != driftMaxOffset {
		t.Fatalf("went past the limit: %d", p.ppmOffset)
	}
}
