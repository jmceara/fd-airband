package engine

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

const divRate = 8000

var divT0 = time.Unix(1_700_000_000, 0)

// divRig drives a combiner with two branches, a and b, like two pipelines:
// chunks of different sizes, interleaved by time.
type divRig struct {
	t      *testing.T
	e      *Engine
	c      *combiner
	ev     <-chan Event
	blocks []AudioBlock
}

func newDivRig(t *testing.T, watch bool) *divRig {
	r := &divRig{t: t, e: &Engine{}}
	r.e.hub.init()
	r.e.emergency.Store(true)
	r.e.o.Audio = sinkFunc(func(a AudioBlock) {
		a.Samples = append([]float32(nil), a.Samples...)
		r.blocks = append(r.blocks, a)
	})
	r.ev, _ = r.e.Subscribe(4096)
	r.c = newCombiner(r.e, "twr", 121_500_000, watch, divRate, []string{"a", "b"})
	return r
}

// branchSig describes one branch over time: its audio sample n, its SNR and
// squelch at stream time t, and the length of a transmission closing at t.
type branchSig struct {
	dev     string
	chunk   int
	sample  func(n int64) float32
	snr     func(t float64) float64
	open    func(t float64) bool
	skip    func(t float64) bool // chunks not delivered (dropped blocks)
	n       int64
	wasOpen bool
	openAt  float64
}

// run feeds both branches up to stream second until.
func (r *divRig) run(until float64, bs ...*branchSig) {
	for {
		var next *branchSig
		for _, b := range bs {
			if next == nil || b.n < next.n {
				next = b
			}
		}
		t := float64(next.n) / divRate
		if t >= until {
			return
		}
		at := divT0.Add(time.Duration(t * float64(time.Second)))
		out := make([]float32, next.chunk)
		for i := range out {
			out[i] = next.sample(next.n + int64(i))
		}
		next.n += int64(next.chunk)
		te := float64(next.n) / divRate
		open := next.open(te)
		var closeDur time.Duration
		if open && !next.wasOpen {
			next.openAt = te
		}
		if !open && next.wasOpen {
			closeDur = time.Duration((te - next.openAt) * float64(time.Second))
		}
		next.wasOpen = open
		if next.skip != nil && next.skip(t) {
			continue
		}
		r.c.push(next.dev, out, at, open, next.snr(te), -40, closeDur)
	}
}

func (r *divRig) events() []Event {
	var out []Event
	for {
		select {
		case e := <-r.ev:
			out = append(out, e)
		default:
			return out
		}
	}
}

func between(lo, hi float64) func(float64) bool {
	return func(t float64) bool { return t >= lo && t < hi }
}

func tone(n int64) float32 { return float32(0.3 * math.Sin(2*math.Pi*700*float64(n)/divRate)) }

// The branch with the better SNR is heard, switching once when the other
// becomes better; the channel has one transmission: one open, one close, one
// emergency pair, one First and one Closed audio block.
func TestCombiner_BestSNRAndOneStream(t *testing.T) {
	r := newDivRig(t, true)
	on := between(0.2, 2.2)
	a := &branchSig{dev: "a", chunk: 128, sample: tone, open: on,
		snr: func(t float64) float64 { return map[bool]float64{true: 22, false: 9}[t < 1.2] }}
	b := &branchSig{dev: "b", chunk: 200, sample: tone, open: on,
		snr: func(t float64) float64 { return map[bool]float64{true: 9, false: 22}[t < 1.2] }}
	r.run(3, a, b)

	var firsts, closes int
	for _, blk := range r.blocks {
		ts := blk.At.Sub(divT0).Seconds()
		firsts += map[bool]int{true: 1}[blk.First]
		closes += map[bool]int{true: 1}[blk.Closed]
		if blk.Channel != "twr" || blk.Rate != divRate || len(blk.Samples) != divRate/50 {
			t.Fatalf("block %+v", blk)
		}
		switch {
		case ts > 0.3 && ts < 1.15 && blk.Device != "a":
			t.Fatalf("at %.2f s heard %q, want a", ts, blk.Device)
		case ts > 1.3 && ts < 2.1 && blk.Device != "b":
			t.Fatalf("at %.2f s heard %q, want b", ts, blk.Device)
		}
	}
	if firsts != 1 || closes != 1 {
		t.Fatalf("%d First and %d Closed blocks, want 1 and 1", firsts, closes)
	}
	kinds := map[EventKind]int{}
	for _, e := range r.events() {
		kinds[e.Kind]++
		if e.Kind == EventSquelch && !e.Open && (e.Duration < 1900*time.Millisecond || e.Short) {
			t.Errorf("close %+v", e)
		}
		// The branch that opens first is heard first and the one still open at the end is heard last, so a
		// switch may happen at the edges; in the middle there is exactly one, to b.
		if ts := e.Time.Sub(divT0).Seconds(); e.Kind == EventBranch && ts > 0.3 && ts < 2.1 {
			kinds[0]++
			if e.Device != "b" || ts < 1.15 || ts > 1.3 {
				t.Errorf("switch %+v", e)
			}
		}
	}
	if kinds[EventSquelch] != 2 || kinds[EventEmergency] != 2 || kinds[0] != 1 || kinds[EventBranch] > 4 {
		t.Fatalf("events %v", kinds)
	}
	if act, brs, tx, _ := r.c.metrics(); act == "" || len(brs) != 2 || tx != 1 {
		t.Errorf("metrics %q %+v %d", act, brs, tx)
	}
}

