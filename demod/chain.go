package demod

import (
	"math"

	"git.jonis.com.br/jmaurin/fd-airband/enhance"
	"git.jonis.com.br/jmaurin/fd-airband/squelch"
	"git.jonis.com.br/jmaurin/fd-sdr/dsp"
)

// Mode selects the demodulator.
type Mode uint8

const (
	// ModeAM is the envelope detector (default).
	ModeAM Mode = iota
	// ModeSyncAM is the PLL synchronous detector.
	ModeSyncAM
	// ModeNFM is the quadrature FM discriminator.
	ModeNFM
)

// Default chain parameters (voice-chain.md explains each).
const (
	DefaultBandwidthHz = 10000 // 25 kHz channels; 6000 for 8.33 kHz
	WideBandwidthHz    = 16000 // two carriers: ±8 kHz (filter replaced by a pure delay)
	DefaultMaxBlock    = 1024
	DefaultAGCTarget   = 0.17 // envelope level that puts a sine at −18 dBFS RMS
	AGCAttackS         = 0.005
	AGCDecayS          = 0.3
	AudioLowHz         = 300
	AudioHighHz        = 3000
	dcTauS             = 0.01
	channelTransition  = 1500
	channelAttenDB     = 50
)

// Config configures a Chain. Zero fields take the defaults.
type Config struct {
	InputRate float64 // channel rate, samples/s (e.g. 16000)
	AudioRate int     // 8000 or 16000; 0 = 16000
	Mode      Mode
	// BandwidthHz is the two-sided channel filter width; 0 = 10 kHz. The
	// chain filters the channel itself so the climax detector can see the
	// whole ±8 kHz the channelizer hands over.
	BandwidthHz float64
	// NoAutoWiden disables opening the filter when two carriers are found
	// (AM modes only: an FM tone's Bessel lines look like two carriers).
	NoAutoWiden bool
	// SyncAM tunes the synchronous detector (ModeSyncAM).
	SyncAM SyncAMConfig
	// NFMDeviationHz is the deviation mapped to full scale (ModeNFM).
	NFMDeviationHz float64
	// AGCTarget is the audio AGC target envelope level; 0 = DefaultAGCTarget.
	AGCTarget float32
	// MaxBlock bounds the samples processed per internal step (scratch size).
	MaxBlock int
	// Squelch configures the squelch; its Rate is set to InputRate.
	Squelch squelch.Config
	// Enhance selects the voice enhancements.
	Enhance Enhance
}

// Enhance selects the voice enhancements. The zero value is the design
// default: blanker off, notch auto, NR light, limiter on, EQ off, tail on.
type Enhance struct {
	Blanker   bool
	Notch     enhance.NotchMode  // zero = auto
	NR        enhance.NRStrength // zero = light
	NoLimiter bool
	EQ        bool
	NoTail    bool
}

type detector interface {
	Process(dst []float32, src []complex64) int
	Reset()
}

type resampler interface {
	Process(dst, src []complex64) (nOut, nIn int)
	OutputsFor(n int) int
	Reset()
	Skip(n int) int // phase only (idle path)
	Prime(hist []complex64)
	TapsPerBranch() int
}

// realResampler is a resampler that also runs on real samples (dsp.Rational):
// the audio is real, so carrying it as complex wastes half the work.
type realResampler interface {
	ProcessReal(dst, src []float32) (nOut, nIn int)
	PrimeReal(hist []float32)
}

