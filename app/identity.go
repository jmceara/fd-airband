package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-sdr/eeprom"
)

// newIdentity builds the service behind devices/identity: renaming the identity a dongle announces (its serial in the
// EEPROM). It sees the dongles the device manager lists, with whoever holds each, and when a renamed dongle shows its new
// serial it points the configuration at it.
func (r *Receiver) newIdentity() *eeprom.Service {
	return &eeprom.Service{
		Dir:       filepath.Join(r.o.DataDir, "eeprom-backup"),
		Units:     func() []eeprom.Unit { return eeprom.UnitsOf(r.mgr.Snapshot(), engine.DefaultOwner) },
		Rescan:    r.mgr.Discover,
		Release:   r.releaseUnit,
		OnRenamed: r.followRename,
		Logf:      r.o.Logf,
	}
}

// releaseUnit stops this receiver's use of a dongle: the configured device that names it is switched off (the engine
// closes it) and stays off until the operator switches it on.
func (r *Receiver) releaseUnit(_ context.Context, u eeprom.Unit) error {
	found := false
	_, err := r.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			d := &c.Devices[i]
			if d.Driver == "rtlsdr" && d.Serial != "" && d.Serial == u.Serial {
				d.Enabled, found = false, true
			}
		}
		if !found {
			return errors.New("no configured device uses this dongle")
		}
		return nil
	})
	return err
}

// followRename points the configured devices at the dongle's new serial.
func (r *Receiver) followRename(oldSerial, newSerial string) []string {
	var ids []string
	_, err := r.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			d := &c.Devices[i]
			if d.Driver == "rtlsdr" && d.Serial == oldSerial {
				d.Serial = newSerial
				ids = append(ids, fmt.Sprintf("airband device %q now names serial %s", d.ID, newSerial))
			}
		}
		if len(ids) == 0 {
			return errors.New("nothing to change")
		}
		return nil
	})
	if err != nil {
		return nil
	}
	return ids
}