// Within the hysteresis the current branch stays, even when the other is a
// little better most of the time.
func TestCombiner_Hysteresis(t *testing.T) {
	r := newDivRig(t, false)
	on := between(0.1, 2)
	a := &branchSig{dev: "a", chunk: 160, sample: tone, open: on, snr: func(float64) float64 { return 15 }}
	b := &branchSig{dev: "b", chunk: 160, sample: tone, open: on,
		snr: func(t float64) float64 { return 15 + 1.5*math.Sin(2*math.Pi*3*t) + 0.4 }}
	r.run(2.5, a, b)
	for _, e := range r.events() {
		if e.Kind == EventBranch {
			t.Fatalf("switched within the hysteresis: %+v", e)
		}
		if e.Kind == EventEmergency {
			t.Fatalf("emergency event on a channel that is not a watch channel")
		}
	}
}

// A switch fades over 5 ms: between two branches at +0.5 and −0.5 no
// sample-to-sample step exceeds one crossfade step.
func TestCombiner_CrossfadeHasNoClick(t *testing.T) {
	r := newDivRig(t, false)
	on := between(0.1, 2)
	a := &branchSig{dev: "a", chunk: 160, sample: func(int64) float32 { return 0.5 }, open: on,
		snr: func(t float64) float64 { return map[bool]float64{true: 20, false: 5}[t < 1] }}
	b := &branchSig{dev: "b", chunk: 160, sample: func(int64) float32 { return -0.5 }, open: on,
		snr: func(t float64) float64 { return map[bool]float64{true: 5, false: 20}[t < 1] }}
	r.run(2.5, a, b)
	var prev float32 = 0.5
	var crossed bool
	limit := float32(1.0/float64(divRate*5/1000+1)) + 1e-4
	for _, blk := range r.blocks {
		ts := blk.At.Sub(divT0).Seconds()
		if ts < 0.15 || ts > 1.9 {
			continue
		}
		for _, v := range blk.Samples {
			if d := float32(math.Abs(float64(v - prev))); d > limit {
				t.Fatalf("step %.4f at %.3f s (limit %.4f)", d, ts, limit)
			}
			prev = v
		}
		crossed = crossed || blk.Samples[len(blk.Samples)-1] < 0
	}
	if !crossed {
		t.Fatal("never switched to b")
	}
}

// speech is a noise-like signal with a slow random envelope, so the
// correlation has one clear peak.
func speech(seed uint64, n int) []float32 {
	rng := rand.New(rand.NewPCG(seed, 7))
	out := make([]float32, n)
	env := 0.5
	for i := range out {
		if i%400 == 0 {
			env = 0.1 + 0.8*rng.Float64()
		}
		out[i] = float32(env * rng.NormFloat64() * 0.3)
	}
	return out
}