// Chain is the per-channel voice path. It is not safe for concurrent use:
// one goroutine (the device pipeline) owns it.
type Chain struct {
	cfg      Config
	filter   *dsp.FIR
	wide     *dsp.FIR         // same length as filter, unit tap in the middle: equal delay
	blanker  *enhance.Blanker // nil when off
	carriers *CarrierDetector
	sq       *squelch.Squelch
	det      detector
	sync     *SyncAM
	dcA      float64
	dcMean   float64
	dcPrimed bool
	agc      *enhance.AGC
	band     *enhance.BandPass
	notch    *enhance.Notch
	nr       *enhance.NR
	eq       *enhance.Biquad  // nil when off
	limiter  *enhance.Limiter // nil when off
	tail     *enhance.Tail    // nil when off
	gateLine []float32        // delays the gate by the NR latency
	gatePos  int
	rs       resampler     // nil when the rates are equal
	rr       realResampler // rs on real samples, when it can
	pick     gatePicker

	iq    []complex64 // filtered IQ
	raw   []complex64 // blanked copy of the input
	audio []float32
	gate  []float32
	cx    []complex64 // real audio packed as complex for the resampler
	rsOut []complex64
	gOut  []float32 // gate at the audio rate

	// Idle path: after idleAfter audio samples with the gate shut, only the
	// carrier detector, the channel filter and the squelch run while the gate
	// stays shut; the demodulator, DC removal, resampler (its phase is moved
	// by Skip) and the stages after it (AGC, band-pass, notch, NR, EQ,
	// limiter, tail) are skipped: their output would be multiplied by a zero
	// gate anyway. The filtered channel samples are kept in ring; before the
	// first block whose gate opens they are run through the skipped stages
	// (output discarded), so their state matches the signal again — the
	// resampler's exactly (rewound, primed, replayed).
	idle      int // consecutive audio samples with the gate shut
	idleAfter int
	ring      []complex64 // the latest filtered channel samples while idle
	ringPos   int
	ringFill  int
	warmOut   []float32   // warm-up audio
	warmGate  []float32   // its gate (zeros)
	hist      []complex64 // the resampler's history, audio packed as complex
	histIQ    []complex64 // its channel samples when they wrap in ring
}

// idleHold is how long the gate must stay shut before the idle path starts,
// and idlePreroll how much recent audio warms the skipped stages on reopening.
// The hold costs the full chain for that long after every transmission, a
// busy channel's main cost on a small board; the warm-up replays the skipped
// samples up to the preroll, so a shorter hold only leaves the slow AGC
// memory of the last transmission: −89 dB at 0.5 s (TestChain_IdlePath…).
const (
	idleHold    = 0.5 // s
	idlePreroll = 1.0 // s
)

// NewChain builds a chain; it allocates every buffer it will use.
func NewChain(cfg Config) (*Chain, error) {
	if cfg.AudioRate == 0 {
		cfg.AudioRate = 16000
	}
	if cfg.BandwidthHz == 0 {
		cfg.BandwidthHz = DefaultBandwidthHz
	}
	if cfg.MaxBlock == 0 {
		cfg.MaxBlock = DefaultMaxBlock
	}
	if cfg.AGCTarget == 0 {
		cfg.AGCTarget = DefaultAGCTarget
	}
	in := cfg.InputRate
	if !(in >= 8000) || math.IsInf(in, 0) || (cfg.AudioRate != 8000 && cfg.AudioRate != 16000) ||
		cfg.MaxBlock < 64 || cfg.BandwidthHz < 2*AudioHighHz || cfg.Mode > ModeNFM {
		return nil, ErrInvalidParameter
	}
	c := &Chain{cfg: cfg}
	var err error
	if cfg.BandwidthHz/2+channelTransition < in/2 {
		taps, err := dsp.Lowpass(dsp.LowpassSpec{SampleRate: in, PassbandHz: cfg.BandwidthHz / 2,
			TransitionHz: channelTransition, AttenuationDB: channelAttenDB})
		if err != nil {
			return nil, err
		}
		if c.filter, err = dsp.NewFIR(taps); err != nil {
			return nil, err
		}
		// Opening the filter must not shift the audio in time, or the
		// switch clicks: the wide path is a pure delay of the same length.
		delta := make([]float32, len(taps))
		delta[len(taps)/2] = 1
		if c.wide, err = dsp.NewFIR(delta); err != nil {
			return nil, err
		}
	}
	if c.carriers, err = NewCarrierDetector(in); err != nil {
		return nil, err
	}
	sc := cfg.Squelch
	sc.Rate = in
	if c.sq, err = squelch.New(sc); err != nil {
		return nil, err
	}
	switch cfg.Mode {
	case ModeAM:
		c.det = Envelope{}
	case ModeSyncAM:
		if c.sync, err = NewSyncAM(in, cfg.SyncAM); err != nil {
			return nil, err
		}
		c.det = c.sync
	case ModeNFM:
		if c.det, err = NewNFM(in, cfg.NFMDeviationHz); err != nil {
			return nil, err
		}
	}
	c.dcA = 1 - math.Exp(-1/(dcTauS*in))
	// Everything after the demodulator runs at the audio rate (8 kHz by
	// default): the voice band ends at 3 kHz, so it halves the cost of the
	// enhancements at no loss.
	ar := float64(cfg.AudioRate)
	if c.agc, err = enhance.NewAGC(ar, cfg.AGCTarget, AGCAttackS, AGCDecayS, 1e-2, 1e3); err != nil {
		return nil, err
	}
	if c.band, err = enhance.NewBandPass(ar, AudioLowHz, AudioHighHz); err != nil {
		return nil, err
	}
	if err = c.newEnhance(in, ar, cfg.Enhance); err != nil {
		return nil, err
	}
	if c.rs, err = newResampler(in, ar); err != nil {
		return nil, err
	}
	c.rr, _ = c.rs.(realResampler)
	c.pick = gatePicker{step: in / ar}
	b := cfg.MaxBlock
	c.iq = make([]complex64, b)
	c.audio = make([]float32, b)
	c.gate = make([]float32, b)
	if c.blanker != nil {
		c.raw = make([]complex64, b)
	}
	nOut := int(math.Ceil(float64(b)*ar/in)) + 4
	if c.rs != nil && c.rr == nil {
		c.cx = make([]complex64, b)
		c.rsOut = make([]complex64, nOut)
	}
	c.gOut = make([]float32, max(nOut, b))
	pre := max(int(idlePreroll*ar), 2*c.Latency()) // audio samples of warm-up
	hist := 0
	if c.rs != nil {
		hist = c.rs.TapsPerBranch() + 1
	}
	c.hist = make([]complex64, hist)
	c.histIQ = make([]complex64, hist)
	c.ring = make([]complex64, int(math.Ceil(float64(pre)*in/ar))+hist)
	c.warmOut = make([]float32, nOut)
	c.warmGate = make([]float32, nOut)
	c.idleAfter = max(int(idleHold*ar), 2*c.Latency())
	return c, nil
}

