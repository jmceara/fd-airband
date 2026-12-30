// Package engine runs the airband receiver: one pipeline per
// dongle (reader → bounded ring → convert → channelizer → per-channel voice
// chains on a bounded worker pool), the scan controller that executes the
// planner's Plan (retune, discard the settling block, hold while a squelch is
// open), live re-planning on a config change or a dongle lost/returned,
// metrics for the status API, and leases: the spectrum and the level events
// are computed only while a client watches.
//
// Reception comes first: a driver never waits for the engine (the ring drops
// the block and counts it), and the engine never waits for a client
// (subscriptions are "latest wins" or drop-and-count). All scan timing uses
// stream time (samples received ÷ sample rate), so an IQ file replayed as
// fast as possible behaves like an accelerated live dongle.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/discover"
	"github.com/jmceara/fd-airband/planner"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/share"
)

// Defaults of Options fields left at zero.
const (
	DefaultQueueBlocks = 16
	DefaultRetryMin    = time.Second
	DefaultRetryMax    = 30 * time.Second
	// busyRetryMax bounds the back-off for a dongle someone else holds.
	busyRetryMax = time.Minute
)

// Opener opens the dongle a config entry names. In production it is a
// ManagerOpener (the device manager's lease, which reconnects by itself);
// tests and the IQ-file mode pass an OpenerFunc.
type Opener interface {
	Open(ctx context.Context, d config.Device) (driver.Device, error)
}

// OpenerFunc adapts a function to Opener.
type OpenerFunc func(ctx context.Context, d config.Device) (driver.Device, error)

// Open calls f.
func (f OpenerFunc) Open(ctx context.Context, d config.Device) (driver.Device, error) {
	return f(ctx, d)
}

// DefaultOwner is the name under which the engine claims a dongle from the device manager.
const DefaultOwner = "airband"

// ManagerOpener claims devices through the SDR device manager, so the engine
// never opens a unit another owner or an external program holds.
type ManagerOpener struct {
	Manager *device.Manager
	Owner   string // default DefaultOwner
}

// ErrAmbiguous: the serial a configured device names is reported by two or
// more units, so which physical dongle it means cannot be known (USB order
// changes when cables move; a bias-tee could feed the wrong antenna). The
// unit is not opened until each dongle has its own serial.
var ErrAmbiguous = errors.New("several dongles report this serial: give each one its own serial number")

// ErrBiasTeeNoSerial: the device powers its antenna (bias_tee) but the unit
// reports no serial, so it is known only by its place in the USB list. The
// power could reach another antenna after a cable moves; it is not opened
// until the dongle has its own serial (or bias_tee is turned off).
var ErrBiasTeeNoSerial = errors.New("bias-tee needs a dongle with its own serial number")

// Open finds the manager entry of d (by serial, then by id, key or — for
// SoapySDR — the driver id kept in url) and claims it. A unit whose serial is
// shared (Duplicate) is never opened: ErrAmbiguous; nor is a unit without a
// serial when d turns its bias-tee on: ErrBiasTeeNoSerial.
func (o ManagerOpener) Open(ctx context.Context, d config.Device) (driver.Device, error) {
	owner := o.Owner
	if owner == "" {
		owner = DefaultOwner
	}
	for _, en := range o.Manager.Snapshot() {
		if d.Driver != "" && en.Info.Driver != "" && en.Info.Driver != d.Driver {
			continue
		}
		if (d.Serial != "" && en.Info.Serial == d.Serial) || en.Info.ID == d.ID || en.Key == d.ID ||
			(d.URL != "" && en.Info.ID == d.URL) {
			if en.Duplicate {
				return nil, fmt.Errorf("%w: %s (serial %q)", ErrAmbiguous, d.ID, en.Info.Serial)
			}
			if d.BiasTee && en.Info.Serial == "" {
				return nil, fmt.Errorf("%w: %s", ErrBiasTeeNoSerial, d.ID)
			}
			return o.Manager.Claim(ctx, en.Key, owner)
		}
	}
	return nil, fmt.Errorf("%w: %s", driver.ErrNotFound, d.ID)
}