// A branch whose audio arrives 37 samples late (a longer USB path, a slower
// driver) is measured by the envelope correlation during a transmission and
// moved back while the channel is closed; capture time alone did not show it.
func TestCombiner_CorrelationAlignsBranches(t *testing.T) {
	r := newDivRig(t, false)
	const delay = 37
	sig := speech(1, 6*divRate)
	at := func(n int64) float32 {
		if n < 0 || n >= int64(len(sig)) {
			return 0
		}
		return sig[n]
	}
	on := func(t float64) bool { return (t >= 0.2 && t < 1.8) || (t >= 2.5 && t < 4) }
	a := &branchSig{dev: "a", chunk: 128, sample: at, open: on, snr: func(float64) float64 { return 20 }}
	b := &branchSig{dev: "b", chunk: 192, sample: func(n int64) float32 { return at(n - delay) }, open: on,
		snr: func(float64) float64 { return 18 }}
	var compared, differ int
	pa, pb := r.c.branch("a"), r.c.branch("b")
	r.c.onFrame = func() {
		if !pa.present || !pb.present || !pa.open || !pb.open {
			return
		}
		compared++
		for i := range pa.frame {
			if pa.frame[i] != pb.frame[i] {
				differ++
				return
			}
		}
	}
	r.run(2.3, a, b)
	if pb.lag != -delay {
		t.Fatalf("lag %d, want %d", pb.lag, -delay)
	}
	if pb.pending != 0 {
		t.Fatalf("shift %d still pending after the channel closed", pb.pending)
	}
	if differ == 0 {
		t.Fatal("the first transmission was aligned without correction: the test proves nothing")
	}
	// Second transmission: both branches carry the same samples in every frame.
	compared, differ = 0, 0
	r.run(4, a, b)
	if compared < 50 || differ != 0 {
		t.Fatalf("%d of %d frames differ after the correction", differ, compared)
	}
}

// Lost blocks on one branch (a capture-time jump) re-anchor it at once; the
// samples after the gap land where they belong.
func TestCombiner_GapReanchors(t *testing.T) {
	r := newDivRig(t, false)
	on := between(0.1, 1.5)
	a := &branchSig{dev: "a", chunk: 128, sample: tone, open: on, snr: func(float64) float64 { return 20 }}
	b := &branchSig{dev: "b", chunk: 128, sample: tone, open: on, snr: func(float64) float64 { return 10 },
		skip: between(0.5, 0.65)}
	r.run(1.2, a, b)
	r.c.mu.Lock()
	defer r.c.mu.Unlock()
	pa, pb := r.c.branch("a"), r.c.branch("b")
	if pa.end() != pb.end() || pb.start < r.c.pos-int64(r.c.frame) {
		t.Fatalf("after the gap a ends at %d, b at %d (read %d)", pa.end(), pb.end(), r.c.pos)
	}
}

// A branch that stops sending (a stalled dongle) delays the channel by the
// backlog at most; cutting every branch closes the open transmission once.
func TestCombiner_StalledBranchAndCut(t *testing.T) {
	r := newDivRig(t, false)
	on := between(0.1, 5)
	a := &branchSig{dev: "a", chunk: 128, sample: tone, open: on, snr: func(float64) float64 { return 20 }}
	b := &branchSig{dev: "b", chunk: 128, sample: tone, open: on, snr: func(float64) float64 { return 25 },
		skip: func(t float64) bool { return t >= 0.5 }}
	r.run(2, a, b)
	last := r.blocks[len(r.blocks)-1].At.Sub(divT0).Seconds()
	if last < 2-divBacklog.Seconds()-0.05 {
		t.Fatalf("output stopped at %.2f s with one branch stalled", last)
	}
	if got := r.blocks[len(r.blocks)-1].Device; got != "a" {
		t.Fatalf("heard %q after b stalled", got)
	}
	r.c.cut("a")
	r.c.cut("b")
	r.c.close()
	var closes, cut int
	for _, blk := range r.blocks {
		closes += map[bool]int{true: 1}[blk.Closed]
	}
	for _, e := range r.events() {
		if e.Kind == EventSquelch && !e.Open {
			cut += map[bool]int{true: 1}[e.Cut]
		}
	}
	if closes != 1 || cut != 1 {
		t.Fatalf("%d Closed blocks, %d cut events, want 1 and 1", closes, cut)
	}
}

// The combiner does not allocate per frame once its buffers have grown.
func TestCombiner_NoAllocations(t *testing.T) {
	e := &Engine{}
	e.hub.init()
	c := newCombiner(e, "twr", 118_000_000, false, divRate, []string{"a", "b"})
	chunk := make([]float32, 160)
	for i := range chunk {
		chunk[i] = tone(int64(i))
	}
	var n int64
	step := func() {
		at := divT0.Add(time.Duration(n) * time.Second / divRate)
		c.push("a", chunk, at, true, 20, -40, 0)
		c.push("b", chunk, at, true, 12, -40, 0)
		n += int64(len(chunk))
	}
	for range 200 {
		step()
	}
	if allocs := testing.AllocsPerRun(200, step); allocs > 0 {
		t.Fatalf("%.1f allocations per block", allocs)
	}
}

