package engine

import (
	"context"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/internal/siggen"
	"github.com/jmceara/fd-airband/planner"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/iqfile"
)

const (
	soakRate   = 256_000
	soakCentre = 118_100_000
	soakLoopS  = 6 // one transmission per loop, 1 s → 3 s
)

// writeSoakFile writes a looping cu8 recording: noise everywhere, an AM
// transmission on centre+25 kHz from 1 s to 3 s of every 6 s.
func writeSoakFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(testtmp.Dir(t), "soak.cu8")
	n := soakRate * soakLoopS
	x := make([]complex64, n)
	g := siggen.New(soakRate, 7)
	g.Noise(x, -30)
	tx := x[soakRate*1 : soakRate*3]
	g.AM(tx, 25_000, 1000, 0.6, 0.05, 0, 0)
	buf := make([]byte, 2*n)
	q := func(v float32) byte { return byte(min(max(math.Round(float64(v)*127.5+127.5), 0), 255)) }
	for i, v := range x {
		buf[2*i], buf[2*i+1] = q(real(v)), q(imag(v))
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := iqfile.WriteSidecar(iqfile.SidecarPath(path), iqfile.Sidecar{CenterHz: soakCentre, Rate: soakRate, Format: "cu8"}); err != nil {
		t.Fatal(err)
	}
	return path
}

// soakDuration is the simulated time: AIRBAND_SOAK_MINUTES, else 60 min
// (3 min under -race, 1 min with -short).
func soakDuration(t *testing.T) time.Duration {
	if v := os.Getenv("AIRBAND_SOAK_MINUTES"); v != "" {
		m, err := strconv.ParseFloat(v, 64)
		if err != nil {
			t.Fatal(err)
		}
		return time.Duration(m * float64(time.Minute))
	}
	switch {
	case testing.Short():
		return time.Minute
	case raceOn:
		return 3 * time.Minute
	}
	return 60 * time.Minute
}

// The receiver runs a looping IQ file for an accelerated hour: every
// transmission is logged once, nothing is dropped, and every goroutine ends.
func TestSoak_IQFileAcceleratedHour(t *testing.T) {
	checkGoroutines(t)
	path := writeSoakFile(t)
	dur := soakDuration(t)
	opener := OpenerFunc(func(context.Context, config.Device) (driver.Device, error) {
		return iqfile.Open(iqfile.Options{Path: path, Loop: true})
	})
	e, k := newEngine(t, Options{Opener: opener, Lossless: true})
	ev, cancel := e.Subscribe(8192)
	defer cancel()
	cfg := config.Default()
	cfg.Devices = []config.Device{{ID: "file", Driver: "iqfile", URL: path, Enabled: true, SampleRate: soakRate}}
	cfg.Channels = []config.Channel{channel("twr", soakCentre+25_000), channel("gnd", soakCentre-40_000)}
	start := time.Now()
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	if p := e.Plan(); p.Mode != planner.ModeFixed {
		t.Fatalf("plan: %s", p.Summary)
	}
	goroutines := 0
	k.waitFor(t, "the simulated duration", func() bool {
		at := k.at("file")
		if goroutines == 0 && at > dur/2 {
			goroutines = numGoroutines()
		}
		return at >= dur
	})
	wall := time.Since(start)
	m := e.Metrics()
	d := m.Devices[0]
	twr, gnd := chanMetrics(e, "twr"), chanMetrics(e, "gnd")
	want := uint64(d.StreamS / soakLoopS)
	t.Logf("simulated %.0f s in %v (%.0f× real time); load %.4f (convert %.4f channelize %.4f chains %.4f); twr %d tx, gnd %d tx; goroutines mid-run %d",
		d.StreamS, wall.Round(time.Millisecond), d.StreamS/wall.Seconds(), d.Load.Total, d.Load.Convert, d.Load.Channelize, d.Load.Chains,
		twr.Transmissions, gnd.Transmissions, goroutines)
	if d.Dropped != 0 || d.Gaps != 0 || d.State != StateRunning {
		t.Errorf("device %+v", d)
	}
	if twr.Transmissions+1 < want || twr.Transmissions > want+1 {
		t.Errorf("twr logged %d transmissions, want ≈ %d", twr.Transmissions, want)
	}
	if gnd.Transmissions != 0 {
		t.Errorf("gnd (noise only) logged %d transmissions", gnd.Transmissions)
	}
	if exp := d.StreamS * 8000; math.Abs(float64(twr.AudioSamples)-exp) > exp*0.01 {
		t.Errorf("twr audio %d samples for %.0f s", twr.AudioSamples, d.StreamS)
	}
	e.Close()
	close(stopDrain(ev, t))
	if m.EventsDropped != 0 {
		t.Errorf("%d events dropped", m.EventsDropped)
	}
}

// stopDrain checks every close event of the run: about 2 s long.
func stopDrain(ev <-chan Event, t *testing.T) chan struct{} {
	done := make(chan struct{})
	for {
		select {
		case x := <-ev:
			if x.Kind == EventSquelch && !x.Open && !x.Cut && (x.Duration < 1800*time.Millisecond || x.Duration > 2300*time.Millisecond) {
				t.Errorf("transmission of %v at %v", x.Duration, x.StreamAt)
			}
			continue
		default:
		}
		return done
	}
}
