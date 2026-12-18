package engine

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmceara/fd-airband/planner"
	"github.com/jmceara/fd-sdr/dsp/fft"
	"github.com/jmceara/fd-sdr/dsp/spectrum"
)

// EventKind classifies an Event.
type EventKind uint8

const (
	// EventSquelch: a transmission opened (Open) or closed (Duration, Short, Cut).
	EventSquelch EventKind = iota + 1
	// EventStuck: the stuck-carrier protection moved the threshold (ValueDB).
	EventStuck
	// EventPlan: the plan changed (Plan).
	EventPlan
	// EventDevice: a dongle changed state (State, Err).
	EventDevice
	// EventGain: smart gain stepped the tuner gain to ValueDB; State says why
	// ("clip": the ADC clipped, "floor": the noise floor sat under the ADC noise, "ceiling": the last step up only raised the noise and was undone).
	EventGain
	// EventPPM: drift tracking moved the correction in force to PPM; ValueDB is
	// the residual error it estimates afterwards, in ppm.
	EventPPM
	// EventEmergency: a transmission opened (Open) or closed (Duration, Short, Cut)
	// on an emergency watch channel (FreqHz) while the emergency watch is on. It
	// follows the channel's EventSquelch.
	EventEmergency
	// EventBranch: a diversity channel switched to the branch of Device (its SNRDB, LevelDB).
	EventBranch
	// EventRFHealth: the noise floor of Device's tuned window (Channel empty) or of one of its channels rose
	// (State "rise", ValueDB the rise in dB within the configured window, LevelDB the floor in dBFS), fell back
	// ("ok") or its history started over by design while alarmed ("reset": a gain step, a new correction).
	EventRFHealth
)

// Event is something the activity log, the UI or an output reacts to.
// Delivered without blocking the engine: a full subscriber
// drops it and EventsDropped counts.
type Event struct {
	Kind     EventKind
	Device   string
	Channel  string
	Time     time.Time     // capture time of the block that caused it
	StreamAt time.Duration // channel stream time
	Open     bool
	Duration time.Duration // close: transmission length without hang
	Short    bool          // close: shorter than min_tx, or no voice (NoVoice): not worth recording
	NoVoice  bool          // close: voice-activity detection heard no voice (Short is set too)
	Cut      bool          // close: forced because the scan moved away
	LevelDB  float64
	SNRDB    float64
	// LevelStdDB (close): the spread of the channel level, in dB, over the blocks of the transmission.
	LevelStdDB float64
	ValueDB    float64
	State      string
	Err        string
	PPM        int
	FreqHz     int64 // EventEmergency: the channel's frequency
	Plan       *planner.Plan
}

// Lease rates.
const (
	levelInterval  = 100 * time.Millisecond // ≤ 10 Hz
	MaxSpectrumFPS = 30
)

// Watch is one client's lease on a stream computed on demand: the engine
// computes it only while at least one Watch is open, and delivers "latest
// wins" (a slow client sees the newest value, never a backlog). C is never
// closed; Close releases the lease.
type Watch[T any] struct {
	c       chan T
	dropped atomic.Uint64
	once    sync.Once
	release func()
}

func newWatch[T any](release func()) *Watch[T] {
	return &Watch[T]{c: make(chan T, 1), release: release}
}

// C delivers the values.
func (w *Watch[T]) C() <-chan T { return w.c }

// Dropped counts values replaced before the client read them.
func (w *Watch[T]) Dropped() uint64 { return w.dropped.Load() }

// Close ends the lease (idempotent).
func (w *Watch[T]) Close() { w.once.Do(w.release) }

func (w *Watch[T]) offer(v T) {
	select {
	case w.c <- v:
		return
	default:
	}
	select {
	case <-w.c:
		w.dropped.Add(1)
	default:
	}
	select {
	case w.c <- v:
	default:
		w.dropped.Add(1)
	}
}

