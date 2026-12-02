package main

import (
	"context"
	"os"
	"runtime"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// procsEvery is how often the GOMAXPROCS controller looks at the load.
const procsEvery = 5 * time.Second

// manageProcs starts the standalone receiver with the profile's GOMAXPROCS
// floor and follows the pipelines' measured load (engine.ProcsFor) until ctx
// ends. It does nothing for a profile without a floor (desktop) or when the
// operator set GOMAXPROCS. It returns at once; the controller runs in its own
// goroutine.
func manageProcs(ctx context.Context, p engine.Profile, load func() float64, logf func(string, ...any)) {
	if p.MinProcs <= 0 || os.Getenv("GOMAXPROCS") != "" {
		return
	}
	cpus := runtime.NumCPU()
	cur := min(p.MinProcs, cpus)
	runtime.GOMAXPROCS(cur)
	logf("airband: %s profile, GOMAXPROCS %d of %d CPUs (raised with the load)", p.Board, cur, cpus)
	go func() {
		defer func() { _ = recover() }() // never take the receiver down
		t := time.NewTicker(procsEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if next := engine.ProcsFor(cur, p.MinProcs, cpus, load()); next != cur {
					runtime.GOMAXPROCS(next)
					logf("airband: GOMAXPROCS %d → %d", cur, next)
					cur = next
				}
			}
		}
	}()
}

// pipelineLoad sums the dongles' processing load (cores).
func pipelineLoad(e *engine.Engine) float64 {
	var sum float64
	for _, d := range e.Metrics().Devices {
		sum += d.Load.Total
	}
	return sum
}
