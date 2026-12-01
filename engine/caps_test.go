package engine

import (
	"context"
	"sync/atomic"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-sdr/driver"
)

// feedDev is a synthetic dongle with a switchable antenna feed that reads its state back.
type feedDev struct {
	*synthDev
	locked bool
	on     atomic.Bool
	sets   atomic.Int32
}

func (d *feedDev) Capabilities() driver.Capabilities {
	c := d.synthDev.Capabilities()
	c.BiasTee, c.BiasTeeLocked, c.PPM = true, d.locked, true
	c.GainsDB = []float64{0, 9.9, 49.6}
	return c
}
func (d *feedDev) SetBiasTee(on bool) error { d.sets.Add(1); d.on.Store(on); return nil }
func (d *feedDev) BiasTee() (bool, error)   { return d.on.Load(), nil }

func feedOpener(d driver.Device, id string) Opener {
	return OpenerFunc(func(_ context.Context, c config.Device) (driver.Device, error) {
		if c.ID != id {
			return nil, driver.ErrNotFound
		}
		return d, nil
	})
}

// GET devices shows the driver's Capabilities and the antenna feed as the hardware confirms it.
func TestMetrics_DeviceCapsCarryTheBiasTeeReadBack(t *testing.T) {
	checkGoroutines(t)
	dev := &feedDev{synthDev: newSynth("d0", testRate, 2048), locked: false}
	e, k := newEngine(t, Options{Opener: feedOpener(dev, "d0"), Lossless: true, QueueBlocks: 4})
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("twr", 118_050_000)}
	cfg.Devices[0].BiasTee = true
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "read-back on", func() bool {
		c := devMetrics(e, "d0").Caps
		return c != nil && c.BiasTeeOn != nil && *c.BiasTeeOn
	})
	c := devMetrics(e, "d0").Caps
	if c == nil || !c.BiasTee || c.BiasTeeLocked || !c.BiasTeeRead || !c.PPM || !c.AutoGain || len(c.GainsDB) != 3 {
		t.Fatalf("caps %+v", c)
	}
	// the operator switches it off: the next assignment writes it and the read-back follows
	cfg2 := baseConfig(testRate, "d0")
	cfg2.Channels = cfg.Channels
	if err := e.Apply(cfg2); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "read-back off", func() bool {
		c := devMetrics(e, "d0").Caps
		return c != nil && c.BiasTeeOn != nil && !*c.BiasTeeOn
	})
}

// A device that cannot read the feed back reports BiasTeeRead=false and no state; a device without a bias-tee
// reports none at all.
func TestMetrics_DeviceCapsWithoutReadBack(t *testing.T) {
	checkGoroutines(t)
	dev := newSynth("d0", testRate, 2048)
	e, _ := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 4})
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("twr", 118_050_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	c := devMetrics(e, "d0").Caps
	if c == nil || c.BiasTee || c.BiasTeeLocked || c.BiasTeeRead || c.BiasTeeOn != nil {
		t.Fatalf("caps %+v", c)
	}
}

// The feed is read from the hardware when the dongle opens, not only after a
// write: a feed left on by another program (or locked on) shows as on while the
// configuration asks for nothing, and opening writes nothing.
func TestMetrics_BiasTeeReadOnOpenWithoutAWrite(t *testing.T) {
	checkGoroutines(t)
	dev := &feedDev{synthDev: newSynth("d0", testRate, 2048)}
	dev.on.Store(true)
	e, k := newEngine(t, Options{Opener: feedOpener(dev, "d0"), Lossless: true, QueueBlocks: 4})
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("twr", 118_050_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "read-back on at open", func() bool {
		c := devMetrics(e, "d0").Caps
		return c != nil && c.BiasTeeOn != nil && *c.BiasTeeOn
	})
	if n := dev.sets.Load(); n != 0 {
		t.Fatalf("opening wrote the feed %d times with bias_tee false", n)
	}
}