// SpectrumFrame is one spectrum of a dongle (the fields of the spectrum frame): Bins are
// quantised dB (spectrum.FloorDB + v·spectrum.StepDB), lowest frequency
// first; bin i is at CentreHz + (i − len/2)·SpanHz/len. Taken from the
// channelizer FFT (rectangular window), so it costs no extra FFT.
type SpectrumFrame struct {
	Device   string
	Seq      uint64
	CentreHz float64
	SpanHz   float64
	Bins     []uint8 // shared by every watcher: read-only
	NoiseDB  float32
	At       time.Time
}

// LevelFrame is the level of every live channel of one dongle (≤ 10 Hz).
type LevelFrame struct {
	Device   string
	At       time.Time
	Channels []ChannelLevel
}

// ChannelLevel is one channel's level (the "lvl" event).
type ChannelLevel struct {
	ID      string
	LevelDB float64
	SNRDB   float64
	Open    bool
}

type specWatch struct {
	w        *Watch[SpectrumFrame]
	interval time.Duration
	next     time.Time
}

// hub holds the subscribers and the leases.
type hub struct {
	mu      sync.Mutex
	subs    map[chan Event]struct{}
	dropped atomic.Uint64
	spec    map[string][]*specWatch
	specN   atomic.Int32
	levels  []*Watch[LevelFrame]
	levelN  atomic.Int32
}

func (h *hub) init() {
	h.subs = map[chan Event]struct{}{}
	h.spec = map[string][]*specWatch{}
}

func (h *hub) publish(ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- ev:
		default:
			h.dropped.Add(1)
		}
	}
}

// Subscribe returns a channel of events (buffer n) and its cancel function.
func (e *Engine) Subscribe(n int) (<-chan Event, func()) {
	c := make(chan Event, max(n, 1))
	e.hub.mu.Lock()
	e.hub.subs[c] = struct{}{}
	e.hub.mu.Unlock()
	var once sync.Once
	return c, func() {
		once.Do(func() {
			e.hub.mu.Lock()
			delete(e.hub.subs, c)
			e.hub.mu.Unlock()
		})
	}
}

// ErrUnknownDevice is returned by WatchSpectrum for a device not configured.
var ErrUnknownDevice = errors.New("engine: unknown device")

// WatchSpectrum leases the spectrum of a dongle at fps frames per second
// (1..MaxSpectrumFPS, stream permitting).
func (e *Engine) WatchSpectrum(dev string, fps int) (*Watch[SpectrumFrame], error) {
	known := false
	for _, v := range *e.view.Load() {
		known = known || v.id == dev
	}
	if !known {
		return nil, ErrUnknownDevice
	}
	fps = min(max(fps, 1), e.o.Profile.maxSpectrumFPS())
	sw := &specWatch{interval: time.Second / time.Duration(fps)}
	h := &e.hub
	sw.w = newWatch[SpectrumFrame](func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		l := h.spec[dev]
		if i := slices.Index(l, sw); i >= 0 {
			h.spec[dev] = slices.Delete(l, i, i+1)
			h.specN.Add(-1)
		}
	})
	h.mu.Lock()
	h.spec[dev] = append(h.spec[dev], sw)
	h.specN.Add(1)
	h.mu.Unlock()
	return sw.w, nil
}

// WatchLevels leases the level frames of every dongle (≤ 10 Hz each).
func (e *Engine) WatchLevels() *Watch[LevelFrame] {
	h := &e.hub
	var w *Watch[LevelFrame]
	w = newWatch[LevelFrame](func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if i := slices.Index(h.levels, w); i >= 0 {
			h.levels = slices.Delete(h.levels, i, i+1)
			h.levelN.Add(-1)
		}
	})
	h.mu.Lock()
	h.levels = append(h.levels, w)
	h.levelN.Add(1)
	h.mu.Unlock()
	return w
}

