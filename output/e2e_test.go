package output

import (
	"context"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/activity"
	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-airband/internal/siggen"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/iqfile"
)

const (
	e2eRate   = 256_000
	e2eCentre = 118_100_000
	e2eLoopS  = 6 // one 2 s transmission (1 s → 3 s) per loop
)

func writeIQ(t *testing.T) string {
	t.Helper()
	path := filepath.Join(testtmp.Dir(t), "e2e.cu8")
	n := e2eRate * e2eLoopS
	x := make([]complex64, n)
	g := siggen.New(e2eRate, 11)
	g.Noise(x, -30)
	g.AM(x[e2eRate*1:e2eRate*3], 25_000, 1000, 0.6, 0.05, 0, 0)
	buf := make([]byte, 2*n)
	q := func(v float32) byte { return byte(min(max(math.Round(float64(v)*127.5+127.5), 0), 255)) }
	for i, v := range x {
		buf[2*i], buf[2*i+1] = q(real(v)), q(imag(v))
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := iqfile.WriteSidecar(iqfile.SidecarPath(path), iqfile.Sidecar{CenterHz: e2eCentre, Rate: e2eRate, Format: "cu8"}); err != nil {
		t.Fatal(err)
	}
	return path
}

// The whole B2 path on a replayed IQ file: engine → router → file output
// (WAV per transmission) and engine events → activity log, each row linked
// to its recording — while a hung and a failing output sit on the same
// channel and the receiver never notices.
func TestEndToEnd_IQFileToRecordingsAndActivity(t *testing.T) {
	iq := writeIQ(t)
	store, err := activity.Open(filepath.Join(testtmp.Dir(t), "activity.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	lg := activity.NewLogger(store, activity.LoggerOptions{MaxAge: -1})

	fs := newFakes(map[string]string{"hang": "hang", "fail": "fail-write"})
	defer close(fs.release)
	recDir := testtmp.Dir(t)
	var recMu sync.Mutex
	var recs []Recording
	router := NewRouter(RouterOptions{QueueFrames: 4096, RetryMin: 5 * time.Millisecond, RetryMax: 20 * time.Millisecond,
		StopTimeout: 300 * time.Millisecond, Factories: map[string]Factory{
			"fake": fs.factory,
			"file": FileFactory(RecorderOptions{BaseDir: recDir, OnRemove: lg.FileRemoved, OnFile: func(r Recording) {
				recMu.Lock()
				recs = append(recs, r)
				recMu.Unlock()
				lg.FileWritten(r.Source, r.Start, r.Path)
			}}),
		}})
	defer router.Close()
	router.Apply([]config.Output{
		{ID: "rec", Type: "file", Enabled: true, Sources: []string{"twr", "gnd"},
			File: &config.FileOut{Dir: "recordings", PerTransmission: true, Format: "wav"}},
		out("hang", "fake", true, "twr"),
		out("fail", "fake", true, "twr"),
	})

	e, err := engine.New(engine.Options{Audio: router, Lossless: true,
		Opener: engine.OpenerFunc(func(context.Context, config.Device) (driver.Device, error) {
			return iqfile.Open(iqfile.Options{Path: iq, Loop: true})
		})})
	if err != nil {
		t.Fatal(err)
	}
	events, unsub := e.Subscribe(4096)
	ctx, cancel := context.WithCancel(context.Background())
	var lgDone sync.WaitGroup
	lgDone.Add(1)
	go func() { defer lgDone.Done(); lg.Run(ctx, events) }()

	cfg := config.Default()
	cfg.Devices = []config.Device{{ID: "file", Driver: "iqfile", URL: iq, Enabled: true, SampleRate: e2eRate}}
	ch := func(id string, hz int64) config.Channel {
		return config.Channel{ID: id, Label: id, FreqHz: hz, Mode: "am", Enabled: true, Squelch: config.Squelch{Mode: "auto"}}
	}
	cfg.Channels = []config.Channel{ch("twr", e2eCentre+25_000), ch("gnd", e2eCentre-40_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	const want = 3
	deadline := time.Now().Add(30 * time.Second)
	for statusOf(router, "rec").Detail.Files < want {
		if time.Now().After(deadline) {
			t.Fatalf("recordings: %+v; engine %+v", statusOf(router, "rec"), e.Metrics().Devices)
		}
		time.Sleep(5 * time.Millisecond)
	}
	m := e.Metrics()
	hang, fail := statusOf(router, "hang"), statusOf(router, "fail")
	e.Close()
	unsub()
	router.Close()
	cancel()
	lgDone.Wait()

	if d := m.Devices[0]; d.State != engine.StateRunning || d.Dropped != 0 {
		t.Errorf("device %+v", d)
	}
	recMu.Lock()
	defer recMu.Unlock()
	for _, r := range recs {
		if r.Source != "twr" || r.Duration < 1800*time.Millisecond || r.Duration > 3500*time.Millisecond {
			t.Errorf("recording %+v: want twr, about 2 s plus hang", r)
		}
		if rel, _ := filepath.Rel(recDir, r.Path); filepath.Dir(filepath.Dir(rel)) != "recordings" {
			t.Errorf("recording outside <base>/recordings/<day>: %s", r.Path)
		}
	}
	page, err := store.List(context.Background(), activity.Query{Channels: []string{"twr"}, Asc: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	linked := map[string]bool{}
	for _, row := range page.Items {
		if row.File != "" {
			linked[row.File] = true
		}
		if !row.Cut && (row.DurationMs < 1800 || row.DurationMs > 2300) {
			t.Errorf("activity row %+v: want ≈ 2 s", row)
		}
	}
	for _, r := range recs {
		if !linked[r.Path] {
			t.Errorf("recording %s not linked to an activity row (rows %+v)", r.Path, page.Items)
		}
	}
	if gnd, _ := store.List(context.Background(), activity.Query{Channels: []string{"gnd"}}); gnd.Total != 0 {
		t.Errorf("noise-only channel logged %d rows", gnd.Total)
	}
	if hang.Frames != 0 || hang.State != StateRunning || fail.Errors == 0 {
		t.Errorf("hang %+v / fail %+v: want hang stuck in its first Write and fail erroring", hang, fail)
	}
	t.Logf("%d recordings, %d activity rows, %.0f s of stream", len(recs), page.Total, m.Devices[0].StreamS)
}
