package output

import (
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/audio"
	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// MixerSourcePrefix marks a mixer in an output's sources ("mix:<mixer id>").
const MixerSourcePrefix = config.MixerSourcePrefix

// Mixers defaults for MixersOptions fields left at zero.
const (
	DefaultMixChunk   = 20 * time.Millisecond
	DefaultMixLatency = 200 * time.Millisecond
	DefaultMixHang    = 300 * time.Millisecond
)

// Demand is implemented by sinks that can say whether anybody consumes a
// source right now (Router: an output lists it; LiveHub: a listener follows
// it). Mixers skip the work of a mixer nobody consumes.
type Demand interface {
	Wants(source string) bool
}

// MixersOptions configures NewMixers.
type MixersOptions struct {
	// Out receives every mixer's stereo blocks as Channel "mix:<id>",
	// Channels 2 — normally Tee{router, live}. Required.
	Out engine.AudioSink
	// Chunk is the mixing cadence; Latency is the jitter buffer: a mixer
	// emits the audio due Latency ago, so inputs that arrive in bursts (or
	// from different dongles) line up. Hang keeps a mix "open" across short
	// gaps so one transmission is not split in two.
	Chunk, Latency, Hang time.Duration
	// Now is the clock (tests); default time.Now.
	Now func() time.Time
}

// Mixers runs the server-side mixers: each one sums its
// channels with a gain and a pan per channel and priority ducking into one
// stereo stream, emitted on a clock as the source "mix:<id>" that any output
// — and live listening — can take. It is an engine.AudioSink: put it in the
// engine's Tee next to the Router and the LiveHub. Audio never blocks.
type Mixers struct {
	o     MixersOptions
	table atomic.Pointer[map[string][]mixRef] // channel id → the mixers it feeds

	mu     sync.Mutex
	mixers []*mixState
	closed bool
	stop   chan struct{}
	done   chan struct{}
}

type mixRef struct {
	m   *mixState
	idx int
}

type mixState struct {
	id     string
	source string
	cfg    config.Mixer
	inputs []audio.MixInput

	mu       sync.Mutex
	mix      *audio.Mixer // nil until the first block fixes the rate
	rate     int
	t0       time.Time
	emitted  int64
	open     bool
	lastLoud time.Time
	buf      []float32 // owned by the pump goroutine
	skipped  atomic.Uint64
}

var _ engine.AudioSink = (*Mixers)(nil)

// NewMixers returns a mixer set with no mixers and starts its clock; call
// Apply, and Close when done.
func NewMixers(o MixersOptions) *Mixers {
	if o.Chunk <= 0 {
		o.Chunk = DefaultMixChunk
	}
	if o.Latency < 0 {
		o.Latency = 0
	} else if o.Latency == 0 {
		o.Latency = DefaultMixLatency
	}
	if o.Hang <= 0 {
		o.Hang = DefaultMixHang
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	m := &Mixers{o: o, stop: make(chan struct{}), done: make(chan struct{})}
	empty := map[string][]mixRef{}
	m.table.Store(&empty)
	go m.loop()
	return m
}

// Apply makes mixers the running set. A mixer whose configuration and input
// priorities did not change keeps its state; the others start afresh.
func (m *Mixers) Apply(mixers []config.Mixer, channels []config.Channel) {
	prio := map[string]bool{}
	for _, c := range channels {
		prio[c.ID] = c.Priority
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	old := map[string]*mixState{}
	for _, ms := range m.mixers {
		old[ms.id] = ms
	}
	next := make([]*mixState, 0, len(mixers))
	table := map[string][]mixRef{}
	for _, c := range mixers {
		inputs := make([]audio.MixInput, len(c.Inputs))
		for i, in := range c.Inputs {
			inputs[i] = audio.MixInput{Gain: audio.DBToGain(in.GainDB), Pan: float32(in.Pan), Priority: prio[in.Ch]}
		}
		ms := old[c.ID]
		if ms == nil || !sameMixer(ms, c, inputs) {
			ms = &mixState{id: c.ID, source: MixerSourcePrefix + c.ID, cfg: cloneMixer(c), inputs: inputs}
		}
		next = append(next, ms)
		for i, in := range c.Inputs {
			table[in.Ch] = append(table[in.Ch], mixRef{m: ms, idx: i})
		}
	}
	m.mixers = next
	m.table.Store(&table)
}

func sameMixer(ms *mixState, c config.Mixer, inputs []audio.MixInput) bool {
	return ms.cfg.ID == c.ID && slices.Equal(ms.cfg.Inputs, c.Inputs) && ms.cfg.Duck() == c.Duck() &&
		slices.Equal(ms.inputs, inputs)
}

func cloneMixer(c config.Mixer) config.Mixer {
	c.Inputs = slices.Clone(c.Inputs)
	if c.DuckDB != nil {
		d := *c.DuckDB
		c.DuckDB = &d
	}
	return c
}

// Audio queues a channel block for every mixer that takes the channel.
func (m *Mixers) Audio(a engine.AudioBlock) {
	refs := (*m.table.Load())[a.Channel]
	if len(refs) == 0 || len(a.Samples) == 0 || a.Channels == 2 {
		return
	}
	audible := a.Open || a.Closed
	for _, r := range refs {
		ms := r.m
		ms.mu.Lock()
		if ms.mix == nil {
			ms.rate = a.Rate
			ms.mix = audio.NewMixer(ms.inputs, ms.cfg.Duck(), int(int64(a.Rate)*int64(3*m.o.Latency+time.Second)/int64(time.Second)))
			ms.t0 = m.o.Now()
		}
		if a.Rate == ms.rate {
			ms.mix.Push(r.idx, a.Samples, audible)
		} else {
			ms.skipped.Add(1) // channels of one mixer share the audio rate
		}
		ms.mu.Unlock()
	}
}

// Close stops the clock (idempotent).
func (m *Mixers) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	empty := map[string][]mixRef{}
	m.table.Store(&empty)
	m.mu.Unlock()
	close(m.stop)
	<-m.done
}

func (m *Mixers) loop() {
	defer close(m.done)
	t := time.NewTicker(m.o.Chunk)
	defer t.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-t.C:
			m.pump(m.o.Now())
		}
	}
}