func (c *Chain) newEnhance(in, ar float64, e Enhance) error {
	var err error
	if e.Blanker { // on IQ, at the channel rate
		if c.blanker, err = enhance.NewBlanker(in, 0, 0); err != nil {
			return err
		}
	}
	in = ar // the rest runs at the audio rate
	if c.notch, err = enhance.NewNotch(in, e.Notch); err != nil {
		return err
	}
	if c.nr, err = enhance.NewNR(in, e.NR); err != nil {
		return err
	}
	if e.EQ {
		if c.eq, err = enhance.NewPresenceEQ(in); err != nil {
			return err
		}
	}
	if !e.NoLimiter {
		if c.limiter, err = enhance.NewLimiter(in); err != nil {
			return err
		}
	}
	if !e.NoTail {
		if c.tail, err = enhance.NewTail(in, 0); err != nil {
			return err
		}
	}
	c.gateLine = make([]float32, c.nr.Latency())
	return nil
}

// Latency returns the delay from channel samples to audio, in input samples:
// channel filter, noise reduction and tail eliminator (the IIR band-pass and
// the resampler add a few samples more).
func (c *Chain) Latency() int {
	a := c.nr.Latency()
	if c.tail != nil {
		a += c.tail.Latency()
	}
	n := int(math.Round(float64(a) * c.pick.step))
	if c.filter != nil {
		n += (c.filter.Taps() - 1) / 2
	}
	return n
}

// gatePicker brings the squelch gate (one value per channel sample) to the
// audio rate by taking the gate at each output's input time. The gate ramps
// over ≥ 2 ms, so the resampler's group delay (< 1 ms) does not matter.
type gatePicker struct {
	step float64 // input samples per output
	pos  float64 // input time of the next output, relative to the call
}

func (p *gatePicker) run(dst, src []float32) {
	if p.step == 1 {
		copy(dst, src)
		return
	}
	last := len(src) - 1
	for j := range dst {
		i := int(p.pos)
		dst[j] = src[min(max(i, 0), last)]
		p.pos += p.step
	}
	p.pos = min(max(p.pos-float64(len(src)), -p.step), p.step)
}

// skip moves the picker as run would over k inputs and n outputs.
func (p *gatePicker) skip(k, n int) {
	if p.step == 1 {
		return
	}
	p.pos = min(max(p.pos+float64(n)*p.step-float64(k), -p.step), p.step)
}

// NotchActive reports whether the adaptive notch is removing a whistle.
func (c *Chain) NotchActive() bool { return c.notch.Active() }

