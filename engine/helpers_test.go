package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/internal/siggen"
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
	// speech modulates the carrier with siggen.SpeechAt (80 %) instead of the tone; toneHz 0 and no speech is an
	// empty carrier.
	speech bool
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
	id    string
	rate  int
	block int
	noise float64
	// noiseStep multiplies the noise from stream second noiseStepAt on (0: never): new interference, a dead LNA.
	noiseStep, noiseStepAt float64
	dc                     complex128 // constant offset added to every sample (an RTL2832U's ADC)
	carriers               []carrier
	maxSamples             int64
	fixedHz                int64 // > 0: a source that cannot retune (IQ file) centred here
	// cu8: 8-bit blocks (an RTL-SDR) clipped at full scale, with a gain table: the noise and the carriers
	// scale with the gain set (0 dB = as configured).
	cu8   bool
	gains []float64
	// ppmCaps: the device takes a frequency correction; xtalPPM is its reference error, so a carrier at f
	// shows at f·(1 − (xtalPPM − correction)/1e6).
	ppmCaps bool
	xtalPPM float64
	gainLog []driver.GainSpec // under mu
	ppmLog  []int
	gainDB  float64
	ppmSet  int
	// blockDur: the last SetBlockDuration (blockSet: called at all), under mu.
	blockDur time.Duration
	blockSet bool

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
	if d.cu8 {
		return driver.Capabilities{SampleRates: []int{d.rate}, FreqMinHz: 24e6, FreqMaxHz: 1.7e9,
			Formats: []driver.Format{driver.FormatCU8}, AutoGain: true, GainsDB: d.gains, PPM: d.ppmCaps}
	}
	if d.fixedHz > 0 {
		return driver.Capabilities{SampleRates: []int{d.rate}, FreqMinHz: d.fixedHz, FreqMaxHz: d.fixedHz,
			Formats: []driver.Format{driver.FormatCF32}}
	}
	return driver.Capabilities{SampleRates: []int{d.rate}, FreqMinHz: 24e6, FreqMaxHz: 1.7e9,
		Formats: []driver.Format{driver.FormatCF32}, AutoGain: true, PPM: d.ppmCaps}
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
func (d *synthDev) SetGain(g driver.GainSpec) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gainLog = append(d.gainLog, g)
	if g.Mode == driver.GainDB {
		d.gainDB = g.DB
	}
	return nil
}
func (d *synthDev) SetPPM(v int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ppmLog = append(d.ppmLog, v)
	d.ppmSet = v
	return nil
}
func (d *synthDev) gainCalls() []driver.GainSpec {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.gainLog)
}
func (d *synthDev) ppmCalls() []int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.ppmLog)
}
func (d *synthDev) SetBiasTee(bool) error { return nil }

// SetBlockDuration records the block length asked for (driver.BlockSizer).
func (d *synthDev) SetBlockDuration(dur time.Duration) {
	d.mu.Lock()
	d.blockDur, d.blockSet = dur, true
	d.mu.Unlock()
}

func (d *synthDev) blockLength() (time.Duration, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.blockDur, d.blockSet
}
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
		scale := 1.0
		if d.cu8 {
			scale = math.Pow(10, d.gainDB/20)
		}
		xtal := 1 - (d.xtalPPM-float64(d.ppmSet))/1e6
		d.mu.Unlock()
		b := d.pool.Get()
		b.Format, b.Seq, b.Center, b.Rate, b.Retuned = driver.FormatCF32, seq, centre, d.rate, retuned
		if d.cu8 {
			b.Format = driver.FormatCU8
			b.Samples = b.Samples[:2*d.block]
		}
		b.CaptureNs = 1_700_000_000_000_000_000 + n*int64(time.Second)/int64(d.rate)
		seq++
		for i := 0; i < d.block; i++ {
			t := float64(n+int64(i)) / float64(d.rate)
			sigma := d.noise
			if d.noiseStep > 0 && t >= d.noiseStepAt {
				sigma *= d.noiseStep
			}
			re := rng.NormFloat64()*sigma + real(d.dc)
			im := rng.NormFloat64()*sigma + imag(d.dc)
			for _, c := range d.carriers {
				off := float64(c.freqHz)*xtal - float64(centre)
				if math.Abs(off) >= float64(d.rate)/2 || !c.on(t) {
					continue
				}
				env := c.amp * (1 + 0.5*math.Cos(2*math.Pi*c.toneHz*t))
				if c.speech {
					env = c.amp * (1 + 0.8*siggen.SpeechAt(t))
				}
				s, co := math.Sincos(2 * math.Pi * off * t)
				re += env * co
				im += env * s
			}
			if d.cu8 {
				b.Samples[2*i], b.Samples[2*i+1] = toCU8(re*scale), toCU8(im*scale)
				continue
			}
			binary.LittleEndian.PutUint32(b.Samples[8*i:], math.Float32bits(float32(re)))
			binary.LittleEndian.PutUint32(b.Samples[8*i+4:], math.Float32bits(float32(im)))
		}
		n += int64(d.block)
		d.pushed.Add(1)
		sink.Push(b)
	}
}

// toCU8 is an 8-bit ADC: full scale ±1, clipped.
func toCU8(v float64) byte {
	return byte(max(0, min(255, math.Round(127.5+127.5*v))))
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
	// Stream time runs far faster than wall time, but under -race it is several times slower: some conditions need
	// minutes of stream (the channel RF alarm), so the wall limit is generous. It only matters when a test fails.
	deadline := time.After(4 * time.Minute)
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
