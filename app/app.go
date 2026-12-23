// Package app assembles the airband receiver: configuration, the SDR device
// manager, the engine, the audio router, live listening, mixers, the activity
// log, the HTTP API and the embedded UI, wired exactly once so the standalone
// binary (cmd/airband) and the host host the same receiver.
//
// A Receiver owns every goroutine it starts; Close stops them all. It never
// opens a dongle on its own: the engine opens only the devices the
// configuration lists as enabled, and only through the device manager, which
// refuses a unit an external program holds (SetExternal).
package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/jmceara/fd-airband/atis"
	"github.com/jmceara/fd-airband/side"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jmceara/fd-airband/activity"
	"github.com/jmceara/fd-airband/api"
	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/counters"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-airband/output"
	"github.com/jmceara/fd-airband/transcribe"
	"github.com/jmceara/fd-airband/watch"
	"github.com/jmceara/fd-airband/web"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/driver/remote/registry"
	"github.com/jmceara/fd-sdr/share"
)

// Options configures New.
type Options struct {
	// ConfigPath is airband.json. A missing file is created with the defaults
	// so the directory watcher has something to watch and the first save is
	// not the first write. Required.
	ConfigPath string
	// DataDir holds activity.db and resolves a relative recording directory.
	// Default: the directory of ConfigPath.
	DataDir string
	// Standalone turns the built-in admin login on (when the configuration
	// asks for it). The host passes false: it authenticates first.
	Standalone bool
	// External lists the dongles other programs hold (dump1090, rtl_airband);
	// the receiver never opens them. Change later with SetExternal.
	External []device.ExternalClaim
	// Sources replaces the native driver sources (tests inject fakes).
	Sources []device.Source
	// Opener replaces the device-manager opener (tests, IQ-file mode).
	Opener engine.Opener
	// Remote opens and tests remote receivers by address (nil: registry.Default()).
	Remote *registry.Registry
	// Logf receives operational messages (nil = discarded).
	Logf func(format string, args ...any)
	// Profile tunes the receiver for the board (zero = desktop defaults; the
	// standalone binary passes engine.DetectProfile()).
	Profile engine.Profile
	// Aircraft supplies the aircraft positions the host tracks (ADS-B): every
	// transmission then stores the aircraft near its channel ("who was on the
	// air"). It may also implement watch.StationSource. Nil = the feature is
	// absent (a standalone receiver).
	Aircraft watch.AircraftSource
	// Alerts receives the openings and closings of the emergency watch
	// channels (the host's MQTT, webhook…). Nil = only the UI shows them.
	Alerts watch.AlertSink
	// KeywordAlerts receives the transcripts that contain one of the alert words (transcription.keywords and
	// the built-in emergency phrases); the UI shows them either way. Nil = only the UI.
	KeywordAlerts watch.KeywordSink
}

// Directories under DataDir.
const (
	// EmergencyDir holds the forced recordings of the emergency watch.
	EmergencyDir = "emergency"
	// SnippetsDir holds the IQ snippets.
	SnippetsDir = "iq-snippets"
)