// spectrum builds a frame from the most recent samples for the watchers due.
func (p *pipeline) spectrum(now time.Time) {
	if !p.spec.full() {
		return
	}
	h := &p.e.hub
	h.mu.Lock()
	due := p.dueBuf[:0]
	for _, sw := range h.spec[p.id] {
		if !now.Before(sw.next) {
			sw.next = now.Add(sw.interval)
			due = append(due, sw)
		}
	}
	h.mu.Unlock()
	p.dueBuf = due
	if len(due) == 0 {
		return
	}
	bins := p.spec.transform()
	n := len(bins)
	if cap(p.specDB) < n {
		p.specDB = make([]float32, n)
		p.scratch = make([]float32, n)
	}
	db := p.specDB[:n]
	scale := 1 / (float32(n) * float32(n)) // full-scale sine = 0 dBFS
	half := n / 2
	for i := range db {
		x := bins[(i+half)%n] // DC in the middle
		re, im := real(x), imag(x)
		db[i] = dbfs((re*re + im*im) * scale)
	}
	q := make([]uint8, n)
	spectrum.Quantize(q, db)
	seq := p.m.specFrames.Add(1)
	f := SpectrumFrame{Device: p.id, Seq: seq, CentreHz: float64(p.tuned), SpanHz: float64(p.rate), Bins: q,
		NoiseDB: spectrum.NoiseFloor(db, p.scratch), At: now}
	for _, sw := range due {
		sw.w.offer(f)
	}
}

// specTap keeps the most recent samples of a pipeline while someone watches
// its spectrum and transforms them on demand (rectangular window, like the
// channelizer FFT the frames used to come from). Only the pipeline goroutine
// touches it; nothing is copied while nobody watches.
type specTap struct {
	ring  []complex64
	pos   int
	fill  int
	plan  *fft.Plan
	work  []complex64
	ready bool
}

// specSize returns the transform size for rate: the power of two nearest to
// rate/binHz (the profile's bin width; 16384 at 2.048 MS/s and 125 Hz), within
// the spectrum package limits.
func specSize(rate int, binHz float64) int {
	n := spectrum.MinSize
	for n < spectrum.MaxSize && float64(2*n) <= float64(rate)/binHz*1.5 {
		n *= 2
	}
	return n
}

func (t *specTap) reset() { t.pos, t.fill = 0, 0 }

// push appends x, allocating the ring and plan on first use.
func (t *specTap) push(x []complex64, rate int, binHz float64) {
	if !t.ready {
		n := specSize(rate, binHz)
		plan, err := fft.NewPlan(n)
		if err != nil {
			return
		}
		t.ring, t.work, t.plan, t.ready = make([]complex64, n), make([]complex64, n), plan, true
	}
	n := len(t.ring)
	if len(x) >= n {
		x = x[len(x)-n:]
	}
	k := copy(t.ring[t.pos:], x)
	copy(t.ring, x[k:])
	t.pos = (t.pos + len(x)) % n
	t.fill = min(t.fill+len(x), n)
}

func (t *specTap) full() bool { return t.ready && t.fill == len(t.ring) }

// transform returns the FFT of the ring in time order (valid until the next call).
func (t *specTap) transform() []complex64 {
	k := copy(t.work, t.ring[t.pos:])
	copy(t.work[k:], t.ring[:t.pos])
	t.plan.Forward(t.work, t.work)
	return t.work
}

func (p *pipeline) publishLevels(now time.Time) {
	if len(p.active) == 0 {
		return
	}
	f := LevelFrame{Device: p.id, At: now, Channels: make([]ChannelLevel, 0, len(p.active))}
	for _, cs := range p.active {
		if cs.div != nil && cs.div.activeDev() != p.id {
			continue // a diversity channel shows the branch heard
		}
		sq := cs.chain.Squelch()
		f.Channels = append(f.Channels, ChannelLevel{ID: cs.id, LevelDB: sq.LevelDBFS(), SNRDB: sq.SNRDB(), Open: sq.Open()})
	}
	h := &p.e.hub
	h.mu.Lock()
	ws := slices.Clone(h.levels)
	h.mu.Unlock()
	for _, w := range ws {
		w.offer(f)
	}
}
