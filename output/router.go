package output

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// Factory builds an output of one type from its configuration.
type Factory func(cfg config.Output) (Output, error)

// Router defaults for RouterOptions fields left at zero.
const (
	DefaultQueueFrames = 64
	DefaultRetryMin    = time.Second
	DefaultRetryMax    = 30 * time.Second
	DefaultStopTimeout = 3 * time.Second
	DefaultTickEvery   = time.Second
)

// RouterOptions configures NewRouter.
type RouterOptions struct {
	// Factories maps an output type ("file", …) to its constructor. A type
	// without a factory shows as StateUnsupported and receives nothing.
	Factories map[string]Factory
	// QueueFrames bounds the frames waiting for one output; when full, new
	// frames for that output are dropped and counted (reception first).
	QueueFrames int
	// RetryMin/RetryMax bound the back-off before restarting a failed output.
	RetryMin, RetryMax time.Duration
	// StopTimeout bounds how long Apply/Close wait for an output to stop; a
	// hung output is abandoned (logged) instead of hanging the caller.
	StopTimeout time.Duration
	// TickEvery is the Ticker cadence.
	TickEvery time.Duration
	// Logf receives operational messages (nil = discarded).
	Logf func(format string, args ...any)
}

// Router is the engine's AudioSink: it routes every channel's audio to the
// outputs that list it in sources. Safe for concurrent use; Audio never
// blocks and takes no lock (the route table is swapped atomically).
type Router struct {
	o      RouterOptions
	routes atomic.Pointer[map[string][]*runner]
	pool   sync.Pool

	mu      sync.Mutex
	runners []*runner // config order
	closed  bool
}

var _ engine.AudioSink = (*Router)(nil)

// NewRouter returns a router with no outputs; call Apply.
func NewRouter(o RouterOptions) *Router {
	if o.QueueFrames <= 0 {
		o.QueueFrames = DefaultQueueFrames
	}
	if o.RetryMin <= 0 {
		o.RetryMin = DefaultRetryMin
	}
	if o.RetryMax < o.RetryMin {
		o.RetryMax = max(DefaultRetryMax, o.RetryMin)
	}
	if o.StopTimeout <= 0 {
		o.StopTimeout = DefaultStopTimeout
	}
	if o.TickEvery <= 0 {
		o.TickEvery = DefaultTickEvery
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	r := &Router{o: o}
	r.pool.New = func() any { return &Frame{} }
	empty := map[string][]*runner{}
	r.routes.Store(&empty)
	return r
}

// Audio routes one channel block to the outputs listing that channel.
func (r *Router) Audio(a engine.AudioBlock) {
	r.deliver(a.Channel, a)
}

// Wants reports whether an enabled output lists source (Demand).
func (r *Router) Wants(source string) bool {
	return len((*r.routes.Load())[source]) > 0
}

// deliver hands a block of source to its outputs. Mixers feed their stereo
// sum through Audio under "mix:<id>".
func (r *Router) deliver(source string, a engine.AudioBlock) {
	rs := (*r.routes.Load())[source]
	for _, rn := range rs {
		f := r.pool.Get().(*Frame)
		samples := append(f.Samples[:0], a.Samples...)
		*f = Frame{Source: source, Device: a.Device, Rate: a.Rate, Channels: max(a.Channels, 1), Samples: samples, Open: a.Open,
			First: a.First, Closed: a.Closed, Short: a.Short, At: a.At}
		select {
		case rn.q <- f:
		default:
			rn.dropped.Add(1)
			r.pool.Put(f)
		}
	}
}

func (r *Router) recycle(f *Frame) {
	if cap(f.Samples) > 1<<16 {
		return // an unusually large block: do not pin it in the pool
	}
	r.pool.Put(f)
}

// Apply makes outs the running outputs. An output whose configuration did not
// change keeps running untouched; a changed one is restarted; a removed one is
// stopped. Sources take effect atomically.
func (r *Router) Apply(outs []config.Output) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	old := make(map[string]*runner, len(r.runners))
	for _, rn := range r.runners {
		old[rn.cfg.ID] = rn
	}
	next := make([]*runner, 0, len(outs))
	for _, c := range outs {
		if rn, ok := old[c.ID]; ok && reflect.DeepEqual(rn.cfg, c) {
			next = append(next, rn)
			delete(old, c.ID)
			continue
		}
		next = append(next, r.newRunner(c))
	}
	r.runners = next
	r.publish()
	stale := make([]*runner, 0, len(old))
	for _, rn := range old {
		stale = append(stale, rn)
	}
	r.stopAll(stale)
}

// publish rebuilds the route table from the running set (caller holds mu).
func (r *Router) publish() {
	m := map[string][]*runner{}
	for _, rn := range r.runners {
		if rn.q == nil {
			continue // disabled or unsupported: routes nothing
		}
		for _, s := range rn.cfg.Sources {
			if !slices.Contains(m[s], rn) {
				m[s] = append(m[s], rn)
			}
		}
	}
	r.routes.Store(&m)
}

// Close stops every output (each bounded by StopTimeout).
func (r *Router) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	empty := map[string][]*runner{}
	r.routes.Store(&empty)
	r.stopAll(r.runners)
	r.runners = nil
	return nil
}

// Status returns every output's live status in configuration order.
func (r *Router) Status() []Status {
	r.mu.Lock()
	rs := slices.Clone(r.runners)
	r.mu.Unlock()
	out := make([]Status, 0, len(rs))
	for _, rn := range rs {
		out = append(out, rn.status())
	}
	return out
}