// AudioBlock is one block of demodulated audio of one channel.
type AudioBlock struct {
	Channel string
	Device  string
	Samples []float32 // valid only during the Audio call
	Rate    int
	// Channels is 2 for interleaved stereo (L,R) — only a mixer's output
	// ("mix:<id>") is stereo; 0 or 1 = mono, every channel the engine demodulates.
	Channels int
	Open     bool // squelch open at the end of the block (hang included)
	First    bool // a transmission started in this block
	// Closed: a transmission ended in this block (Short: shorter than min_tx,
	// not worth keeping). A cut by the scan moving away arrives as an empty
	// block with Closed and Open false, so a recorder never waits for a
	// channel that is no longer tuned.
	Closed bool
	Short  bool
	At     time.Time // capture time of the IQ block; equals Event.Time of the open event when First
}

// AudioSink receives every channel's audio. Audio runs on a worker goroutine,
// concurrently for different channels (in order for one channel), and must
// not block: copy what you need and return.
type AudioSink interface {
	Audio(a AudioBlock)
}

// IQBlock is one block of a channel's baseband IQ, after the channelizer and
// before the voice chain, with the squelch state the block left.
type IQBlock struct {
	Channel string
	Device  string
	FreqHz  int64
	Rate    float64     // channel sample rate (S/s)
	Samples []complex64 // valid only during the IQ call
	At      time.Time   // capture time of the IQ block
	Open    bool        // squelch open at the end of the block (hang included)
	First   bool        // a transmission started in this block
}

// IQSink receives every channel's baseband IQ. Like AudioSink it runs on a
// worker goroutine, concurrently for different channels and in order for one
// channel, and must not block: copy what you need and return.
type IQSink interface {
	IQ(b IQBlock)
}

// Options configures New.
type Options struct {
	Opener Opener
	Audio  AudioSink // nil: audio is computed and dropped (squelch/activity only)
	// IQ receives each channel's baseband (nil: none). Used by the IQ snippets.
	IQ IQSink
	// Share, when set, receives a copy of every block a device delivers while someone is subscribed
	// to it: how a second receiver of the host application uses the same dongle (package share).
	Share *share.Hub
	// Workers bounds the goroutines running voice chains (default GOMAXPROCS).
	Workers int
	// QueueBlocks is the ring depth between a driver and its pipeline.
	QueueBlocks int
	// Lossless makes the ring block the driver instead of dropping: only for
	// IQ-file replay as fast as possible (benchmarks, CI). Never for hardware.
	Lossless bool
	// RetryMin/RetryMax bound the back-off before reopening a failed dongle.
	RetryMin, RetryMax time.Duration
	// Logf receives operational messages (nil = discarded).
	Logf func(format string, args ...any)
	// Profile tunes the spectrum display for the board (zero = desktop
	// defaults); see DetectProfile.
	Profile Profile

	onRetune  func(dev string, window int, at time.Duration) // tests
	onBlock   func(dev string, at time.Duration)             // tests: after every block
	onActive  func(dev string, active []string)              // tests: channels of the window just set
	rfBucket  time.Duration                                  // tests: RF-health bucket (0 = rfhealth default)
	rfSettle  time.Duration                                  // tests: RF-health settle time (0 = rfhealth default)
	gainStart float64                                        // tests: smart gain's default start (0 = gainStartDB)
}

// Device states shown by Metrics.
const (
	StateRunning = "running"
	StateFailed  = "failed"  // open failed or the stream broke; retried with back-off
	StateEnded   = "ended"   // the source ended normally (IQ file without loop)
	StateAbsent  = "absent"  // SetPresent(false): the manager says the unit is gone
	StateWaiting = "waiting" // enabled, not opened yet
)

type slot struct {
	cfg     config.Device
	p       *pipeline
	state   string
	err     string
	opens   int
	retryAt time.Time
	backoff time.Duration
	asgKey  string
}

type slotView struct {
	id    string
	state string
	err   string
	opens int
	p     *pipeline
}

// Engine is the receiver. Its methods are safe for concurrent use.
type Engine struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	hub    hub
	jobs   chan job
	wg     sync.WaitGroup // workers
	bg     sync.WaitGroup // retry loop, end watchers
	kick   chan struct{}

	ctl     sync.Mutex // serialises Apply, SetPresent, retries, ends and Close
	cfg     *config.Config
	slots   map[string]*slot
	absent  map[string]bool
	closed  bool
	planKey string

	plan  atomic.Pointer[planner.Plan]
	view  atomic.Pointer[[]slotView]
	start time.Time

	emergency atomic.Bool // watch.emergency of the configuration in force

	divs    map[string]*combiner // diversity channels of the plan in force (under ctl)
	divView atomic.Pointer[map[string]*combiner]

	book  *discover.Book           // active-frequency discovery, shared by every dongle
	smart atomic.Pointer[smartCfg] // discovery and RF-health switches in force

	// gainMemo: the smart gain each dongle last held for gainStableAfter (gainKey → dB), where a new
	// controller of the same dongle starts. Lives as long as the engine.
	gainMemo sync.Map
}