// Receiver is a running airband receiver.
type Receiver struct {
	o   Options
	cfg *api.ConfigStore
	eng *engine.Engine
	mgr *device.Manager
	h   *api.Handler
	mux http.Handler

	hub     *share.Hub // copies of the dongle blocks for a receiver that shares it
	leaseMu sync.Mutex
	leases  []*lease

	router *output.Router
	forced *output.Router // the emergency watch's own recorder
	snips  *output.IQSnippets
	live   *output.LiveHub
	mixers *output.Mixers
	store  *activity.Store
	cnt    *counters.Counter
	trans  *transcribe.Service
	kw     *watch.Keywords
	atis   *atis.Hub

	watching  chan struct{} // closed when the airband.json watcher is up (tests)
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// New builds and starts the receiver.
func New(o Options) (*Receiver, error) {
	if o.ConfigPath == "" {
		return nil, errors.New("app: Options.ConfigPath is required")
	}
	if o.DataDir == "" {
		o.DataDir = filepath.Dir(o.ConfigPath)
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if err := os.MkdirAll(o.DataDir, 0o750); err != nil {
		return nil, fmt.Errorf("app: data dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(o.ConfigPath), 0o750); err != nil {
		return nil, fmt.Errorf("app: config dir: %w", err)
	}
	initial, err := config.LoadOrDefault(o.ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("app: %w", err)
	}
	if _, statErr := os.Stat(o.ConfigPath); os.IsNotExist(statErr) {
		if err := config.Save(o.ConfigPath, initial); err != nil {
			return nil, fmt.Errorf("app: write the default %s: %w", filepath.Base(o.ConfigPath), err)
		}
	}

	r := &Receiver{o: o, watching: make(chan struct{}), hub: share.NewHub()}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	fail := func(err error) (*Receiver, error) {
		r.Close()
		return nil, err
	}

	r.store, err = activity.Open(filepath.Join(o.DataDir, "activity.db"))
	if err != nil {
		return fail(fmt.Errorf("app: activity log: %w", err))
	}
	// The Activity counters live in the same database, apart from the log: its retention never touches them.
	r.cnt, err = counters.New(counters.Options{Store: r.store, Logf: o.Logf})
	if err != nil {
		return fail(fmt.Errorf("app: counters: %w", err))
	}
	sides := side.New()
	lo := activity.LoggerOptions{Logf: o.Logf, Side: func(ch string, level, std, near float64) string {
		return sides.Classify(ch, side.Features{LevelDB: level, StdDB: std, NearbyKm: near})
	}}
	if corr := watch.NewCorrelator(o.Aircraft, r.Config); corr != nil {
		lo.Aircraft = corr.Nearby
	}
	r.atis = atis.NewHub()
	r.kw = watch.NewKeywords(r.Config, r.channelLabel, o.KeywordAlerts, o.Logf)
	r.trans = transcribe.NewService(transcribe.ServiceOptions{Store: r.store, Config: r.Config, DataDir: o.DataDir,
		OnTranscript: func(e activity.Entry, t activity.Transcript) {
			r.cnt.Transcribed()
			r.kw.Observe(e, t)
			r.observeATIS(e, t)
		}, Logf: o.Logf, Budget: &transcribe.Budget{Cores: runtime.NumCPU(), CPU: transcribe.SystemCPU(), Drops: r.engineDrops}})
	lo.Linked = r.trans.Linked
	logger := activity.NewLogger(r.store, lo)

	factories := output.StreamFactories(output.StreamOptions{Logf: o.Logf, Title: func(source string) string {
		for _, ch := range r.Config().Channels {
			if ch.ID == source {
				return ch.Label
			}
		}
		return ""
	}, Priority: func(source string) bool {
		for _, ch := range r.Config().Channels {
			if ch.ID == source {
				return ch.Priority
			}
		}
		return false
	}})
	recOpts := output.RecorderOptions{
		BaseDir: o.DataDir,
		OnFile: func(rec output.Recording) {
			logger.FileWritten(rec.Source, rec.Start, rec.Path)
			r.cnt.Clip(rec.Source)
		},
		OnRemove: logger.FileRemoved,
		SkipRepeats: func(source string) bool {
			for _, ch := range r.Config().Channels {
				if ch.ID == source {
					return ch.SkipRepeats && !ch.WatchOn()
				}
			}
			return false
		},
		OnRepeat: func(rep, orig output.Recording) { logger.Repeated(rep.Source, rep.Start, orig.Start) },
		Logf:     o.Logf,
	}
	factories["file"] = output.FileFactory(recOpts)
	r.router = output.NewRouter(output.RouterOptions{Factories: factories, Logf: o.Logf})
	r.forced = output.NewRouter(output.RouterOptions{Factories: map[string]output.Factory{"file": output.FileFactory(recOpts)},
		Logf: o.Logf})
	emergencyDir := filepath.Join(o.DataDir, EmergencyDir)
	r.snips = output.NewIQSnippets(output.IQSnippetOptions{Dir: filepath.Join(o.DataDir, SnippetsDir), Logf: o.Logf})
	r.snips.Start(ctx)
	r.live = output.NewLiveHub(initial.Audio.StreamCodec, 256)
	r.mixers = output.NewMixers(output.MixersOptions{Out: output.Tee{r.router, r.live}})

	sources, probe := o.Sources, (func() string)(nil)
	if sources == nil {
		// The real dongles: a periodic pass lists them only when the USB devices changed
		// (a SoapySDR listing costs ~0.3 s of CPU on a Pi 3).
		sources, probe = nativeSources(), device.USBProbe
	}
	r.mgr = device.New(device.Options{Sources: sources, Probe: probe})
	r.mgr.SetExternal(o.External)
	reg := o.Remote
	if reg == nil {
		reg = registry.Default()
	}
	opener := o.Opener
	if opener == nil {
		opener = newOpener(r.mgr, reg)
	}

	r.eng, err = engine.New(engine.Options{Share: r.hub, Opener: opener, Audio: output.Tee{r.router, r.live, r.mixers, r.forced},
		IQ: r.snips, Logf: o.Logf, Profile: o.Profile})
	if err != nil {
		return fail(fmt.Errorf("app: engine: %w", err))
	}

	apply := func(c *config.Config) error {
		r.router.Apply(c.Outputs)
		if f, ok := watch.ForcedOutput(c, emergencyDir); ok {
			r.forced.Apply([]config.Output{f})
		} else {
			r.forced.Apply(nil)
		}
		r.snips.SetEnabled(c.Watch.IQSnippet, c.Watch.IQSnippetMaxBytes())
		r.mixers.Apply(c.Mixers, c.Channels)
		r.live.SetCodec(c.Audio.StreamCodec)
		r.trans.Apply(c)
		return r.eng.Apply(c)
	}
	r.cfg = api.NewConfigStore(o.ConfigPath, initial, apply)
	if err := apply(r.cfg.Current()); err != nil {
		return fail(fmt.Errorf("app: first apply: %w", err))
	}
	r.startServe(ctx, r.cfg.Current())

	r.h, err = api.New(api.Options{Shared: r.sharedUse, Engine: r.eng, Config: r.cfg, Router: r.router, Live: r.live, Activity: r.store, Counters: r.cnt,
		Devices: r.mgr, Remote: reg, Identity: r.newIdentity(), BaseDir: o.DataDir, Standalone: o.Standalone, Logf: o.Logf,
		RecordingDirs: []string{emergencyDir}, Aircraft: o.Aircraft != nil, Snippets: r.snips, Transcriber: r.trans, Keywords: r.kw, ATIS: r.atis,
		Station: stationOf(o.Aircraft)})
	if err != nil {
		return fail(err)
	}
	mux := http.NewServeMux()
	mux.Handle(api.Prefix, r.h)
	mux.Handle("/", web.Protect(web.Handler(), func(req *http.Request) web.Access {
		switch r.h.Access(req) {
		case api.AccessSetup:
			return web.AccessSetup
		case api.AccessLogin:
			return web.AccessLogin
		}
		return web.AccessOpen
	}))
	r.mux = mux

	events, unsub := r.eng.Subscribe(256)
	r.goroutine(func() { defer unsub(); logger.Run(ctx, events) })
	cntEvents, unsubCnt := r.eng.Subscribe(256)
	r.goroutine(func() { defer unsubCnt(); r.cnt.Run(ctx, cntEvents, r.floors) })
	kwHits, unsubKw := r.kw.Subscribe(64)
	r.goroutine(func() {
		defer unsubKw()
		for {
			select {
			case <-ctx.Done():
				return
			case <-kwHits:
				r.cnt.KeywordHit()
			}
		}
	})
	if o.Alerts != nil {
		emg := watch.NewEmergency(o.Alerts, r.channelLabel, o.Logf)
		evs, unsubEmg := r.eng.Subscribe(64)
		r.goroutine(func() { defer unsubEmg(); emg.Run(ctx, evs) })
	}
	r.goroutine(func() { r.mgr.Run(ctx) })
	r.goroutine(func() { r.trans.Run(ctx) })
	r.goroutine(func() { r.followDevices(ctx) })
	r.goroutine(func() {
		err := config.Watch(ctx, o.ConfigPath, config.WatchOptions{
			// An edit made between the first load and the watcher starting must not be lost.
			OnReady: func() {
				defer close(r.watching)
				if c, err := config.Load(o.ConfigPath); err == nil {
					if err := r.cfg.Reloaded(c); err != nil {
						o.Logf("airband: applying %s: %v", filepath.Base(o.ConfigPath), err)
					}
				}
			},
			OnChange: func(c *config.Config) {
				if err := r.cfg.Reloaded(c); err != nil {
					o.Logf("airband: applying the reloaded %s: %v", filepath.Base(o.ConfigPath), err)
				}
			},
			OnError: func(err error) {
				o.Logf("airband: %s not reloaded (the previous one stays in force): %v", filepath.Base(o.ConfigPath), err)
			},
		})
		if err != nil {
			o.Logf("airband: configuration watcher stopped: %v", err)
		}
	})
	return r, nil
}

func (r *Receiver) goroutine(f func()) {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		f()
	}()
}

// followDevices tells the engine when the device manager loses or regains a
// configured dongle, so the plan absorbs it.
func (r *Receiver) followDevices(ctx context.Context) {
	events, unsub := r.mgr.Subscribe(64)
	defer unsub()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			if ev.Kind != device.KindState && ev.Kind != device.KindConflict {
				continue
			}
			var present bool
			switch {
			case ev.Kind == device.KindConflict:
			case ev.State == device.Lost:
				present = false
			case ev.State == device.Detected || ev.State == device.Running:
				present = true
			default:
				continue
			}
			for _, d := range r.cfg.Current().Devices {
				if ev.Kind == device.KindConflict {
					if d.Serial != "" && strings.EqualFold(d.Serial, ev.Info.Serial) {
						r.eng.Yield(d.ID)
					}
					continue
				}
				if (d.Serial != "" && d.Serial == ev.Info.Serial) || d.ID == ev.Info.ID || d.ID == ev.Key || (d.URL != "" && d.URL == ev.Info.ID) {
					r.eng.SetPresent(d.ID, present)
				}
			}
		}
	}
}