// Two dongles on the same channel, their antennas taking turns at the better
// signal: the plan gives the spare dongle the channel, the engine hears the
// better branch in each half of every transmission, and the channel still has
// one transmission per opening everywhere: squelch and emergency events, First
// and Closed audio blocks, IQ openings. The UI's state shows the branch heard.
func TestEngine_DiversityTwoDongles(t *testing.T) {
	checkGoroutines(t)
	const f = 121_500_000
	strong, weak := 0.1, 0.02
	d0 := newSynth("d0", testRate, 2048,
		carrier{freqHz: f, amp: strong, toneHz: 900, from: 1, to: 2, periodS: 4},
		carrier{freqHz: f, amp: weak, toneHz: 900, from: 2, to: 3, periodS: 4})
	d1 := newSynth("d1", testRate, 2048,
		carrier{freqHz: f, amp: weak, toneHz: 900, from: 1, to: 2, periodS: 4},
		carrier{freqHz: f, amp: strong, toneHz: 900, from: 2, to: 3, periodS: 4})
	var mu sync.Mutex
	var inAudio, inIQ atomic.Int32
	audio := map[string]int{} // First / Closed / "dev@half"
	var wrong []string
	iqFirst, overlap := 0, false
	t0 := time.Unix(0, 1_700_000_000_000_000_000)
	e, k := newEngine(t, Options{Opener: synthOpener(d0, d1), Lossless: true, QueueBlocks: 4,
		Audio: sinkFunc(func(a AudioBlock) {
			if inAudio.Add(1) > 1 {
				overlap = true
			}
			defer inAudio.Add(-1)
			if a.Channel != "emg" {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if a.First {
				audio["first"]++
			}
			if a.Closed {
				audio["closed"]++
			}
			s := math.Mod(a.At.Sub(t0).Seconds(), 4)
			switch {
			case s > 1.25 && s < 1.9 && a.Device != "d0", s > 2.25 && s < 2.9 && a.Device != "d1":
				wrong = append(wrong, fmt.Sprintf("%.2f:%s", a.At.Sub(t0).Seconds(), a.Device))
			}
		}),
		IQ: iqSinkFunc(func(b IQBlock) {
			if inIQ.Add(1) > 1 {
				overlap = true
			}
			defer inIQ.Add(-1)
			mu.Lock()
			defer mu.Unlock()
			if b.First {
				iqFirst++
			}
		})})
	ev, cancel := e.Subscribe(1024)
	defer cancel()
	cfg := baseConfig(testRate, "d0", "d1")
	ch := channel("emg", f)
	ch.Diversity = true
	cfg.Channels = []config.Channel{ch}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	if cp := e.Plan().Channels[0]; len(cp.Branches) != 2 {
		t.Fatalf("plan %+v: %s", cp, e.Plan().Summary)
	}
	kinds := map[EventKind]int{}
	opens := 0
	drain := func() {
		for {
			select {
			case x := <-ev:
				kinds[x.Kind]++
				if x.Kind == EventSquelch && x.Open {
					opens++
				}
				continue
			default:
			}
			return
		}
	}
	k.waitFor(t, "three transmissions", func() bool {
		drain()
		return kinds[EventSquelch] >= 6
	})
	m := e.Metrics()
	drain()
	mu.Lock()
	defer mu.Unlock()
	if overlap {
		t.Error("a sink was called concurrently for the channel")
	}
	if len(wrong) > 0 {
		t.Errorf("weaker branch heard: %v", wrong)
	}
	// Up to one transmission may be in flight between the event and the audio.
	if audio["first"] < 3 || audio["first"] > opens || audio["first"] < opens-1 || audio["closed"] < 2 {
		t.Errorf("%d First, %d Closed audio blocks for %d openings", audio["first"], audio["closed"], opens)
	}
	if iqFirst < opens-1 || iqFirst > opens {
		t.Errorf("%d IQ openings for %d openings", iqFirst, opens)
	}
	if kinds[EventEmergency] < kinds[EventSquelch]-1 || kinds[EventEmergency] > kinds[EventSquelch] {
		t.Errorf("events %v", kinds)
	}
	if kinds[EventBranch] < 2 {
		t.Errorf("%d branch switches", kinds[EventBranch])
	}
	c := m.Channels[0]
	if c.Branch == "" || len(c.Branches) != 2 || c.Transmissions < 2 {
		t.Errorf("channel metrics %+v", c)
	}
}
