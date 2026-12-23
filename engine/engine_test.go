package engine

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/planner"
	"github.com/jmceara/fd-sdr/driver"
)

const testRate = 256_000

func newEngine(t *testing.T, o Options) (*Engine, *ticker) {
	t.Helper()
	k := newTicker()
	o.onBlock = k.hook
	e, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e, k
}

func devMetrics(e *Engine, id string) DeviceMetrics {
	for _, d := range e.Metrics().Devices {
		if d.ID == id {
			return d
		}
	}
	return DeviceMetrics{}
}

func chanMetrics(e *Engine, id string) ChannelMetrics {
	for _, c := range e.Metrics().Channels {
		if c.ID == id {
			return c
		}
	}
	return ChannelMetrics{}
}

func TestEngine_FixedPlanDemodulatesAndLogsTransmissions(t *testing.T) {
	checkGoroutines(t)
	// One window: a transmission every 3 s (1 s on) on "twr", nothing on "gnd".
	dev := newSynth("d0", testRate, 2048,
		carrier{freqHz: 118_050_000, amp: 0.1, toneHz: 1000, from: 1, to: 2, periodS: 3})
	var audio atomic.Uint64
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 4,
		Audio: sinkFunc(func(a AudioBlock) { audio.Add(uint64(len(a.Samples))) })})
	ev, cancel := e.Subscribe(256)
	defer cancel()
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("twr", 118_050_000), channel("gnd", 118_100_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	if p := e.Plan(); p.Mode != planner.ModeFixed {
		t.Fatalf("plan %s: %s", p.Mode, p.Summary)
	}
	var closes []Event
	k.waitFor(t, "3 transmissions", func() bool {
		for {
			select {
			case x := <-ev:
				if x.Kind == EventSquelch && !x.Open {
					closes = append(closes, x)
				}
				continue
			default:
			}
			break
		}
		return len(closes) >= 3
	})
	for _, c := range closes {
		if c.Channel != "twr" || c.Short || c.Duration < 800*time.Millisecond || c.Duration > 1300*time.Millisecond {
			t.Errorf("close event %+v", c)
		}
	}
	d := devMetrics(e, "d0")
	if d.State != StateRunning || d.Mode != planner.ModeFixed || d.Dropped != 0 || d.Gaps != 0 || d.Retunes != 0 {
		t.Errorf("device metrics %+v", d)
	}
	if d.Load.Total <= 0 || d.LatencyMax <= 0 {
		t.Errorf("no stage timing: %+v", d.Load)
	}
	if c := chanMetrics(e, "gnd"); c.Transmissions != 0 || !c.Live || c.State != planner.StateLive {
		t.Errorf("gnd %+v", c)
	}
	if a := audio.Load(); a == 0 {
		t.Error("no audio delivered")
	}
}

type sinkFunc func(AudioBlock)

func (f sinkFunc) Audio(a AudioBlock) { f(a) }

