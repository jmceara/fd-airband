package engine

import (
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/planner"
)

// A device on one window streams long blocks; a scanning one keeps the
// driver's default, since the scanner steps once per block.
func TestEngine_BlockLengthFollowsThePlanMode(t *testing.T) {
	for _, c := range []struct {
		name  string
		mode  string
		chans []config.Channel
		want  time.Duration
	}{
		{"fixed", planner.ModeFixed, []config.Channel{channel("a", 118_050_000), channel("b", 118_100_000)}, fixedBlock},
		{"scan", planner.ModeScan, []config.Channel{channel("a", 118_100_000), channel("b", 121_500_000),
			channel("c", 127_000_000)}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			checkGoroutines(t)
			dev := newSynth("d0", testRate, 2048)
			e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 2})
			cfg := baseConfig(testRate, "d0")
			cfg.Channels = c.chans
			if err := e.Apply(cfg); err != nil {
				t.Fatal(err)
			}
			if p := e.Plan(); p.Mode != c.mode {
				t.Fatalf("plan %s: %s", p.Mode, p.Summary)
			}
			k.waitFor(t, "the stream", func() bool { return dev.pushed.Load() > 0 })
			if got, set := dev.blockLength(); !set || got != c.want {
				t.Errorf("block length %v (set %v), want %v", got, set, c.want)
			}
		})
	}
}