// newResampler picks a rational resampler when the input rate is an integer
// with small factors, otherwise the arbitrary-ratio one; nil when equal.
func newResampler(in, out float64) (resampler, error) {
	if math.Abs(in-out) < 1e-9 {
		return nil, nil
	}
	if r := math.Round(in); math.Abs(in-r) < 1e-6 {
		if rs, err := dsp.NewRational(int(out), int(r), dsp.DefaultResamplerSpec); err == nil {
			return rs, nil
		}
	}
	return dsp.NewArbitrary(out/in, dsp.DefaultResamplerSpec)
}

// Config returns the configuration with defaults filled in.
func (c *Chain) Config() Config { return c.cfg }

// OutputsFor returns the exact number of audio samples n more channel samples produce.
func (c *Chain) OutputsFor(n int) int {
	if c.rs == nil {
		return n
	}
	return c.rs.OutputsFor(n)
}

// Wide reports whether the channel filter is open because two carriers were found.
func (c *Chain) Wide() bool {
	return !c.cfg.NoAutoWiden && c.cfg.Mode != ModeNFM && c.carriers.Wide()
}

// BandwidthHz returns the channel filter width in use.
func (c *Chain) BandwidthHz() float64 {
	if c.Wide() || c.filter == nil {
		return WideBandwidthHz
	}
	return c.cfg.BandwidthHz
}

// CarrierOffsetHz returns the offset tracked by the synchronous detector (0 otherwise).
func (c *Chain) CarrierOffsetHz() float64 {
	if c.sync == nil {
		return 0
	}
	return c.sync.OffsetHz()
}

// Squelch returns the channel's squelch (state, levels, events, Learn).
func (c *Chain) Squelch() *squelch.Squelch { return c.sq }

// Reset clears every stage.
func (c *Chain) Reset() {
	if c.filter != nil {
		c.filter.Reset()
		c.wide.Reset()
	}
	c.carriers.Reset()
	c.det.Reset()
	c.sq.Reset()
	c.dcMean, c.dcPrimed = 0, false
	c.agc.Reset()
	c.band.Reset()
	if c.blanker != nil {
		c.blanker.Reset()
	}
	c.notch.Reset()
	c.nr.Reset()
	if c.eq != nil {
		c.eq.Reset()
	}
	if c.limiter != nil {
		c.limiter.Reset()
	}
	if c.tail != nil {
		c.tail.Reset()
	}
	clear(c.gateLine)
	c.gatePos = 0
	c.pick.pos = 0
	if c.rs != nil {
		c.rs.Reset()
	}
	c.idle, c.ringPos, c.ringFill = 0, 0, 0
}

// Process runs iq (channel samples) through the chain and writes audio into
// out, which must hold OutputsFor(len(iq)) samples. It returns the samples
// written. The squelch uses minimum statistics only.
func (c *Chain) Process(out []float32, iq []complex64) int {
	return c.ProcessNoise(out, iq, 0)
}

// ProcessNoise is Process with the spectral noise estimate of the channel
// (squelch.NeighborNoise of the channelizer bins next to it, scaled to mean
// |x|² inside BandwidthHz at the channel rate; 0 = not available).
func (c *Chain) ProcessNoise(out []float32, iq []complex64, spectralNoise float32) int {
	n := 0
	for len(iq) > 0 {
		k := min(len(iq), c.cfg.MaxBlock)
		n += c.step(out[n:], iq[:k], spectralNoise)
		iq = iq[k:]
	}
	return n
}

func (c *Chain) step(out []float32, iq []complex64, spectralNoise float32) int {
	k := len(iq)
	if c.blanker != nil {
		r := c.raw[:k]
		copy(r, iq)
		c.blanker.Process(r)
		iq = r
	}
	if c.cfg.Mode != ModeNFM && !c.cfg.NoAutoWiden {
		c.carriers.Process(iq)
	}
	x := c.iq[:k]
	switch {
	case c.filter == nil:
		copy(x, iq)
	case c.Wide():
		c.wide.Process(x, iq)
	default:
		c.filter.Process(x, iq)
	}
	g := c.gate[:k]
	c.sq.Process(x, spectralNoise, g)
	shut := c.sq.Shut()
	if c.idle >= c.idleAfter {
		if shut {
			c.keep(x)
			n := k
			if c.rs != nil {
				n = c.rs.Skip(k)
			}
			c.pick.skip(k, n)
			clear(out[:n])
			c.idle += n
			return n
		}
		c.warm()
	}
	a := c.audio[:k]
	c.det.Process(a, x)
	c.removeDC(a)
	n := c.resample(out, a)
	a = out[:n]
	ga := c.gOut[:n]
	c.pick.run(ga, g)
	if shut {
		c.idle += n
	} else {
		c.idle = 0
	}
	c.post(a, ga)
	return n
}

