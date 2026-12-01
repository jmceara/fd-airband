package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"math/rand/v2"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-sdr/driver"
)

// carrier is an AM carrier at an absolute frequency, on during [from, to)
// of every period (stream seconds; period 0 = once).
type carrier struct {
	freqHz       int64
	amp          float64
	toneHz       float64
	from, to     float64
	periodS      float64
	alwaysOnline bool
}

func (c carrier) on(t float64) bool {
	if c.alwaysOnline {
		return true
	}
	if c.periodS > 0 {
		t = math.Mod(t, c.periodS)
	}
	return t >= c.from && t < c.to
}

// synthDev is a retunable test receiver producing cf32 blocks with the
// carriers that fall inside its band. It stops producing after maxSamples
// (and waits), so a lossless test sees every block processed.
type synthDev struct {
	id         string
	rate       int
	block      int
	noise      float64
	dc         complex128 // constant offset added to every sample (an RTL2832U's ADC)
	carriers   []carrier
	maxSamples int64
	fixedHz    int64 // > 0: a source that cannot retune (IQ file) centred here

	pool    *driver.Pool
	mu      sync.Mutex
	centre  int64
	retune  bool
	cancel  context.CancelFunc
	done    chan struct{}
	pushed  atomic.Int64
	closed  atomic.Bool
	setErrs atomic.Int32
}

func newSynth(id string, rate, block int, cs ...carrier) *synthDev {
	return &synthDev{id: id, rate: rate, block: block, noise: 0.01, carriers: cs,
		pool: driver.NewPool(block * 8), centre: 100_000_000}
}

func (d *synthDev) Info() driver.Info {
	return driver.Info{Driver: "synth", ID: d.id, Serial: d.id, Name: "synth"}
}
func (d *synthDev) Capabilities() driver.Capabilities {
	if d.fixedHz > 0 {
		return driver.Capabilities{SampleRates: []int{d.rate}, FreqMinHz: d.fixedHz, FreqMaxHz: d.fixedHz,
			Formats: []driver.Format{driver.FormatCF32}}
	}
	return driver.Capabilities{SampleRates: []int{d.rate}, FreqMinHz: 24e6, FreqMaxHz: 1.7e9,
		Formats: []driver.Format{driver.FormatCF32}, AutoGain: true}
}
func (d *synthDev) SetCenter(hz int64) error {
	d.mu.Lock()
	d.centre, d.retune = hz, true
	d.mu.Unlock()
	return nil
}
func (d *synthDev) SetSampleRate(r int) error {
	if r != d.rate {
		d.setErrs.Add(1)
		return driver.Unavailable("synth: one rate")
	}
	return nil
}
func (d *synthDev) SetGain(driver.GainSpec) error { return nil }
func (d *synthDev) SetPPM(int) error              { return nil }
func (d *synthDev) SetBiasTee(bool) error         { return nil }
func (d *synthDev) Start(ctx context.Context, sink driver.Sink) error {
	ctx, d.cancel = context.WithCancel(ctx)
	d.done = make(chan struct{})
	go d.run(ctx, sink)
	return nil
}
func (d *synthDev) Close() error {
	d.closed.Store(true)
	if d.cancel != nil {
		d.cancel()
		<-d.done
	}
	return nil
}

func (d *synthDev) run(ctx context.Context, sink driver.Sink) {
	defer close(d.done)
	rng := rand.New(rand.NewPCG(1, 2))
	var n int64
	var seq uint64
	for ctx.Err() == nil {
		if d.maxSamples > 0 && n >= d.maxSamples {
			<-ctx.Done()
			return
		}
		d.mu.Lock()
		centre, retuned := d.centre, d.retune
		d.retune = false
		d.mu.Unlock()
		b := d.pool.Get()
		b.Format, b.Seq, b.Center, b.Rate, b.Retuned = driver.FormatCF32, seq, centre, d.rate, retuned
		b.CaptureNs = 1_700_000_000_000_000_000 + n*int64(time.Second)/int64(d.rate)
		seq++
		for i := 0; i < d.block; i++ {
			t := float64(n+int64(i)) / float64(d.rate)
			re := rng.NormFloat64()*d.noise + real(d.dc)
			im := rng.NormFloat64()*d.noise + imag(d.dc)
			for _, c := range d.carriers {
				off := float64(c.freqHz - centre)
				if math.Abs(off) >= float64(d.rate)/2 || !c.on(t) {
					continue
				}
				env := c.amp * (1 + 0.5*math.Cos(2*math.Pi*c.toneHz*t))
				s, co := math.Sincos(2 * math.Pi * off * t)
				re += env * co
				im += env * s
			}
			binary.LittleEndian.PutUint32(b.Samples[8*i:], math.Float32bits(float32(re)))
			binary.LittleEndian.PutUint32(b.Samples[8*i+4:], math.Float32bits(float32(im)))
		}
		n += int64(d.block)
		d.pushed.Add(1)
		sink.Push(b)
	}
}

// ticker turns onBlock calls into a channel the tests wait on.
type ticker struct {
	c    chan struct{}
	last sync.Map // device → time.Duration
}

func newTicker() *ticker { return &ticker{c: make(chan struct{}, 1)} }

func (k *ticker) hook(dev string, at time.Duration) {
	k.last.Store(dev, at)
	select {
	case k.c <- struct{}{}:
	default:
	}
}

func (k *ticker) at(dev string) time.Duration {
	v, ok := k.last.Load(dev)
	if !ok {
		return 0
	}
	return v.(time.Duration)
}

// waitFor blocks until cond holds, re-checking after every processed block.
func (k *ticker) waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(60 * time.Second)
	for !cond() {
		select {
		case <-k.c:
		case <-deadline:
			t.Fatalf("timeout waiting for %s", what)
		}
	}
}

// checkGoroutines fails the test when goroutines started by it survive.
func checkGoroutines(t *testing.T) {
	t.Helper()
	before := runtime.NumGoroutine()
	t.Cleanup(func() {
		deadline := time.Now().Add(5 * time.Second)
		for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
			runtime.Gosched()
		}
		if n := runtime.NumGoroutine(); n > before {
			buf := make([]byte, 1<<16)
			t.Errorf("goroutine leak: %d before, %d after\n%s", before, n, buf[:runtime.Stack(buf, true)])
		}
	})
}

func synthOpener(devs ...*synthDev) Opener {
	return OpenerFunc(func(_ context.Context, d config.Device) (driver.Device, error) {
		for _, s := range devs {
			if s.id == d.ID {
				return s, nil
			}
		}
		return nil, driver.ErrNotFound
	})
}

func baseConfig(rate int, devIDs ...string) *config.Config {
	c := config.Default()
	for _, id := range devIDs {
		c.Devices = append(c.Devices, config.Device{ID: id, Driver: "synth", Enabled: true, SampleRate: rate, Gain: "auto"})
	}
	return c
}

func channel(id string, hz int64) config.Channel {
	return config.Channel{ID: id, Label: id, FreqHz: hz, Mode: "am", Enabled: true, Squelch: config.Squelch{Mode: "auto"}}
}

var errOpen = errors.New("open failed")

func numGoroutines() int { return runtime.NumGoroutine() }