// New returns an engine with no configuration; call Apply.
func New(o Options) (*Engine, error) {
	if o.Opener == nil {
		return nil, errors.New("engine: Options.Opener is required")
	}
	if o.Workers <= 0 {
		o.Workers = runtime.GOMAXPROCS(0)
	}
	if o.QueueBlocks <= 0 {
		o.QueueBlocks = DefaultQueueBlocks
	}
	if o.RetryMin <= 0 {
		o.RetryMin = DefaultRetryMin
	}
	if o.RetryMax < o.RetryMin {
		o.RetryMax = max(DefaultRetryMax, o.RetryMin)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{o: o, ctx: ctx, cancel: cancel, jobs: make(chan job), kick: make(chan struct{}, 1),
		slots: map[string]*slot{}, absent: map[string]bool{}, start: time.Now(), divs: map[string]*combiner{},
		book: discover.NewBook(nil)}
	e.hub.init()
	empty := planner.Build(nil, nil, planner.Options{})
	e.plan.Store(&empty)
	e.view.Store(&[]slotView{})
	for range o.Workers {
		e.wg.Add(1)
		go e.worker()
	}
	e.bg.Add(1)
	go e.retryLoop()
	return e, nil
}

func (e *Engine) logf(format string, args ...any) {
	if e.o.Logf != nil {
		e.o.Logf(format, args...)
	}
}

// Apply makes cfg the running configuration: devices are opened, closed or
// reconfigured, the plan is rebuilt and every pipeline whose share of it
// changed is reassigned without stopping its stream. cfg is copied. It
// returns when the new plan is in place.
func (e *Engine) Apply(cfg *config.Config) error {
	cp, err := clone(cfg)
	if err != nil {
		return err
	}
	e.ctl.Lock()
	defer e.ctl.Unlock()
	if e.closed {
		return errors.New("engine: closed")
	}
	e.cfg = cp
	e.emergency.Store(cp.Watch.EmergencyOn())
	e.applySmart(cp)
	e.reconcileLocked()
	return nil
}

// SetPresent tells the engine a dongle disappeared (false) or came back
// (true), e.g. from device-manager events; the plan absorbs the change.
func (e *Engine) SetPresent(id string, present bool) {
	e.ctl.Lock()
	defer e.ctl.Unlock()
	if e.closed {
		return
	}
	if present {
		// A scan reports a dongle another program holds as present again and
		// again: only a real return may skip the back-off.
		if !e.absent[id] {
			return
		}
		delete(e.absent, id)
		if s := e.slots[id]; s != nil && s.p == nil {
			s.state, s.err, s.retryAt, s.backoff = StateWaiting, "", time.Time{}, 0
		}
	} else {
		e.absent[id] = true
		if s := e.slots[id]; s != nil {
			e.closeSlotLocked(s)
			s.state, s.err = StateAbsent, ""
		}
	}
	if e.cfg != nil {
		e.reconcileLocked()
	}
}

// Yield lets go of the dongle of device id because it now belongs to another
// use (the host application gave it away). It is tried again with back-off.
func (e *Engine) Yield(id string) {
	e.ctl.Lock()
	defer e.ctl.Unlock()
	s := e.slots[id]
	if e.closed || e.cfg == nil || s == nil || s.p == nil {
		return
	}
	e.closeSlotLocked(s)
	e.failLocked(s, fmt.Errorf("%w: the dongle was given to another use", driver.ErrBusy))
	e.hub.publish(Event{Kind: EventDevice, Device: id, State: s.state, Err: s.err, Time: time.Now()})
	e.reconcileLocked()
}

// Window is what a running device is tuned to, for a receiver that shares the dongle.
type Window struct {
	Device   string
	CentreHz int64
	Rate     int
	// Scanning is true when the device steps through several windows: its centre then changes
	// and a second receiver cannot rely on it.
	Scanning bool
}

// Windows lists the devices that are open and tuned.
func (e *Engine) Windows() []Window {
	var out []Window
	for _, v := range *e.view.Load() {
		if v.p == nil || v.state != StateRunning {
			continue
		}
		if c := v.p.winCentre.Load(); c != 0 {
			out = append(out, Window{Device: v.id, CentreHz: c, Rate: v.p.rate, Scanning: v.p.scanning.Load()})
		}
	}
	return out
}

// Plan returns the plan in force.
func (e *Engine) Plan() planner.Plan { return *e.plan.Load() }

// Close stops every pipeline, closes the devices and waits for every
// goroutine the engine started.
func (e *Engine) Close() error {
	e.ctl.Lock()
	if e.closed {
		e.ctl.Unlock()
		return nil
	}
	e.closed = true
	for _, s := range e.slots {
		e.closeSlotLocked(s)
	}
	for _, d := range e.divs {
		d.close()
	}
	e.publishViewLocked()
	e.ctl.Unlock()
	e.cancel()
	e.bg.Wait()
	close(e.jobs)
	e.wg.Wait()
	return nil
}

func clone(c *config.Config) (*config.Config, error) {
	if c == nil {
		return nil, errors.New("engine: nil config")
	}
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	out := &config.Config{}
	if err := json.Unmarshal(b, out); err != nil {
		return nil, err
	}
	return out, nil // encoding/json keeps config.Secret values (only fmt masks them)
}

func (e *Engine) retryLoop() {
	defer e.bg.Done()
	for {
		e.ctl.Lock()
		var next time.Time
		for _, s := range e.slots {
			if s.p == nil && s.state == StateFailed && (next.IsZero() || s.retryAt.Before(next)) {
				next = s.retryAt
			}
		}
		e.ctl.Unlock()
		var tc <-chan time.Time
		var t *time.Timer
		if !next.IsZero() {
			t = time.NewTimer(max(time.Until(next), 0))
			tc = t.C
		}
		select {
		case <-e.ctx.Done():
			if t != nil {
				t.Stop()
			}
			return
		case <-e.kick:
			if t != nil {
				t.Stop()
			}
		case <-tc:
			e.ctl.Lock()
			if !e.closed && e.cfg != nil {
				e.reconcileLocked()
			}
			e.ctl.Unlock()
		}
	}
}

func (e *Engine) kickRetry() {
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// deviceEnded is called (on its own goroutine) when a pipeline's stream ended
// by itself.
func (e *Engine) deviceEnded(p *pipeline, err error) {
	e.ctl.Lock()
	defer e.ctl.Unlock()
	s := e.slots[p.id]
	if e.closed || s == nil || s.p != p {
		return
	}
	e.closeSlotLocked(s)
	if err != nil {
		e.failLocked(s, err)
		e.logf("airband: device %s stream ended: %v", p.id, err)
	} else {
		s.state, s.err = StateEnded, ""
		e.logf("airband: device %s source ended", p.id)
	}
	e.hub.publish(Event{Kind: EventDevice, Device: p.id, State: s.state, Err: s.err, Time: time.Now()})
	e.reconcileLocked()
}

func (e *Engine) failLocked(s *slot, err error) {
	s.state, s.err = StateFailed, err.Error()
	if s.backoff == 0 {
		s.backoff = e.o.RetryMin
	} else {
		limit := e.o.RetryMax
		if errors.Is(err, driver.ErrBusy) {
			limit = max(limit, busyRetryMax)
		}
		s.backoff = min(s.backoff*2, limit)
	}
	j := time.Duration(float64(s.backoff) * 0.2 * (2*rand.Float64() - 1))
	s.retryAt = time.Now().Add(s.backoff + j)
	e.kickRetry()
}

func (e *Engine) closeSlotLocked(s *slot) {
	if s.p != nil {
		s.p.close()
		s.p = nil
		s.asgKey = ""
	}
}

// needsReopen: settings that only a new device can apply.
func needsReopen(a, b config.Device) bool {
	return a.Driver != b.Driver || a.Serial != b.Serial || a.URL != b.URL || a.SampleRate != b.SampleRate
}

func (e *Engine) reconcileLocked() {
	cfg := e.cfg
	desired := map[string]config.Device{}
	for _, d := range cfg.Devices {
		if d.Enabled {
			desired[d.ID] = d
		}
	}
	for id, s := range e.slots {
		d, ok := desired[id]
		if !ok {
			e.closeSlotLocked(s)
			delete(e.slots, id)
			continue
		}
		if needsReopen(s.cfg, d) {
			e.closeSlotLocked(s)
			s.state, s.err, s.retryAt, s.backoff = StateWaiting, "", time.Time{}, 0
		}
		s.cfg = d
	}
	now := time.Now()
	for _, d := range cfg.Devices {
		if !d.Enabled {
			continue
		}
		s := e.slots[d.ID]
		if s == nil {
			s = &slot{cfg: d, state: StateWaiting}
			e.slots[d.ID] = s
		}
		if e.absent[d.ID] {
			s.state = StateAbsent
			continue
		}
		if s.p != nil || s.state == StateEnded || (s.state == StateFailed && now.Before(s.retryAt)) {
			continue
		}
		p, err := e.openPipeline(d)
		s.opens++
		if err != nil {
			e.failLocked(s, err)
			e.logf("airband: device %s: %v", d.ID, err)
			e.hub.publish(Event{Kind: EventDevice, Device: d.ID, State: s.state, Err: s.err, Time: now})
			continue
		}
		s.p, s.state, s.err, s.backoff, s.asgKey = p, StateRunning, "", 0, ""
		e.hub.publish(Event{Kind: EventDevice, Device: d.ID, State: s.state, Time: now})
	}

	var devs []planner.Device
	for _, d := range cfg.Devices {
		if s := e.slots[d.ID]; s != nil && s.p != nil {
			devs = append(devs, planner.Device{ID: d.ID, SampleRate: s.p.rate, MaxSpanHz: s.p.spanHz})
		}
	}
	chs := map[string]config.Channel{}
	var pch []planner.Channel
	for _, c := range cfg.Channels {
		if c.Enabled {
			// The effective voice-activity switch (the channel's own or watch.vad) is part of the chain's
			// fingerprint, so a change reaches the chain.
			on := cfg.VADOn(c)
			c.VAD = &on
			minMs := cfg.VADMinVoiceMs(c)
			c.VADMinVoiceMs = &minMs
			shortMs := cfg.VADShortOpenMs(c)
			c.VADShortOpenMs = &shortMs
			chs[c.ID] = c
			pch = append(pch, planner.Channel{ID: c.ID, FreqHz: c.FreqHz, Priority: c.Priority, Diversity: c.Diversity})
		}
	}
	scan := planner.ScanConfig{
		Dwell:           time.Duration(cfg.Scan.DwellMs) * time.Millisecond,
		MaxHold:         time.Duration(cfg.Scan.MaxHoldS) * time.Second,
		PriorityRevisit: time.Duration(cfg.Scan.PriorityRevisit) * time.Millisecond,
		Probe:           time.Duration(cfg.Scan.ProbeMs) * time.Millisecond,
		ByActivity:      cfg.Scan.ActivityOrder,
	}
	plan := planner.Build(pch, devs, planner.Options{Scan: scan})
	audioRate := cfg.Audio.RateHz
	if audioRate == 0 {
		audioRate = 8000
	}
	e.syncDiversityLocked(plan, chs, audioRate)
	for _, dp := range plan.Devices {
		s := e.slots[dp.Device]
		if s == nil || s.p == nil {
			continue
		}
		a := newAssignment(plan, dp, chs, scan, audioRate, s.cfg, e.divs)
		if a.key != s.asgKey {
			s.asgKey = a.key
			s.p.assign(a)
		}
	}
	e.plan.Store(&plan)
	// The view goes out before the plan event: whoever wakes on the event and reads Metrics must find the devices
	// as they are in that plan (opens, state), not as they were before it.
	e.publishViewLocked()
	if b, _ := json.Marshal(plan); string(b) != e.planKey {
		e.planKey = string(b)
		e.hub.publish(Event{Kind: EventPlan, Time: time.Now(), Plan: &plan})
	}
	e.kickRetry()
}

func (e *Engine) publishViewLocked() {
	v := make([]slotView, 0, len(e.slots))
	if e.cfg != nil {
		for _, d := range e.cfg.Devices {
			if s := e.slots[d.ID]; s != nil {
				v = append(v, slotView{id: d.ID, state: s.state, err: s.err, opens: s.opens, p: s.p})
			}
		}
	}
	e.view.Store(&v)
}

// parseGain maps airband.json "gain" ("auto", "" or dB as text).
func parseGain(s string) (driver.GainSpec, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "auto") {
		return driver.GainSpec{Mode: driver.GainAuto}, nil
	}
	db, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return driver.GainSpec{}, fmt.Errorf("engine: gain %q: %w", s, err)
	}
	return driver.GainSpec{Mode: driver.GainDB, DB: db}, nil
}
