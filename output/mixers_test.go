package output

import (
	"slices"
	"sync"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// fakeClock is a settable clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)} }
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *fakeClock) Add(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
	return c.t
}

// captureSink keeps copies of the blocks it receives; want filters Demand.
type captureSink struct {
	mu     sync.Mutex
	blocks []engine.AudioBlock
	want   func(string) bool
}

func (c *captureSink) Audio(a engine.AudioBlock) {
	a.Samples = slices.Clone(a.Samples)
	c.mu.Lock()
	c.blocks = append(c.blocks, a)
	c.mu.Unlock()
}

func (c *captureSink) Wants(s string) bool { return c.want == nil || c.want(s) }

func (c *captureSink) take() []engine.AudioBlock {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.blocks
	c.blocks = nil
	return b
}

func chBlock(ch string, open bool, v float32, n int) engine.AudioBlock {
	s := make([]float32, n)
	for i := range s {
		s[i] = v
	}
	return engine.AudioBlock{Channel: ch, Rate: 8000, Samples: s, Open: open}
}

func newTestMixers(t *testing.T, out engine.AudioSink, clk *fakeClock) *Mixers {
	t.Helper()
	m := NewMixers(MixersOptions{Out: out, Chunk: time.Hour, Latency: 100 * time.Millisecond, Hang: 50 * time.Millisecond,
		Now: clk.Now})
	t.Cleanup(m.Close)
	return m
}

var mixCfg = []config.Mixer{{ID: "sbsp", Inputs: []config.MixerInput{{Ch: "twr", Pan: -1}, {Ch: "gnd", Pan: 1}}}}

// A mixer emits its channels' sum as a stereo "mix:<id>" source on its
// clock, with each channel panned, and marks the transmission open, first
// and closed like a channel.
func TestMixers_StereoSumWithTransmissionFlags(t *testing.T) {
	clk := newFakeClock()
	sink := &captureSink{}
	m := newTestMixers(t, sink, clk)
	m.Apply(mixCfg, []config.Channel{{ID: "twr"}, {ID: "gnd"}})

	m.Audio(chBlock("twr", true, 0.5, 800)) // 100 ms of tower
	m.Audio(chBlock("gnd", false, 0.9, 800))
	m.Audio(chBlock("app", true, 0.9, 800)) // not in any mixer
	m.pump(clk.Add(200 * time.Millisecond)) // due: 100 ms (latency 100 ms)
	got := sink.take()
	if len(got) != 1 {
		t.Fatalf("blocks = %d, want 1", len(got))
	}
	b := got[0]
	if b.Channel != "mix:sbsp" || b.Channels != 2 || len(b.Samples) != 2*800 || !b.Open || !b.First || b.Closed {
		t.Fatalf("block = %+v (len %d)", b, len(b.Samples))
	}
	if b.Samples[0] != 0.5 || b.Samples[1] != 0 {
		t.Fatalf("frame 0 = (%v, %v): tower hard left, squelched ground silent", b.Samples[0], b.Samples[1])
	}

	// Silence beyond the hang closes the mix once.
	m.Audio(chBlock("twr", false, 0.5, 800))
	m.pump(clk.Add(100 * time.Millisecond))
	got = sink.take()
	if len(got) != 1 || got[0].Open || !got[0].Closed {
		t.Fatalf("after silence: %+v", got)
	}
	m.pump(clk.Add(100 * time.Millisecond))
	if got = sink.take(); len(got) != 1 || got[0].Open || got[0].Closed || got[0].First {
		t.Fatalf("idle mix: %+v", got)
	}
}

// Nobody consuming a mix (no output lists it, no listener): no mixing, no blocks.
func TestMixers_NoDemandNoWork(t *testing.T) {
	clk := newFakeClock()
	sink := &captureSink{want: func(string) bool { return false }}
	m := newTestMixers(t, sink, clk)
	m.Apply(mixCfg, nil)
	m.Audio(chBlock("twr", true, 0.5, 800))
	m.pump(clk.Add(200 * time.Millisecond))
	if got := sink.take(); len(got) != 0 {
		t.Fatalf("blocks without demand: %d", len(got))
	}
}

// Apply keeps an unchanged mixer's state, restarts a changed one and drops a
// removed one; a channel's priority flag is part of its mixer's identity.
func TestMixers_ApplyKeepsUnchanged(t *testing.T) {
	clk := newFakeClock()
	m := newTestMixers(t, &captureSink{}, clk)
	chs := []config.Channel{{ID: "twr"}, {ID: "gnd"}}
	m.Apply(mixCfg, chs)
	first := m.mixers[0]
	m.Apply(slices.Clone(mixCfg), chs)
	if m.mixers[0] != first {
		t.Fatal("an unchanged mixer was rebuilt")
	}
	m.Apply(mixCfg, []config.Channel{{ID: "twr", Priority: true}, {ID: "gnd"}})
	if m.mixers[0] == first {
		t.Fatal("a priority change did not rebuild the mixer")
	}
	m.Apply(nil, chs)
	if len(m.mixers) != 0 || len(*m.table.Load()) != 0 {
		t.Fatal("removed mixer still routed")
	}
}

// End to end through the real sinks: a mixer routed to an output arrives as
// stereo frames, and a live listener of "mix:<id>" gets its mono downmix.
func TestMixers_FeedRouterAndLiveHub(t *testing.T) {
	clk := newFakeClock()
	fs := newFakes(nil)
	r := newTestRouter(t, fs, RouterOptions{})
	r.Apply([]config.Output{out("o1", "fake", true, "mix:sbsp")})
	live := NewLiveHub("pcm16", 8)
	l := live.Listen()
	defer l.Close()
	l.Set([]string{"mix:sbsp"})
	m := newTestMixers(t, Tee{r, live}, clk)
	m.Apply(mixCfg, nil)

	m.Audio(chBlock("twr", true, 0.5, 800))
	m.pump(clk.Add(200 * time.Millisecond))
	waitUntil(t, "mix frame at the output", func() bool { return fs.get("o1") != nil && fs.get("o1").got()["mix:sbsp"] == 1 })
	o1 := fs.get("o1")
	o1.mu.Lock()
	s := o1.samples
	o1.mu.Unlock()
	if s != 1600 {
		t.Fatalf("output samples = %d, want 1600 (stereo)", s)
	}
	select {
	case f := <-l.C():
		if n := (len(f) - LiveHeaderLen) / 2; n != 800 {
			t.Fatalf("live frame samples = %d, want 800 (mono downmix)", n)
		}
		if v := int16(uint16(f[LiveHeaderLen]) | uint16(f[LiveHeaderLen+1])<<8); v < 8000 || v > 8400 {
			t.Fatalf("live sample = %d, want ≈ 0.25 full scale", v)
		}
	default:
		t.Fatal("no live frame for the mixer")
	}
}
