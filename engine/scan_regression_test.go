package engine

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/planner"
)

// A priority channel in a scan plan on a fixed-centre source (IQ file): the
// scanner re-picks the window already tuned, and setWindow used to append its
// channels to p.active again, so one chain ran on two workers at once
// (panic in the noise reduction). Every window set must list each channel once.
func TestSetWindow_RegressionPriorityDoubleActive(t *testing.T) {
	checkGoroutines(t)
	const centre = 118_100_000
	dev := newSynth("d0", testRate, 2048,
		carrier{freqHz: 118_050_000, amp: 0.1, toneHz: 700, from: 0.5, to: 1.5, periodS: 2},
		carrier{freqHz: 118_150_000, amp: 0.1, toneHz: 900, from: 1, to: 1.8, periodS: 2.5})
	dev.fixedHz, dev.centre = centre, centre
	var mu sync.Mutex
	var sets, dups int
	var bad []string
	o := Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 2, Workers: 4}
	o.onActive = func(_ string, ids []string) {
		mu.Lock()
		defer mu.Unlock()
		sets++
		seen := map[string]bool{}
		for _, id := range ids {
			if seen[id] {
				dups++
				bad = append(bad, id)
			}
			seen[id] = true
		}
	}
	e, k := newEngine(t, o)
	cfg := baseConfig(testRate, "d0")
	prio := channel("p", 118_050_000)
	prio.Priority = true
	cfg.Channels = []config.Channel{channel("a", 118_000_000), prio, channel("c", 118_150_000), channel("d", 118_200_000)}
	cfg.Scan.DwellMs = 50
	cfg.Scan.PriorityRevisit = 200
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	if p := e.Plan(); p.Mode != planner.ModeScan || len(p.Windows) < 2 {
		t.Fatalf("plan %s with %d windows: %s", p.Mode, len(p.Windows), p.Summary)
	}
	k.waitFor(t, "6 s of stream", func() bool { return k.at("d0") >= 6*time.Second })
	mu.Lock()
	defer mu.Unlock()
	if sets < 10 {
		t.Errorf("only %d windows set in 6 s", sets)
	}
	if dups > 0 {
		t.Errorf("%d channels entered p.active twice: %v", dups, bad)
	}
}

// logLines collects the engine's log (Options.Logf) for the tests.
type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) logf(format string, args ...any) {
	l.mu.Lock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
	l.mu.Unlock()
}

// count returns how many lines contain sub.
func (l *logLines) count(sub string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, s := range l.lines {
		if strings.Contains(s, sub) {
			n++
		}
	}
	return n
}

