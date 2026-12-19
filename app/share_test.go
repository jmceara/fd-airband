package app

import (
	"context"
	"errors"
	"github.com/jmceara/fd-airband/internal/testtmp"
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
	path := filepath.Join(testtmp.Dir(t), "airband.json")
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

// Time-sharing: channels that do not fit in the voice window are served only in slices, never while a squelch is
// open, and the dongle returns to the voice window; the share of time is measured.
func TestProvider_TimeSharesWhenTheChannelsDoNotFit(t *testing.T) {
	oldP, oldS := GuestPeriod, GuestSlice
	GuestPeriod, GuestSlice = 600*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { GuestPeriod, GuestSlice = oldP, oldS })
	r := sharedReceiver(t)
	w := waitWindow(t, r)
	far := []int64{w.CentreHz + 3_000_000, w.CentreHz + 3_400_000}

	if _, err := r.Provider().Attach(share.Request{Name: "datalink", FreqsHz: far}); !errors.Is(err, share.ErrRefused) {
		t.Fatalf("without AllowTimeShare the request must be refused, got %v", err)
	}
	l, err := r.Provider().Attach(share.Request{Name: "datalink", FreqsHz: far, AllowTimeShare: true})
	if err != nil {
		t.Fatal(err)
	}
	if o := l.Offer(); o.Mode != share.TimeShared || o.Center != w.CentreHz+3_200_000 || o.Reason == "" {
		t.Fatalf("offer %+v", o)
	}
	if _, err := r.Provider().Attach(share.Request{Name: "second", FreqsHz: far, AllowTimeShare: true}); !errors.Is(err, share.ErrRefused) {
		t.Fatalf("a second guest on the same dongle must be refused, got %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	got := 0
	for got < 5 && time.Now().Before(deadline) {
		select {
		case b := <-l.Blocks():
			if b.Center != 0 && b.Center != w.CentreHz+3_200_000 {
				t.Fatalf("a guest block at %d Hz", b.Center)
			}
			got++
			b.Release()
		case <-time.After(time.Second):
		}
	}
	if got < 5 {
		t.Fatalf("only %d guest blocks arrived", got)
	}
	time.Sleep(1500 * time.Millisecond)
	if f := l.Fraction(); f <= 0 || f >= 0.9 {
		t.Fatalf("the measured fraction %.2f should be a part of the time", f)
	}
	if u := r.Shared(); len(u) != 1 || u[0].Mode != "time-shared" || u[0].Fraction <= 0 {
		t.Fatalf("shared %+v", u)
	}
	l.Close()
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ws := r.Engine().Windows(); len(ws) == 1 && ws[0].CentreHz == w.CentreHz {
			if _, err := r.Provider().Attach(share.Request{FreqsHz: far, AllowTimeShare: true}); err != nil {
				t.Fatalf("after Close the dongle must be free for a new guest: %v", err)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the dongle did not return to the voice window")
}

// Channels too far apart for one window are visited one window per slice, and the offer says how many there are.
func TestProvider_TimeSharesSeveralWindows(t *testing.T) {
	oldP, oldS := GuestPeriod, GuestSlice
	GuestPeriod, GuestSlice = 400*time.Millisecond, 150*time.Millisecond
	t.Cleanup(func() { GuestPeriod, GuestSlice = oldP, oldS })
	r := sharedReceiver(t)
	w := waitWindow(t, r)
	l, err := r.Provider().Attach(share.Request{Name: "datalink", AllowTimeShare: true,
		FreqsHz: []int64{w.CentreHz + 3_000_000, w.CentreHz + 9_000_000}})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	o := l.Offer()
	if len(o.Centres) != 2 || o.Center != o.Centres[0] {
		t.Fatalf("offer %+v", o)
	}
	seen := map[int64]bool{}
	deadline := time.After(15 * time.Second)
	for len(seen) < 2 {
		select {
		case b := <-l.Blocks():
			if b.Center != 0 {
				if b.Center != o.Centres[0] && b.Center != o.Centres[1] {
					t.Fatalf("a guest block at %d Hz", b.Center)
				}
				seen[b.Center] = true
			}
			b.Release()
		case <-deadline:
			t.Fatalf("windows heard: %v of %v", seen, o.Centres)
		}
	}
	if u := r.Shared(); len(u) != 1 || u[0].Windows != 2 {
		t.Fatalf("shared %+v", u)
	}
}
