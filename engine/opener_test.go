package engine

import (
	"context"
	"errors"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-sdr/device"
	"git.jonis.com.br/jmaurin/fd-sdr/driver"
	"git.jonis.com.br/jmaurin/fd-sdr/driver/fake"
)

func TestManagerOpener_ClaimsThroughTheManager(t *testing.T) {
	info := fake.New(fake.Config{ID: "fake-7"}).Info()
	m := device.New(device.Options{Sources: []device.Source{device.SourceFuncs{
		Name:   "fake",
		ListFn: func(context.Context) ([]driver.Info, error) { return []driver.Info{info}, nil },
		OpenFn: func(context.Context, device.Target) (driver.Device, error) {
			return fake.New(fake.Config{ID: "fake-7"}), nil
		},
	}}})
	ctx := context.Background()
	m.Discover(ctx)
	d := config.Device{ID: "fake-7", Driver: "fake", Serial: "fake-7"}
	dev, err := ManagerOpener{Manager: m}.Open(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	if en := m.Snapshot()[0]; en.Owner != device.OwnerAirband || en.State != device.Running {
		t.Errorf("entry %+v", en)
	}
	if _, err := (ManagerOpener{Manager: m, Owner: "other"}).Open(ctx, d); !errors.Is(err, driver.ErrBusy) {
		t.Errorf("second owner: %v", err)
	}
	if _, err := (ManagerOpener{Manager: m}).Open(ctx, config.Device{ID: "nope"}); !errors.Is(err, driver.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

// Two units with one serial: the configured device is never opened, because
// USB order (and so which dongle gets the bias-tee) changes when cables move.
func TestManagerOpener_RegressionDuplicateSerialNotOpened(t *testing.T) {
	a := driver.Info{Driver: "fake", ID: "rtl-00000001", Serial: "00000001"}
	opened := 0
	m := device.New(device.Options{Sources: []device.Source{device.SourceFuncs{
		Name:   "fake",
		ListFn: func(context.Context) ([]driver.Info, error) { return []driver.Info{a, a}, nil },
		OpenFn: func(context.Context, device.Target) (driver.Device, error) {
			opened++
			return fake.New(fake.Config{ID: "x"}), nil
		},
	}}})
	ctx := context.Background()
	m.Discover(ctx)
	d := config.Device{ID: "rtl-00000001", Driver: "fake", Serial: "00000001", BiasTee: true}
	if _, err := (ManagerOpener{Manager: m}).Open(ctx, d); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("err = %v, want ErrAmbiguous", err)
	}
	if opened != 0 {
		t.Errorf("opened %d units", opened)
	}
}

// A unit without a serial is found only by its place in the USB list, which
// changes when cables move: a configured device that powers its antenna is
// never opened there, while the same device without bias-tee still opens.
func TestManagerOpener_RegressionBiasTeeNeedsASerial(t *testing.T) {
	a := driver.Info{Driver: "fake", ID: "rtl-idx0"}
	opened := 0
	m := device.New(device.Options{Sources: []device.Source{device.SourceFuncs{
		Name:   "fake",
		ListFn: func(context.Context) ([]driver.Info, error) { return []driver.Info{a}, nil },
		OpenFn: func(context.Context, device.Target) (driver.Device, error) {
			opened++
			return fake.New(fake.Config{ID: "x"}), nil
		},
	}}})
	ctx := context.Background()
	m.Discover(ctx)
	d := config.Device{ID: "rtl-idx0", Driver: "fake", BiasTee: true}
	if _, err := (ManagerOpener{Manager: m}).Open(ctx, d); !errors.Is(err, ErrBiasTeeNoSerial) {
		t.Fatalf("err = %v, want ErrBiasTeeNoSerial", err)
	}
	if opened != 0 {
		t.Fatalf("opened %d units with bias-tee and no serial", opened)
	}
	d.BiasTee = false
	dev, err := (ManagerOpener{Manager: m}).Open(ctx, d)
	if err != nil {
		t.Fatalf("without bias-tee: %v", err)
	}
	dev.Close()
}

// A SoapySDR unit is found by the driver id the UI keeps in url (its id has
// ':' '=' ',' and cannot be a config id).
func TestManagerOpener_SoapyMatchedByURL(t *testing.T) {
	info := driver.Info{Driver: "soapy", ID: "soapy:driver=hackrf,serial=ab12"}
	m := device.New(device.Options{Sources: []device.Source{device.SourceFuncs{
		Name:   "soapy",
		ListFn: func(context.Context) ([]driver.Info, error) { return []driver.Info{info}, nil },
		OpenFn: func(context.Context, device.Target) (driver.Device, error) {
			return fake.New(fake.Config{ID: "h"}), nil
		},
	}}})
	ctx := context.Background()
	m.Discover(ctx)
	dev, err := (ManagerOpener{Manager: m}).Open(ctx, config.Device{ID: "soapy-hackrf", Driver: "soapy", URL: info.ID})
	if err != nil {
		t.Fatal(err)
	}
	dev.Close()
}
