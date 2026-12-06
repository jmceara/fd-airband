package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/fake"
	"github.com/jmceara/fd-sdr/share"
)

func sharedReceiver(t *testing.T) *Receiver {
	t.Helper()
	opener := engine.OpenerFunc(func(context.Context, config.Device) (driver.Device, error) {
		return fake.New(fake.Config{Rate: 2_400_000, BlockSamples: 24_000, Realtime: true}), nil
	})
	path := filepath.Join(t.TempDir(), "airband.json")
	c := config.Default()
	c.Devices = []config.Device{{ID: "d0", Driver: "rtlsdr", Enabled: true}}
	c.Channels = []config.Channel{{ID: "twr", Label: "Tower", FreqHz: 118_050_000, Mode: "am", Enabled: true, Squelch: config.Squelch{Mode: "auto"}}}
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	r, err := New(Options{ConfigPath: path, Opener: opener, Sources: []device.Source{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func waitWindow(t *testing.T, r *Receiver) engine.Window {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if w := r.Engine().Windows(); len(w) > 0 {
			return w[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the device never tuned")
	return engine.Window{}
}

func TestProvider_ServesChannelsInsideTheWindowAndRefusesTheRest(t *testing.T) {
	r := sharedReceiver(t)
	w := waitWindow(t, r)

	if _, err := r.Provider().Attach(share.Request{Name: "far", FreqsHz: []int64{w.CentreHz + 5_000_000}}); !errors.Is(err, share.ErrRefused) {
		t.Fatalf("a channel 5 MHz away must be refused, got %v", err)
	}
	l, err := r.Provider().Attach(share.Request{Name: "datalink", FreqsHz: []int64{w.CentreHz + 100_000}})
	if err != nil {
		t.Fatal(err)
	}
	if o := l.Offer(); o.Mode != share.Simultaneous || o.Center != w.CentreHz || o.Rate != 2_400_000 || l.Fraction() != 1 {
		t.Fatalf("offer %+v", o)
	}
	if u := r.Shared(); len(u) != 1 || u[0].Name != "datalink" || u[0].Mode != "simultaneous" {
		t.Fatalf("shared %+v", u)
	}
	select {
	case b := <-l.Blocks():
		if b.Rate != 2_400_000 || b.Len() == 0 {
			t.Fatalf("block %+v", b)
		}
		b.Release()
	case <-time.After(5 * time.Second):
		t.Fatal("no block reached the lease")
	}
	l.Close()
	l.Close()
	if len(r.Shared()) != 0 {
		t.Fatal("a closed lease must leave the list")
	}
}

func TestProvider_RefusesWithoutADongle(t *testing.T) {
	r, _ := newTestReceiver(t)
	if _, err := r.Provider().Attach(share.Request{FreqsHz: []int64{131_550_000}}); !errors.Is(err, share.ErrRefused) {
		t.Fatalf("got %v", err)
	}
}