// keep appends idle channel samples to the warm-up ring.
func (c *Chain) keep(x []complex64) {
	size := len(c.ring)
	if len(x) >= size {
		x = x[len(x)-size:]
	}
	k := copy(c.ring[c.ringPos:], x)
	copy(c.ring, x[k:])
	c.ringPos = (c.ringPos + len(x)) % size
	c.ringFill = min(c.ringFill+len(x), size)
}

// warm runs the kept channel samples through the skipped stages with a shut
// gate and leaves the idle path. The resampler is rewound over them, primed
// with their first samples and replays the rest, so it ends at its own phase
// with the history an uninterrupted run would have.
func (c *Chain) warm() {
	size := len(c.ring)
	pos := (c.ringPos - c.ringFill + size) % size
	left := c.ringFill
	if c.rs != nil && left > 0 {
		h := min(len(c.hist), left)
		x := c.warmIQ(pos, h)
		a := c.audio[:h]
		c.det.Process(a, x)
		c.removeDC(a)
		c.rs.Skip(-(left - h))
		if c.rr != nil {
			c.rr.PrimeReal(a)
		} else {
			hist := c.hist[:h]
			for i, v := range a {
				hist[i] = complex(v, 0)
			}
			c.rs.Prime(hist)
		}
		pos = (pos + h) % size
		left -= h
	}
	for left > 0 {
		k := min(left, c.cfg.MaxBlock, size-pos)
		x := c.ring[pos : pos+k]
		a := c.audio[:k]
		c.det.Process(a, x)
		c.removeDC(a)
		n := c.resample(c.warmOut, a)
		gz := c.warmGate[:n]
		clear(gz) // post delays the gate in place
		c.post(c.warmOut[:n], gz)
		pos = (pos + k) % size
		left -= k
	}
	c.idle, c.ringPos, c.ringFill = 0, 0, 0
}

// warmIQ returns n ≤ len(c.hist) ring samples from pos, contiguous (copied
// into c.histIQ when they wrap).
func (c *Chain) warmIQ(pos, n int) []complex64 {
	if pos+n <= len(c.ring) {
		return c.ring[pos : pos+n]
	}
	k := copy(c.histIQ, c.ring[pos:])
	copy(c.histIQ[k:n], c.ring)
	return c.histIQ[:n]
}

// post runs the stages after the resampler on audio a with gate ga.
func (c *Chain) post(a, ga []float32) {
	c.agc.Process(a)
	c.band.Process(a)
	c.notch.Process(a)
	c.nr.Process(a)
	if c.eq != nil {
		c.eq.Process(a)
	}
	if c.limiter != nil {
		c.limiter.Process(a)
	}
	c.delayGate(ga)
	if c.tail != nil {
		c.tail.Process(a, ga)
	} else {
		for i, v := range ga {
			a[i] *= v
		}
	}
}

// delayGate delays the squelch gate by the noise-reduction latency so it
// stays aligned with the audio.
func (c *Chain) delayGate(g []float32) {
	l := c.gateLine
	if len(l) == 0 {
		return
	}
	p := c.gatePos
	for i, v := range g {
		g[i], l[p] = l[p], v
		if p++; p == len(l) {
			p = 0
		}
	}
	c.gatePos = p
}

func (c *Chain) removeDC(a []float32) {
	m, al := c.dcMean, c.dcA
	if !c.dcPrimed {
		m, c.dcPrimed = float64(a[0]), true
	}
	for i, v := range a {
		m += al * (float64(v) - m)
		a[i] = float32(float64(v) - m)
	}
	c.dcMean = enhance.Flush(m)
}

func (c *Chain) resample(out []float32, a []float32) int {
	if c.rs == nil {
		return copy(out, a)
	}
	if c.rr != nil {
		n, _ := c.rr.ProcessReal(out, a)
		return n
	}
	cx := c.cx[:len(a)]
	for i, v := range a {
		cx[i] = complex(v, 0)
	}
	n, _ := c.rs.Process(c.rsOut, cx)
	for i, v := range c.rsOut[:n] {
		out[i] = real(v)
	}
	return n
}
