package engine

import (
	"math"
	"slices"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-sdr/dsp/spectrum"
)

// centreExcess is how far the centre bin of a spectrum frame stands above the median bin, in dB.
func centreExcess(bins []uint8) float64 {
	s := slices.Clone(bins)
	slices.Sort(s)
	return (float64(bins[len(bins)/2]) - float64(s[len(s)/2])) * spectrum.StepDB
}

// nextFrame drains what is queued and returns a frame computed after now.
func nextFrame(t *testing.T, c <-chan SpectrumFrame, k *ticker) SpectrumFrame {
	t.Helper()
	before := k.at("d0")
	k.waitFor(t, "fresh stream", func() bool { return k.at("d0") > before+300*time.Millisecond })
	for {
		select {
		case <-c:
		default:
			return <-c
		}
	}
}

// the DC offset of the device is removed before the channelizer and the spectrum, the measured
// offset is reported, and iq_correction=false (hot) brings the centre line back.
func TestEngine_IQCorrectionRemovesTheCentreLine(t *testing.T) {
	checkGoroutines(t)
	dev := newSynth("d0", testRate, 2048, carrier{freqHz: 118_100_000, amp: 0.1, toneHz: 1000, alwaysOnline: true})
	dev.dc = complex(0.05, -0.03)
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 2})
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("a", 118_100_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "stream", func() bool { return k.at("d0") > 500*time.Millisecond })
	w, err := e.WatchSpectrum("d0", 30)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	f := nextFrame(t, w.C(), k)
	t.Logf("on: centre bin %.1f dB above the median", centreExcess(f.Bins))
	if x := centreExcess(f.Bins); x > 12 { // a noise bin rarely sits 12 dB above the median (p ≈ 2e-5)
		t.Errorf("correction on: centre bin %.1f dB above the floor", x)
	}
	m := devMetrics(e, "d0").IQ
	want := 20 * math.Log10(math.Hypot(0.05, 0.03))
	if m == nil || !m.On || math.Abs(m.DCDBFS-want) > 0.5 {
		t.Fatalf("iq metrics %+v, want on and dc %.1f dBFS", m, want)
	}

	off := false
	cfg.Devices[0].IQCorrection = &off
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "switched off", func() bool { m := devMetrics(e, "d0").IQ; return m != nil && !m.On })
	f = nextFrame(t, w.C(), k)
	t.Logf("off: centre bin %.1f dB above the median", centreExcess(f.Bins))
	if x := centreExcess(f.Bins); x < 20 {
		t.Errorf("correction off: centre bin only %.1f dB above the floor", x)
	}
	if dev.closed.Load() {
		t.Error("switching iq_correction reopened the device")
	}
	if m := devMetrics(e, "d0").IQ; math.Abs(m.DCDBFS-want) > 0.5 {
		t.Errorf("switched off, the offset is no longer measured: %+v", m)
	}
}
