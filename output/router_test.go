package output

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// fakeOut records what it receives; mode selects a misbehaviour.
type fakeOut struct {
	id      string
	mode    string // "", "hang", "fail-write", "fail-start", "panic"
	release chan struct{}

	mu      sync.Mutex
	sources map[string]int
	samples int
	started atomic.Int32
	stopped atomic.Int32
}

func (f *fakeOut) Start(context.Context) error {
	f.started.Add(1)
	if f.mode == "fail-start" {
		return errors.New("start refused")
	}
	return nil
}

func (f *fakeOut) Write(fr *Frame) error {
	switch f.mode {
	case "hang":
		<-f.release
	case "fail-write":
		return errors.New("write failed")
	case "panic":
		panic("output bug")
	}
	f.mu.Lock()
	f.sources[fr.Source]++
	f.samples += len(fr.Samples)
	f.mu.Unlock()
	return nil
}

func (f *fakeOut) Stop() error    { f.stopped.Add(1); return nil }
func (f *fakeOut) Status() Detail { return Detail{Note: f.mode} }

func (f *fakeOut) got() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := map[string]int{}
	for k, v := range f.sources {
		m[k] = v
	}
	return m
}

// fakes is a "fake" output type whose instances are kept by id.
type fakes struct {
	mu      sync.Mutex
	byID    map[string]*fakeOut
	modes   map[string]string
	release chan struct{}
}

func newFakes(modes map[string]string) *fakes {
	return &fakes{byID: map[string]*fakeOut{}, modes: modes, release: make(chan struct{})}
}

func (fs *fakes) factory(c config.Output) (Output, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	f := &fakeOut{id: c.ID, mode: fs.modes[c.ID], release: fs.release, sources: map[string]int{}}
	fs.byID[c.ID] = f // the latest instance (a restart builds a new one)
	return f, nil
}

func (fs *fakes) get(id string) *fakeOut {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.byID[id]
}

func out(id, typ string, enabled bool, src ...string) config.Output {
	return config.Output{ID: id, Type: typ, Enabled: enabled, Sources: src}
}

