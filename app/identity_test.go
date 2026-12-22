package app

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/eeprom"
)

// receiverWith starts a receiver whose configuration already has one RTL-SDR device (written before the start, so the
// file watcher has nothing to race with).
func receiverWith(t *testing.T, serial string, enabled bool) *Receiver {
	t.Helper()
	path := filepath.Join(testtmp.Dir(t), "airband.json")
	c := config.Default()
	c.Devices = []config.Device{{ID: "d1", Driver: "rtlsdr", Serial: serial, Enabled: enabled, Gain: "auto"}}
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	r, err := New(Options{ConfigPath: path, Opener: noDevice, Sources: []device.Source{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestIdentity_ReleaseSwitchesTheConfiguredDeviceOff(t *testing.T) {
	r := receiverWith(t, "00000001", true)
	if err := r.releaseUnit(context.Background(), eeprom.Unit{Serial: "00000001"}); err != nil {
		t.Fatal(err)
	}
	if r.cfg.Current().Devices[0].Enabled {
		t.Error("the device must be switched off")
	}
	if err := r.releaseUnit(context.Background(), eeprom.Unit{Serial: "99999999"}); err == nil {
		t.Error("a dongle no device names cannot be released")
	}
}

func TestIdentity_RenameIsFollowedByTheConfiguration(t *testing.T) {
	r := receiverWith(t, "00000001", false)
	got := r.followRename("00000001", "ADSB0001")
	if len(got) != 1 || r.cfg.Current().Devices[0].Serial != "ADSB0001" {
		t.Fatalf("%v %+v", got, r.cfg.Current().Devices)
	}
	if r.cfg.Current().Devices[0].Enabled {
		t.Error("following a rename must not switch a device on")
	}
	if got := r.followRename("00000001", "X"); got != nil {
		t.Errorf("nothing named the old serial any more: %v", got)
	}
}
