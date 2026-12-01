package engine

import (
	"context"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-sdr/driver"
)

// Switching one dongle off releases only that one; the other keeps its
// stream, and switching it back on reopens it without restarting anything.
func TestApply_SwitchOneDeviceOffAndOn(t *testing.T) {
	checkGoroutines(t)
	opened := map[string][]*synthDev{}
	opener := OpenerFunc(func(_ context.Context, d config.Device) (driver.Device, error) {
		s := newSynth(d.ID, testRate, 2048)
		opened[d.ID] = append(opened[d.ID], s) // Open runs under the engine's lock
		return s, nil
	})
	k := newTicker()
	e, err := New(Options{Opener: opener, onBlock: k.hook})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })
	cfg := baseConfig(testRate, "d0", "d1")
	cfg.Channels = []config.Channel{channel("a", 118_100_000), channel("b", 127_000_000)}
	apply := func(d1On bool) {
		t.Helper()
		cfg.Devices[1].Enabled = d1On
		if err := e.Apply(cfg); err != nil {
			t.Fatal(err)
		}
	}
	apply(false)
	if len(opened["d1"]) != 0 {
		t.Fatal("a switched-off dongle was opened")
	}
	apply(true)
	apply(false)
	if len(opened["d1"]) != 1 || !opened["d1"][0].closed.Load() {
		t.Fatal("switching off must release the dongle")
	}
	if len(opened["d0"]) != 1 || opened["d0"][0].closed.Load() {
		t.Fatal("the other dongle must not be touched")
	}
	before := k.at("d0")
	k.waitFor(t, "d0 still streaming", func() bool { return k.at("d0") > before+200*time.Millisecond })
	apply(true)
	if len(opened["d1"]) != 2 || opened["d1"][1].closed.Load() {
		t.Fatal("switching on must reopen the dongle")
	}
}