func block(ch string, n int) engine.AudioBlock {
	return engine.AudioBlock{Channel: ch, Device: "d0", Rate: 8000, Samples: make([]float32, n), Open: true, At: time.Now()}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func statusOf(r *Router, id string) Status {
	for _, s := range r.Status() {
		if s.ID == id {
			return s
		}
	}
	return Status{}
}

func newTestRouter(t *testing.T, fs *fakes, o RouterOptions) *Router {
	t.Helper()
	o.Factories = map[string]Factory{"fake": fs.factory}
	if o.QueueFrames == 0 {
		o.QueueFrames = 1024
	}
	r := NewRouter(o)
	t.Cleanup(func() { r.Close() })
	return r
}

// Each output receives exactly the sources it lists; disabled and
// unsupported outputs receive nothing.
func TestRouter_RoutesOnlyListedSources(t *testing.T) {
	fs := newFakes(nil)
	r := newTestRouter(t, fs, RouterOptions{})
	r.Apply([]config.Output{
		out("a", "fake", true, "twr"),
		out("b", "fake", true, "twr", "app", "mix:sbsp"),
		out("c", "fake", false, "gnd"),
		out("d", "icecast", true, "gnd"),
	})
	for range 10 {
		r.Audio(block("twr", 160))
		r.Audio(block("app", 160))
		r.Audio(block("gnd", 160))
		r.Audio(block("emg", 160))
	}
	waitUntil(t, "a and b to receive", func() bool {
		return statusOf(r, "a").Frames == 10 && statusOf(r, "b").Frames == 20
	})
	if got := fs.get("a").got(); len(got) != 1 || got["twr"] != 10 {
		t.Errorf("a got %v, want only twr ×10", got)
	}
	if got := fs.get("b").got(); len(got) != 2 || got["twr"] != 10 || got["app"] != 10 {
		t.Errorf("b got %v, want twr ×10 and app ×10", got)
	}
	if fs.get("c") != nil {
		t.Error("disabled output c was built")
	}
	if s := statusOf(r, "c"); s.State != StateDisabled {
		t.Errorf("c state %q", s.State)
	}
	if s := statusOf(r, "d"); s.State != StateUnsupported || s.LastErr == "" {
		t.Errorf("d status %+v", s)
	}
	if s := statusOf(r, "a"); s.State != StateRunning || !slices.Equal(s.Sources, []string{"twr"}) {
		t.Errorf("a status %+v", s)
	}
}

// Changing an output's sources re-routes; an unchanged output is not
// restarted.
func TestRouter_ApplyReroutesAndKeepsUnchanged(t *testing.T) {
	fs := newFakes(nil)
	r := newTestRouter(t, fs, RouterOptions{})
	r.Apply([]config.Output{out("a", "fake", true, "twr"), out("b", "fake", true, "gnd")})
	waitUntil(t, "outputs to start", func() bool { return fs.get("a") != nil && fs.get("b") != nil })
	a0, b0 := fs.get("a"), fs.get("b")
	r.Apply([]config.Output{out("a", "fake", true, "app"), out("b", "fake", true, "gnd")})
	waitUntil(t, "a to restart", func() bool { return fs.get("a") != a0 && a0.stopped.Load() == 1 })
	if fs.get("b") != b0 || b0.stopped.Load() != 0 {
		t.Fatal("unchanged output b was restarted")
	}
	r.Audio(block("twr", 10))
	r.Audio(block("app", 10))
	r.Audio(block("gnd", 10))
	waitUntil(t, "frames", func() bool { return statusOf(r, "a").Frames == 1 && statusOf(r, "b").Frames == 1 })
	if got := fs.get("a").got(); got["app"] != 1 || got["twr"] != 0 {
		t.Errorf("a after re-route got %v", got)
	}
	r.Apply([]config.Output{out("b", "fake", true, "gnd")})
	if len(r.Status()) != 1 {
		t.Fatalf("removed output still listed: %+v", r.Status())
	}
	if a1 := fs.get("a"); a1.stopped.Load() != 1 {
		t.Error("removed output a not stopped")
	}
}

// One hung, one failing, one panicking output: the healthy one gets every
// frame, Audio never blocks, the failing ones restart with back-off, and
// Close returns although one output never comes back from Write.
func TestRouter_FailingOrHungOutputDoesNotStopOthers(t *testing.T) {
	fs := newFakes(map[string]string{"hang": "hang", "fail": "fail-write", "nostart": "fail-start", "boom": "panic"})
	r := newTestRouter(t, fs, RouterOptions{QueueFrames: 8, RetryMin: 5 * time.Millisecond, RetryMax: 20 * time.Millisecond,
		StopTimeout: 200 * time.Millisecond})
	defer close(fs.release)
	r.Apply([]config.Output{
		out("hang", "fake", true, "twr"),
		out("fail", "fake", true, "twr"),
		out("nostart", "fake", true, "twr"),
		out("boom", "fake", true, "twr"),
		out("good", "fake", true, "twr"),
	})
	const n = 400
	start := time.Now()
	for i := range n {
		r.Audio(block("twr", 160))
		// Pace to the healthy consumer (8-frame queue) so it loses nothing.
		waitUntil(t, "good to keep up", func() bool { return int(statusOf(r, "good").Frames) >= i+1-4 })
	}
	if el := time.Since(start); el > 4*time.Second {
		t.Fatalf("delivering %d blocks took %v: Audio blocked", n, el)
	}
	waitUntil(t, "good to drain", func() bool { return statusOf(r, "good").Frames == n })
	if s := statusOf(r, "good"); s.Dropped != 0 || s.Errors != 0 || s.State != StateRunning {
		t.Errorf("good %+v", s)
	}
	if s := statusOf(r, "hang"); s.Dropped < n-20 || s.State != StateRunning {
		t.Errorf("hang %+v: want almost every frame dropped while it hangs", s)
	}
	for _, id := range []string{"fail", "nostart", "boom"} {
		waitUntil(t, id+" to restart", func() bool { return statusOf(r, id).Restarts >= 2 })
		if s := statusOf(r, id); s.Errors < 2 || s.LastErr == "" {
			t.Errorf("%s %+v", id, s)
		}
	}
	t0 := time.Now()
	r.Close()
	if el := time.Since(t0); el > time.Second {
		t.Errorf("Close took %v with a hung output (StopTimeout 200 ms)", el)
	}
	r.Audio(block("twr", 160)) // after Close: routed nowhere, no panic
}