// TestScan_MaxHoldCutCountsTheTransmission_Regression072: a channel that holds
// the scanner until its max hold runs out is cut when the dongle moves on. The
// cut closes the opening like the squelch would: a transmission is credited (or
// no voice, when the detector heard none, never neither), the close event says
// Cut, and the log names the channel and the verdict, so a long opening that
// never shows as a transmission can be told apart in the journal.
func TestScan_MaxHoldCutCountsTheTransmission_Regression072(t *testing.T) {
	for _, tc := range []struct {
		name    string
		vad     bool
		toneHz  float64
		verdict string
	}{
		{"tone, no detector", false, 800, "transmission"},
		{"empty carrier, detector on", true, 0, "no voice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkGoroutines(t)
			dev := newSynth("d0", testRate, 2048,
				carrier{freqHz: 123_450_000, amp: 0.1, toneHz: tc.toneHz, from: 3, to: 7})
			var lg logLines
			e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 2, Logf: lg.logf})
			ev, cancel := e.Subscribe(8192)
			defer cancel()
			cfg := baseConfig(testRate, "d0")
			cfg.Watch.VAD = tc.vad
			minMs := 1500 // the 1 s hold is shorter than this: the synthetic empty carrier is dropped by the minimum, not by the rhythm
			cfg.Watch.VADMinVoiceMs = &minMs
			cfg.Scan.MaxHoldS = 1
			cfg.Channels = []config.Channel{channel("a", 118_100_000), channel("b", 123_450_000), channel("c", 127_000_000)}
			if err := e.Apply(cfg); err != nil {
				t.Fatal(err)
			}
			if p := e.Plan(); p.Mode != planner.ModeScan || len(p.Windows) != 3 {
				t.Fatalf("plan %s: %s", p.Mode, p.Summary)
			}
			k.waitFor(t, "10 s of stream", func() bool { return k.at("d0") >= 10*time.Second })
			var cuts, kept, noVoice int
			for len(ev) > 0 {
				x := <-ev
				if x.Kind != EventSquelch || x.Open || x.Channel != "b" {
					continue
				}
				if x.Cut {
					cuts++
					if x.NoVoice != tc.vad {
						t.Errorf("cut verdict %+v", x)
					}
				}
				switch {
				case x.NoVoice:
					noVoice++
				case !x.Short:
					kept++
				}
			}
			// a carrier of 4 s and a max hold of 1 s: cut (after the cut the chain restarts and its noise floor learns
			// the carrier, as it would for a stuck one)
			if cuts < 1 {
				t.Fatalf("%d max-hold cuts of channel b", cuts)
			}
			c := chanMetrics(e, "b")
			if int(c.Transmissions) != kept || int(c.NoVoice) != noVoice {
				t.Errorf("metrics %d transmissions, %d no voice; events %d kept, %d no voice", c.Transmissions, c.NoVoice,
					kept, noVoice)
			}
			if tc.vad && c.Transmissions != 0 || !tc.vad && c.Transmissions < uint64(cuts) {
				t.Errorf("channel b: %d transmissions for %d cuts", c.Transmissions, cuts)
			}
			if n := lg.count("channel b cut by the scan max hold (" + tc.verdict + ")"); n != cuts {
				t.Errorf("%d log lines for %d cuts", n, cuts)
			}
		})
	}
}

// A scanning dongle reports what its window changes cost: the three intervals exist and are sane.
func TestScan_RetuneStatsMeasured(t *testing.T) {
	checkGoroutines(t)
	dev := newSynth("d0", testRate, 2048)
	o := Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 2, Workers: 2}
	e, k := newEngine(t, o)
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("a", 118_000_000), channel("b", 125_000_000), channel("c", 131_000_000)}
	cfg.Scan.DwellMs = 50
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "4 s of stream", func() bool { return k.at("d0") >= 4*time.Second })
	var rs *RetuneStats
	k.waitFor(t, "retune stats", func() bool {
		for _, d := range e.Metrics().Devices {
			if d.ID == "d0" && d.Retune != nil && d.Retune.Count >= 3 {
				rs = d.Retune
				return true
			}
		}
		return false
	})
	if rs.SetCenter.P50 < 0 || rs.FirstValid.P95 < rs.FirstValid.P50 || rs.Squelch.Max < rs.Squelch.P50 {
		t.Errorf("inconsistent statistics: %+v", rs)
	}
}

func TestQuantiles(t *testing.T) {
	q := quantiles([]float64{5, 1, 3, 2, 4})
	if q.P50 != 3 || q.Max != 5 || q.P95 != 5 {
		t.Errorf("quantiles %+v", q)
	}
	if quantiles(nil) != (Quantiles{}) {
		t.Error("empty input must give zeros")
	}
}

func retunesIn(t *testing.T, dwellMs, probeMs int) uint64 {
	t.Helper()
	dev := newSynth("d0", testRate, 2048)
	o := Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 2, Workers: 2}
	e, k := newEngine(t, o)
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("a", 118_000_000), channel("b", 125_000_000), channel("c", 131_000_000)}
	cfg.Scan.DwellMs, cfg.Scan.ProbeMs = dwellMs, probeMs
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "6 s of stream", func() bool { return k.at("d0") >= 6*time.Second })
	for _, d := range e.Metrics().Devices {
		if d.ID == "d0" {
			return d.Retunes
		}
	}
	return 0
}

// With the probe on, windows without a carrier are left long before the dwell: more windows per second of stream.
func TestScan_ProbeShortensTheCycleOnEmptyWindows(t *testing.T) {
	checkGoroutines(t)
	off := retunesIn(t, 600, 0)
	on := retunesIn(t, 600, 30)
	if on < off*2 {
		t.Errorf("retunes with probe %d, without %d: the probe did not shorten the cycle", on, off)
	}
}