// channelLabel names a channel for an alert (its label, else its id).
func (r *Receiver) channelLabel(id string) string {
	for _, ch := range r.Config().Channels {
		if ch.ID == id && ch.Label != "" {
			return ch.Label
		}
	}
	return id
}

// Handler serves the receiver's API under /api/v1/airband/ and its UI at "/".
// Mount it at "/" (standalone) or behind http.StripPrefix("/airband", …)
// (host, after the host's own authentication).
func (r *Receiver) Handler() http.Handler { return r.mux }

// Engine returns the running engine (status for hosts).
func (r *Receiver) Engine() *engine.Engine { return r.eng }

// Config returns the configuration in force.
func (r *Receiver) Config() *config.Config { return r.cfg.Current() }

// SetExternal replaces the dongles other programs hold. Call it again on a
// hot reload of the host's configuration.
func (r *Receiver) SetExternal(claims []device.ExternalClaim) { r.mgr.SetExternal(claims) }

// Close stops everything and releases every dongle. It is idempotent.
func (r *Receiver) Close() error {
	r.closeOnce.Do(func() {
		if r.cancel != nil {
			r.cancel()
		}
		if r.h != nil {
			_ = r.h.Close()
		}
		if r.eng != nil {
			_ = r.eng.Close()
		}
		// Stop the listeners of the config/events before the sinks go away.
		done := make(chan struct{})
		go func() { r.wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			r.o.Logf("airband: background goroutines did not stop within 10 s")
		}
		if r.trans != nil {
			_ = r.trans.Close()
		}
		if r.mixers != nil {
			r.mixers.Close()
		}
		if r.router != nil {
			_ = r.router.Close()
		}
		if r.forced != nil {
			_ = r.forced.Close()
		}
		if r.snips != nil {
			r.snips.Close()
		}
		if r.store != nil {
			_ = r.store.Close()
		}
	})
	return nil
}