// Three windows on one dongle: the scan visits all of them, holds on the one
// with a transmission until its squelch closes, then resumes.
func TestEngine_ScanVisitsWindowsAndHoldsOnActivity(t *testing.T) {
	checkGoroutines(t)
	dev := newSynth("d0", testRate, 2048,
		carrier{freqHz: 121_500_000, amp: 0.1, toneHz: 800, from: 2, to: 4})
	var mu sync.Mutex
	type visit struct {
		w  int
		at time.Duration
	}
	var visits []visit
	o := Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 2}
	o.onRetune = func(_ string, w int, at time.Duration) {
		mu.Lock()
		visits = append(visits, visit{w, at})
		mu.Unlock()
	}
	e, k := newEngine(t, o)
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("a", 118_100_000), channel("b", 121_500_000), channel("c", 127_000_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	p := e.Plan()
	if p.Mode != planner.ModeScan || len(p.Windows) != 3 {
		t.Fatalf("plan %s: %s", p.Mode, p.Summary)
	}
	bWin := -1
	for i, w := range p.Windows {
		for _, id := range w.Channels {
			if id == "b" {
				bWin = i
			}
		}
	}
	k.waitFor(t, "7 s of stream", func() bool { return k.at("d0") >= 7*time.Second })
	mu.Lock()
	defer mu.Unlock()
	seen := map[int]bool{}
	for _, v := range visits {
		if v.at < time.Second {
			seen[v.w] = true
		}
	}
	if len(seen) != 3 {
		t.Errorf("windows visited in the first second: %v", seen)
	}
	// The visit of b's window that is current at 3 s (mid-transmission) lasts
	// until the transmission ends (4 s) plus the 1 s hang.
	var held bool
	for i, v := range visits {
		if v.w != bWin || v.at > 3*time.Second || i+1 >= len(visits) || visits[i+1].at < 3*time.Second {
			continue
		}
		end := visits[i+1].at
		if end < 4*time.Second || end > 5500*time.Millisecond {
			t.Errorf("hold on window %d from %v ended at %v, want 4–5.5 s", bWin, v.at, end)
		}
		held = true
		break
	}
	if !held {
		t.Errorf("no hold on window %d: visits %v", bWin, visits)
	}
	var after int
	for _, v := range visits {
		if v.at > 5500*time.Millisecond {
			after++
		}
	}
	if after < 5 {
		t.Errorf("scan did not resume after the hold: %d visits after 5.5 s", after)
	}
	d := devMetrics(e, "d0")
	if d.Retunes < 20 || d.Discarded < d.Retunes || d.Mode != planner.ModeScan {
		t.Errorf("device metrics %+v", d)
	}
	if c := chanMetrics(e, "b"); c.Transmissions != 1 {
		t.Errorf("channel b %+v", c)
	}
}