// pump emits, for every mixer, the audio due by now (minus the latency).
func (m *Mixers) pump(now time.Time) {
	m.mu.Lock()
	ms := slices.Clone(m.mixers)
	m.mu.Unlock()
	demand, _ := m.o.Out.(Demand)
	for _, x := range ms {
		m.pumpOne(x, now, demand)
	}
}

func (m *Mixers) pumpOne(x *mixState, now time.Time, demand Demand) {
	x.mu.Lock()
	if x.mix == nil {
		x.mu.Unlock()
		return
	}
	rate := int64(x.rate)
	due := int64(now.Sub(x.t0)-m.o.Latency) * rate / int64(time.Second)
	n := due - x.emitted
	if n <= 0 {
		x.mu.Unlock()
		return
	}
	if n > rate {
		// The clock jumped (suspend, a stalled host): resynchronise, do not
		// emit a second of catch-up.
		x.emitted = due - rate/10
		n = rate / 10
	}
	if demand != nil && !demand.Wants(x.source) {
		// Nobody takes this mix now: drop the due audio unmixed.
		x.mix.Skip(int(n))
		x.emitted += n
		x.open = false
		x.mu.Unlock()
		return
	}
	var loud bool
	x.buf, loud = x.mix.Mix(x.buf, int(n))
	x.emitted += n
	at := now.Add(-m.o.Latency)
	if loud {
		x.lastLoud = at
	}
	open := loud || (x.open && at.Sub(x.lastLoud) < m.o.Hang)
	first, closed := open && !x.open, !open && x.open
	x.open = open
	buf := x.buf
	x.mu.Unlock()
	m.o.Out.Audio(engine.AudioBlock{Channel: x.source, Device: "mixer", Samples: buf, Rate: int(rate), Channels: 2,
		Open: open, First: first, Closed: closed, At: at})
}

// Wants reports whether any sink of the tee consumes source (a sink that
// cannot tell counts as wanting everything).
func (t Tee) Wants(source string) bool {
	for _, s := range t {
		d, ok := s.(Demand)
		if !ok || d.Wants(source) {
			return true
		}
	}
	return false
}
