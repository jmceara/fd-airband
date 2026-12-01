package engine

import (
	"sync"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/planner"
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