// stationOf is the host's station position for GET suggest, when its aircraft source knows it (nil otherwise).
func stationOf(src watch.AircraftSource) func() (lat, lon float64, ok bool) {
	if s, is := src.(watch.StationSource); is {
		return s.Station
	}
	return nil
}

// floors is the noise floor of every dongle whose floor watch has a reading (the Activity counters average them).
func (r *Receiver) floors() []counters.Floor {
	var out []counters.Floor
	for _, d := range r.eng.Metrics().Devices {
		if d.RF != nil && d.RF.FloorDB != 0 {
			out = append(out, counters.Floor{Device: d.ID, DB: d.RF.FloorDB})
		}
	}
	return out
}

// engineDrops is the transcription budget's view of reception: the blocks every dongle lost (monotonic) and the
// DSP load in cores.
func (r *Receiver) engineDrops() (uint64, float64) {
	if r.eng == nil {
		return 0, 0
	}
	var drops uint64
	var load float64
	for _, d := range r.eng.Metrics().Devices {
		drops += d.Dropped
		load += d.Load.Total
	}
	return drops, load
}

// ConfiguredDongles lists the local dongles (driver and serial) the configuration uses, so a host can keep another
// receiver from offering them.
func (r *Receiver) ConfiguredDongles() []device.ExternalClaim {
	var out []device.ExternalClaim
	for _, d := range r.Config().Devices {
		if d.Enabled && d.Serial != "" {
			out = append(out, device.ExternalClaim{Driver: d.Driver, Serial: d.Serial, Index: -1})
		}
	}
	return out
}

// observeATIS lets the transcript of a channel marked `atis` vote on that airport's bulletin.
func (r *Receiver) observeATIS(e activity.Entry, t activity.Transcript) {
	for _, ch := range r.Config().Channels {
		if ch.ID == e.Channel && ch.ATIS != "" {
			r.atis.Observe(ch.ID, ch.ATIS, t.Text, e.Start)
			return
		}
	}
}

// ATIS returns the spoken ATIS of the channels marked `atis`, voted over their latest transcripts (empty when there is none).
func (r *Receiver) ATIS() []atis.Bulletin { return r.atis.Snapshot(time.Now()) }