// stopAll stops runners in parallel and waits at most StopTimeout in total.
func (r *Router) stopAll(rs []*runner) {
	if len(rs) == 0 {
		return
	}
	deadline := time.NewTimer(r.o.StopTimeout)
	defer deadline.Stop()
	for _, rn := range rs {
		if rn.cancel != nil {
			rn.cancel()
		}
	}
	for _, rn := range rs {
		if rn.done == nil {
			continue
		}
		select {
		case <-rn.done:
		case <-deadline.C:
			r.o.Logf("airband output %s did not stop within %s; abandoned", rn.cfg.ID, r.o.StopTimeout)
			// The timer fired once: every later runner gets no extra wait.
			deadline.Reset(0)
		}
	}
}

// runner supervises one output on its own goroutine.
type runner struct {
	r      *Router
	cfg    config.Output
	q      chan *Frame // nil when not running (disabled/unsupported)
	cancel context.CancelFunc
	done   chan struct{}

	frames, dropped, errs, restarts atomic.Uint64

	mu      sync.Mutex
	state   string
	since   time.Time
	lastErr string
	out     Output
}

func (r *Router) newRunner(c config.Output) *runner {
	c.Sources = slices.Clone(c.Sources)
	rn := &runner{r: r, cfg: c, since: time.Now()}
	f := r.o.Factories[c.Type]
	switch {
	case !c.Enabled:
		rn.state = StateDisabled
		return rn
	case f == nil:
		rn.state = StateUnsupported
		rn.lastErr = fmt.Sprintf("output type %q is not available in this version", c.Type)
		return rn
	}
	ctx, cancel := context.WithCancel(context.Background())
	rn.q = make(chan *Frame, r.o.QueueFrames)
	rn.cancel = cancel
	rn.done = make(chan struct{})
	rn.state = StateStarting
	go rn.run(ctx, f)
	return rn
}

func (rn *runner) setState(state string, out Output, err error) {
	rn.mu.Lock()
	if rn.state != state {
		rn.since = time.Now()
	}
	rn.state = state
	rn.out = out
	if err != nil {
		rn.lastErr = err.Error()
	}
	rn.mu.Unlock()
}

func (rn *runner) status() Status {
	rn.mu.Lock()
	s := Status{ID: rn.cfg.ID, Type: rn.cfg.Type, Enabled: rn.cfg.Enabled, Sources: rn.cfg.Sources,
		State: rn.state, Since: rn.since, LastErr: rn.lastErr}
	out := rn.out
	rn.mu.Unlock()
	if out != nil {
		s.Detail = out.Status()
	}
	s.Frames, s.Dropped, s.Errors, s.Restarts = rn.frames.Load(), rn.dropped.Load(), rn.errs.Load(), rn.restarts.Load()
	return s
}

// run starts the output, serves it and restarts it with back-off after a
// failure, until ctx is cancelled. A panic in the output is a failure, not a
// crash of the receiver.
func (rn *runner) run(ctx context.Context, f Factory) {
	defer close(rn.done)
	o := rn.r.o
	backoff := o.RetryMin
	for ctx.Err() == nil {
		started := time.Now()
		out, err := rn.startOne(ctx, f)
		if err == nil {
			rn.setState(StateRunning, out, nil)
			err = rn.serve(ctx, out)
			if serr := safeStop(out); err == nil && serr != nil && ctx.Err() == nil {
				err = serr
			}
		}
		if err == nil || ctx.Err() != nil {
			rn.setState(StateStopped, out, nil)
			return
		}
		rn.errs.Add(1)
		o.Logf("airband output %s (%s): %v; restarting in %s", rn.cfg.ID, rn.cfg.Type, err, backoff)
		rn.setState(StateBackoff, out, err)
		if time.Since(started) > o.RetryMax {
			backoff = o.RetryMin // it ran fine for a while: start the ladder again
		}
		if !rn.drainFor(ctx, backoff) {
			rn.setState(StateStopped, out, nil)
			return
		}
		backoff = min(2*backoff, o.RetryMax)
		rn.restarts.Add(1)
	}
}

func (rn *runner) startOne(ctx context.Context, f Factory) (out Output, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	out, err = f(rn.cfg)
	if err != nil {
		return nil, err
	}
	if out == nil {
		return nil, errors.New("factory returned no output")
	}
	if err = out.Start(ctx); err != nil {
		safeStop(out)
		return nil, err
	}
	return out, nil
}

// serve feeds frames and ticks to out until ctx ends (nil) or Write fails.
func (rn *runner) serve(ctx context.Context, out Output) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	tick := time.NewTicker(rn.r.o.TickEvery)
	defer tick.Stop()
	ticker, _ := out.(Ticker)
	for {
		select {
		case <-ctx.Done():
			return nil
		case f := <-rn.q:
			werr := out.Write(f)
			rn.r.recycle(f)
			if werr != nil {
				return werr
			}
			rn.frames.Add(1)
		case now := <-tick.C:
			if ticker != nil {
				ticker.Tick(now)
			}
		}
	}
}

// drainFor waits d while discarding (and counting) the frames queued for the
// stopped output; false when ctx ended first.
func (rn *runner) drainFor(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		case f := <-rn.q:
			rn.dropped.Add(1)
			rn.r.recycle(f)
		}
	}
}

func safeStop(out Output) (err error) {
	if out == nil {
		return nil
	}
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic in Stop: %v", p)
		}
	}()
	return out.Stop()
}