// A config change, a second dongle and a dongle lost re-plan live without
// stopping the stream of the remaining dongle.
func TestEngine_LiveReplan(t *testing.T) {
	checkGoroutines(t)
	d0 := newSynth("d0", testRate, 2048)
	d1 := newSynth("d1", testRate, 2048)
	e, k := newEngine(t, Options{Opener: synthOpener(d0, d1), Lossless: true, QueueBlocks: 2})
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("a", 118_100_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	if p := e.Plan(); p.Mode != planner.ModeFixed {
		t.Fatalf("plan 1: %s", p.Summary)
	}
	k.waitFor(t, "stream", func() bool { return k.at("d0") > 500*time.Millisecond })

	cfg.Channels = append(cfg.Channels, channel("b", 121_500_000), channel("c", 127_000_000))
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	if p := e.Plan(); p.Mode != planner.ModeScan {
		t.Fatalf("plan 2: %s", p.Summary)
	}
	k.waitFor(t, "retunes", func() bool { return devMetrics(e, "d0").Retunes >= 4 })

	cfg.Devices = append(cfg.Devices, config.Device{ID: "d1", Driver: "synth", Enabled: true, SampleRate: testRate})
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	if p := e.Plan(); p.Mode != planner.ModeMixed || len(p.Devices) != 2 {
		t.Fatalf("plan 3: %s", p.Summary)
	}
	k.waitFor(t, "d1 stream", func() bool { return k.at("d1") > 300*time.Millisecond })
	if d0.closed.Load() {
		t.Fatal("d0 was reopened by a re-plan")
	}

	e.SetPresent("d1", false)
	if p := e.Plan(); p.Mode != planner.ModeScan || len(p.Devices) != 1 {
		t.Fatalf("plan after loss: %s", p.Summary)
	}
	if d := devMetrics(e, "d1"); d.State != StateAbsent {
		t.Errorf("d1 %+v", d)
	}
	e.SetPresent("d1", true)
	if p := e.Plan(); len(p.Devices) != 2 {
		t.Fatalf("plan after return: %s", p.Summary)
	}

	cfg.Channels = cfg.Channels[:1]
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	r := devMetrics(e, "d0").Retunes
	before := k.at("d0")
	k.waitFor(t, "fixed again", func() bool { return k.at("d0") > before+time.Second })
	if got := devMetrics(e, "d0").Retunes; got > r+1 {
		t.Errorf("still retuning after going back to one channel: %d → %d", r, got)
	}
}

// A dongle that fails to open is retried with back-off; the plan uses it
// once it opens.
func TestEngine_OpenFailureIsRetried(t *testing.T) {
	checkGoroutines(t)
	d0 := newSynth("d0", testRate, 2048)
	d1 := newSynth("d1", testRate, 2048)
	var fails atomic.Int32
	open := synthOpener(d0, d1)
	opener := OpenerFunc(func(ctx context.Context, d config.Device) (driver.Device, error) {
		if d.ID == "d1" && fails.Add(1) <= 2 {
			return nil, errOpen
		}
		return open.Open(ctx, d)
	})
	e, _ := newEngine(t, Options{Opener: opener, Lossless: true, QueueBlocks: 2, RetryMin: time.Millisecond, RetryMax: 4 * time.Millisecond})
	ev, cancel := e.Subscribe(64)
	defer cancel()
	cfg := baseConfig(testRate, "d0", "d1")
	cfg.Channels = []config.Channel{channel("a", 118_100_000), channel("b", 127_000_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	if p := e.Plan(); len(p.Devices) != 1 {
		t.Fatalf("first plan should have one dongle: %s", p.Summary)
	}
	if d := devMetrics(e, "d1"); d.State != StateFailed || d.Err == "" {
		t.Errorf("d1 %+v", d)
	}
	deadline := time.After(30 * time.Second)
	for {
		select {
		case x := <-ev:
			if x.Kind == EventPlan && len(x.Plan.Devices) == 2 {
				if p := e.Plan(); p.Mode != planner.ModeFixed {
					t.Errorf("plan with both: %s", p.Summary)
				}
				if d := devMetrics(e, "d1"); d.Opens != 3 || d.State != StateRunning {
					t.Errorf("d1 %+v", d)
				}
				return
			}
		case <-deadline:
			t.Fatal("d1 never joined the plan")
		}
	}
}

// Spectrum and level frames are computed only while leased.
func TestEngine_LeasesComputeOnlyWhileWatched(t *testing.T) {
	checkGoroutines(t)
	dev := newSynth("d0", testRate, 2048, carrier{freqHz: 118_100_000, amp: 0.1, toneHz: 1000, alwaysOnline: true})
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 2})
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("a", 118_100_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "stream", func() bool { return k.at("d0") > time.Second })
	if n := devMetrics(e, "d0").Spectrum; n != 0 {
		t.Fatalf("%d spectrum frames with nobody watching", n)
	}
	if _, err := e.WatchSpectrum("nope", 10); err == nil {
		t.Error("unknown device accepted")
	}
	w, err := e.WatchSpectrum("d0", 30)
	if err != nil {
		t.Fatal(err)
	}
	f := <-w.C()
	centre := e.Metrics().Devices[0].CentreHz
	if len(f.Bins) != 2048 || f.CentreHz != float64(centre) || f.SpanHz != testRate {
		t.Fatalf("frame %d bins, centre %v span %v", len(f.Bins), f.CentreHz, f.SpanHz)
	}
	peak := 0
	for i, v := range f.Bins {
		if v > f.Bins[peak] {
			peak = i
		}
	}
	got := f.CentreHz + float64(peak-len(f.Bins)/2)*f.SpanHz/float64(len(f.Bins))
	if d := got - 118_100_000; d > 250 || d < -250 {
		t.Errorf("spectrum peak at %.0f Hz", got)
	}
	w.Close()
	n := devMetrics(e, "d0").Spectrum
	before := k.at("d0")
	k.waitFor(t, "more stream", func() bool { return k.at("d0") > before+time.Second })
	if m := devMetrics(e, "d0").Spectrum; m > n+1 {
		t.Errorf("spectrum still computed after Close: %d → %d", n, m)
	}

	lw := e.WatchLevels()
	lf := <-lw.C()
	if len(lf.Channels) != 1 || lf.Channels[0].ID != "a" || lf.Channels[0].LevelDB < -40 {
		t.Errorf("level frame %+v", lf)
	}
	lw.Close()
	if e.hub.levelN.Load() != 0 || e.hub.specN.Load() != 0 {
		t.Error("leases not released")
	}
}

// Reception first: a stalled consumer makes the ring drop blocks, never the
// driver wait.
func TestEngine_SlowConsumerDropsInsteadOfBlockingTheDriver(t *testing.T) {
	checkGoroutines(t)
	dev := newSynth("d0", testRate, 2048)
	dev.maxSamples = 200 * 2048
	release := make(chan struct{})
	var once sync.Once
	stalled := make(chan struct{})
	e, _ := newEngine(t, Options{Opener: synthOpener(dev), QueueBlocks: 4,
		Audio: sinkFunc(func(AudioBlock) {
			once.Do(func() { close(stalled) })
			<-release
		})})
	defer close(release)
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("a", 118_100_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	<-stalled
	deadline := time.After(30 * time.Second)
	for dev.pushed.Load() < 200 {
		select {
		case <-deadline:
			t.Fatalf("driver blocked: %d blocks pushed", dev.pushed.Load())
		default:
			runtime.Gosched() // the driver goroutine runs freely
		}
	}
	if d := devMetrics(e, "d0"); d.Dropped < 150 {
		t.Errorf("dropped %d of 200 with a stalled consumer", d.Dropped)
	}
}

func TestChainConfig_MapsChannelSettings(t *testing.T) {
	lvl := -55.0
	bw := 7000
	yes, no := true, false
	c := config.Channel{ID: "x", Mode: "am", Spacing: "8.33k", Squelch: config.Squelch{Mode: "level", LevelDB: &lvl},
		Advanced: &config.Advanced{SyncAM: &yes, Limiter: &no, EQ: &yes, NR: "strong", Notch: "off"}}
	got, err := chainConfig(c, 16000, 8000)
	if err != nil {
		t.Fatal(err)
	}
	if got.BandwidthHz != 6000 || got.Squelch.LevelDB != lvl || !got.Enhance.NoLimiter || !got.Enhance.EQ {
		t.Errorf("config %+v", got)
	}
	c.Advanced.BandwidthHz = &bw
	if got, _ = chainConfig(c, 16000, 8000); got.BandwidthHz != 7000 {
		t.Errorf("bandwidth %v", got.BandwidthHz)
	}
	for _, bad := range []config.Channel{{ID: "m", Mode: "usb"}, {ID: "s", Squelch: config.Squelch{Mode: "x"}}} {
		if _, err := chainConfig(bad, 16000, 8000); err == nil {
			t.Errorf("%s accepted", bad.ID)
		}
	}
}

func TestParseGain(t *testing.T) {
	if g, err := parseGain("auto"); err != nil || g.Mode != driver.GainAuto {
		t.Errorf("auto: %+v %v", g, err)
	}
	if g, err := parseGain("38.6"); err != nil || g.Mode != driver.GainDB || g.DB != 38.6 {
		t.Errorf("38.6: %+v %v", g, err)
	}
	if _, err := parseGain("loud"); err == nil {
		t.Error("loud accepted")
	}
}

// A scan that reports a failed dongle as present again must not skip the back-off.
func TestEngine_PresentKeepsBackoffOfAFailedDevice(t *testing.T) {
	var opens atomic.Int32
	e, _ := newEngine(t, Options{RetryMin: time.Hour, Opener: OpenerFunc(func(context.Context, config.Device) (driver.Device, error) {
		opens.Add(1)
		return nil, driver.ErrBusy
	})})
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("a", 118_100_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	e.SetPresent("d0", true)
	e.SetPresent("d0", true)
	if n := opens.Load(); n != 1 {
		t.Fatalf("opened %d times, want 1", n)
	}
}

// A dongle the host application gives to another use is let go and reported as busy.
func TestEngine_YieldReleasesTheDongle(t *testing.T) {
	checkGoroutines(t)
	d := newSynth("d0", testRate, 2048)
	e, _ := newEngine(t, Options{Opener: synthOpener(d), RetryMin: time.Hour})
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("a", 118_100_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	e.Yield("d0")
	if !d.closed.Load() {
		t.Fatal("the dongle is still open")
	}
	if m := devMetrics(e, "d0"); m.State != StateFailed {
		t.Errorf("device %+v", m)
	}
}
