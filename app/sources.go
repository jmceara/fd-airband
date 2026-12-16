package app

import (
	"cmp"
	"context"
	"strings"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/airspy"
	"github.com/jmceara/fd-sdr/driver/iqfile"
	"github.com/jmceara/fd-sdr/driver/remote"
	"github.com/jmceara/fd-sdr/driver/remote/registry"
	"github.com/jmceara/fd-sdr/driver/rtlsdr"
	"github.com/jmceara/fd-sdr/driver/soapy"
)

// nativeSources are the dongle drivers the device manager discovers: RTL-SDR,
// Airspy and SoapySDR, each loaded on first use through purego (a missing
// library only makes that driver unavailable, never the receiver).
func nativeSources() []device.Source {
	return []device.Source{
		device.SourceFuncs{
			Name:   "rtlsdr",
			ListFn: func(context.Context) ([]driver.Info, error) { return rtlsdr.List("") },
			OpenFn: func(_ context.Context, t device.Target) (driver.Device, error) {
				o := rtlsdr.Options{Index: t.Index}
				if t.Info.Serial != "" && !t.Duplicate {
					o.Serial = t.Info.Serial
				}
				return rtlsdr.Open(o)
			},
		},
		device.SourceFuncs{
			Name:   "airspy",
			ListFn: func(context.Context) ([]driver.Info, error) { return airspy.List("") },
			OpenFn: func(_ context.Context, t device.Target) (driver.Device, error) {
				o := airspy.Options{Index: t.Index}
				if t.Info.Serial != "" && !t.Duplicate {
					o.Serial = t.Info.Serial
				}
				return airspy.Open(o)
			},
		},
		device.SourceFuncs{
			Name: "soapy",
			ListFn: func(context.Context) ([]driver.Info, error) {
				infos, err := soapy.List("")
				if err != nil {
					return nil, err
				}
				return withoutNativeUnits(infos, map[string]bool{"rtlsdr": rtlsdr.Available(), "airspy": airspy.Available()}), nil
			},
			OpenFn: func(_ context.Context, t device.Target) (driver.Device, error) {
				return soapy.Open(soapy.Options{Args: strings.TrimPrefix(t.Info.ID, "soapy:")})
			},
		},
	}
}

// newOpener opens what a configured device names: a dongle through the device
// manager (one owner, never a unit an external program holds), a remote
// receiver by its address (rtl_tcp, SpyServer, SoapyRemote; reg) or an IQ
// recording by its path. A remote receiver reconnects by itself, so it is not
// leased from the manager: it has no USB identity and no other local owner.
func newOpener(m *device.Manager, reg *registry.Registry) engine.Opener {
	managed := engine.ManagerOpener{Manager: m}
	return engine.OpenerFunc(func(ctx context.Context, d config.Device) (driver.Device, error) {
		if engine.IsRemote(d) {
			u, err := remote.ParseFor(d.Driver, d.URL)
			if err != nil {
				return nil, err
			}
			return reg.OpenURL(ctx, u, registry.OpenOptions{Rate: cmp.Or(d.SampleRate, remote.DefaultRate)})
		}
		if d.Driver == "iqfile" {
			return iqfile.Open(iqfile.Options{Path: d.URL, Realtime: true, Loop: true})
		}
		return managed.Open(ctx, d)
	})
}

// withoutNativeUnits drops the SoapySDR entries of a hardware family whose
// native driver is loaded: SoapyRTLSDR/SoapyAirspy enumerate the same dongle
// the native driver already lists, which showed one RTL-SDR as two units.
// Without the native library Soapy keeps listing them.
func withoutNativeUnits(infos []driver.Info, native map[string]bool) []driver.Info {
	out := infos[:0:0]
	for _, inf := range infos {
		if native[soapyDriver(inf.ID)] {
			continue
		}
		out = append(out, inf)
	}
	return out
}

// soapyDriver is the "driver=" key of a Soapy ID ("soapy:driver=rtlsdr,serial=…").
func soapyDriver(id string) string {
	for _, kv := range strings.Split(strings.TrimPrefix(id, "soapy:"), ",") {
		if v, ok := strings.CutPrefix(kv, "driver="); ok {
			return v
		}
	}
	return ""
}
