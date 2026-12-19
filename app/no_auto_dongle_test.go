package app

import (
	"context"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/driver"
)

// A dongle that is only detected, or configured and switched off, is never opened: another program may be using it.
func TestReceiver_NeverTakesADongleByItself(t *testing.T) {
	path := filepath.Join(testtmp.Dir(t), "airband.json")
	c := config.Default()
	c.Devices = []config.Device{{ID: "off", Driver: "rtlsdr", Serial: "00000002", Gain: "auto"}}
	c.Channels = []config.Channel{{ID: "twr", FreqHz: 118_100_000, Spacing: "25k", Mode: "am", Enabled: true}}
	c.ApplyDefaults()
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	found := device.SourceFuncs{
		Name: "rtlsdr",
		ListFn: func(context.Context) ([]driver.Info, error) {
			return []driver.Info{{Driver: "rtlsdr", Serial: "00000001"}, {Driver: "rtlsdr", Serial: "00000002"}}, nil
		},
		OpenFn: func(_ context.Context, tg device.Target) (driver.Device, error) {
			t.Errorf("opened the detected dongle %q", tg.Info.Serial)
			return nil, driver.ErrBusy
		},
	}
	r, err := New(Options{ConfigPath: path, Sources: []device.Source{found}, Opener: engine.OpenerFunc(
		func(_ context.Context, d config.Device) (driver.Device, error) {
			t.Errorf("asked to open %q", d.ID)
			return nil, driver.ErrNotFound
		})})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // nothing is expected to happen: there is no event to wait for
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}
