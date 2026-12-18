package engine

import (
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/demod"
	"github.com/jmceara/fd-airband/discover"
	"github.com/jmceara/fd-airband/enhance"
	"github.com/jmceara/fd-airband/planner"
	"github.com/jmceara/fd-airband/rfhealth"
	"github.com/jmceara/fd-airband/squelch"
	"github.com/jmceara/fd-airband/vad"
	"github.com/jmceara/fd-sdr/calib"
	"github.com/jmceara/fd-sdr/channelizer"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/remote"
	"github.com/jmceara/fd-sdr/dsp"
)

// Time constants of the IQ corrector: the offset follows gain changes within a fraction of a second (and
// is re-seeded after each retune); the gain/phase mismatch is a property of the front end and moves slowly.
const (
	iqDCTau        = 0.05 // s
	iqImbalanceTau = 1.0  // s
	// iqMomentShare: the corrector's statistics come from the first eighth of each block (10 ms of an 80 ms
	// block, ample for an offset and a covariance), the rest is converted without them: 0.23 % of a Pi 3B+
	// core at 2.048 MS/s.
	iqMomentShare = 8
)

// The voice chains of a dongle run on its pipeline goroutine; they move to the
// worker pool only while they cost more than parallelOn of real time (and back
// below parallelOff). Handing eight chains to the pool and waiting for them
// costs ~10 goroutine wake-ups per block, and on a Raspberry Pi the Go
// scheduler's futex and spinning cost more than the chains themselves.
const (
	parallelOn  = 0.5
	parallelOff = 0.25
)

// convChunk is the number of samples converted, corrected and channelized at a
// time: 16 KiB of complex64, so a block streams through the L1 cache once
// instead of being expanded fourfold in memory (a 64 KiB CU8 block is 256 KiB
// of complex64) and read back by each stage.
const convChunk = 2048

// ringItem is one block in the ring with the wall time it was pushed.
type ringItem struct {
	b  *driver.Block
	at int64 // Unix ns
}

// ender is the end-of-stream report of drivers and leases (Done + Err).
type ender interface {
	Done() <-chan struct{}
	Err() error
}

// chanState is one channel's voice chain inside a pipeline. It is touched by
// the pipeline goroutine, or by one worker while the pipeline waits for it.
type chanState struct {
	lv     levelStat // level of the open transmission (the side classifier reads its spread)
	id     string
	fp     string // config fingerprint: a changed channel gets a new chain
	freqHz int64
	watch  bool // an emergency watch channel (config.Channel.WatchOn)
	// div: the channel is received by several dongles and this chain is one branch; its audio, IQ and
	// squelch openings go to the combiner, which emits the channel's single stream (nil: this chain is it).
	div     *combiner
	chain   *demod.Chain
	bankCh  *channelizer.Channel
	iq      []complex64 // baseband of the current block
	out     []float32
	ev      []squelch.Event
	at      time.Time
	first   bool
	closed  bool // a close event in this block (delivered with the audio)
	short   bool
	covered bool
	skip    int // hops to drop (bank warm-up after a reset)
	warm    int // channel samples until the chain's filters are filled

	// drift tracking: the carrier of the open transmission, and the measurements left for the pipeline
	pp    calib.PulsePair
	ppSNR float64
	obs   []driftObs

	// vad judges each transmission (nil: the channel keeps every opening); rf follows its noise floor.
	vad *vad.Detector
	rf  *rfhealth.Trend

	transmissions uint64
	noVoice       uint64 // openings dropped for want of a voice
	audioSamples  uint64
}

// job is one chain run handed to the worker pool.
type job struct {
	p  *pipeline
	cs *chanState
}

func (e *Engine) worker() {
	defer e.wg.Done()
	for j := range e.jobs {
		j.p.runChain(j.cs)
		j.p.jobsWG.Done()
	}
}

// pipeline is one dongle: the driver pushes into ring, one goroutine converts,
// channelizes, runs the chains (fanned out to the worker pool) and drives the
// scan.
type pipeline struct {
	e    *Engine
	id   string
	dev  driver.Device
	rate int
	// fixedCentre is the centre of a source that cannot retune (IQ file):
	// windows are received around it as far as they fit.
	fixedCentre int64
	// spanHz is the band a remote receiver's stream shows (0: a local dongle, whose span is its rate);
	// link judges its network (nil for local dongles).
	spanHz int
	link   *linkWatch
	bank   *channelizer.Bank
	chRate float64
	// iq removes the DC offset and the I/Q imbalance before the channelizer and the spectrum;
	// nil for drivers that correct in hardware/driver (Airspy).
	iq *dsp.IQCorrector

	ring    chan ringItem
	assignC chan *assignment
	calC    chan *calRequest
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
	jobsWG  sync.WaitGroup

	// pipeline goroutine only
	started bool
	asg     *assignment
	devCfg  config.Device
	chains  map[string]*chanState
	active  []*chanState
	scanner *planner.Scanner
	window  int
	tuned   int64
	rt      retuneTrack // the retune being measured (pipeline goroutine only)
	guest   guestState
	// winCentre and scanning mirror tuned and "this device scans several windows" for readers on other
	// goroutines (Engine.Windows).
	winCentre atomic.Int64
	scanning  atomic.Bool
	mismatch  int
	samples   int64
	lastSeq   uint64
	haveSeq   bool
	cx        []complex64
	chainLoad float64 // EWMA of chain time ÷ block duration
	parallel  bool
	specDB    []float32
	scratch   []float32
	spec      specTap
	dueBuf    []*specWatch
	nextLevel time.Time

	// smart gain (nil: the tuner's AGC or a fixed gain) and frequency correction
	gc         *gainController
	gainBlocks int
	gainSettle int     // blocks still captured at the previous gain after a step (ring + one in the driver's hand)
	gainShift  float64 // dB of a step down still to hand to the squelches once gainSettle ran out
	gainMemoDB float64 // the stable gain last handed to the engine's memory (startGain, gainStep)
	cutWhy     string  // why open transmissions are being cut now, for the log ("" = not logged)
	notCU8     bool    // the stream is not 8-bit: smart gain does not apply
	drift      *calib.Drift
	driftEst   float64
	ppmOffset  int // added by drift tracking to the configured correction
	ppmApplied int // in force on the device
	cal        *calRun

	// active-frequency discovery and RF health (smart.go)
	lastAt     time.Time // capture time of the last block
	disc       *discover.Tracker
	discCentre int64 // the centre the tracker is placed on (0: none)
	smartNext  time.Time
	smartHops  uint64
	smartBins  []complex64        // the candidates' bands of the last hop (smartTick)
	discBands  []channelizer.Band // the candidates' bands, in the bank's order (smartTick)
	smartWarm  int
	rfCfg      rfhealth.Config
	rfWin      map[int64]*rfhealth.Trend // the dongle's floor, per tuned centre
	rfDev      RFState                   // the trend of the window tuned now

	m counters
}

// openPipeline opens and configures d and starts its processing goroutine;
// the stream starts with the first assignment.
func (e *Engine) openPipeline(d config.Device) (*pipeline, error) {
	dev, err := e.o.Opener.Open(e.ctx, d)
	if err != nil {
		return nil, err
	}
	rate := d.SampleRate
	if rate == 0 {
		rate = planner.DefaultSampleRate
	}
	caps := dev.Capabilities()
	isRemote := IsRemote(d)
	if err := dev.SetSampleRate(rate); err != nil {
		// A remote receiver with fixed stages (SpyServer decimation) streams the lightest stage that still
		// covers the rate asked for.
		alt := 0
		if isRemote {
			alt = remoteRate(caps.SampleRates, rate)
		}
		switch {
		case alt > 0 && alt != rate && dev.SetSampleRate(alt) == nil:
			rate = alt
		case len(caps.SampleRates) == 1:
			rate = caps.SampleRates[0] // a fixed-rate source (IQ file, single-rate device)
		default:
			dev.Close()
			return nil, fmt.Errorf("sample rate %d: %w", rate, err)
		}
	}
	p := &pipeline{e: e, id: d.ID, dev: dev, rate: rate, window: -1,
		ring: make(chan ringItem, e.o.QueueBlocks), assignC: make(chan *assignment, 1), calC: make(chan *calRequest, 1),
		stop: make(chan struct{}), done: make(chan struct{}), chains: map[string]*chanState{}}
	if caps.FreqMinHz > 0 && caps.FreqMinHz == caps.FreqMaxHz {
		p.fixedCentre = caps.FreqMinHz
	}
	p.m.caps = deviceCaps(dev, caps)
	p.m.capsSet = true
	if isRemote {
		// The planner sizes what a remote receiver takes by the band its stream shows.
		p.spanHz = remote.SpanHz(rate, caps)
		p.m.caps.Remote, p.m.caps.MaxSpanHz = true, p.spanHz
		id := d.ID
		p.link = newLinkWatch(func(st remote.LinkState) {
			e.logf("airband: device %s: the network carries %.1f of %.1f Mbit/s (%d blocks lost): slow link", id, st.GotMbps, st.NeedMbps, st.Lost)
		})
	}
	if d.Driver != "airspy" {
		if p.iq, err = dsp.NewIQCorrector(float64(rate), iqDCTau, iqImbalanceTau); err != nil {
			dev.Close()
			return nil, err
		}
	}
	p.applyDeviceSettings(d, true)
	if p.bank, err = channelizer.New(channelizer.DefaultConfig(float64(rate))); err != nil {
		dev.Close()
		return nil, err
	}
	p.bank.SetMomentShare(iqMomentShare)
	p.chRate = p.bank.Config().ChannelRate()
	p.m.queueCap = cap(p.ring)
	go p.run()
	return p, nil
}

// applyDeviceSettings sets gain, ppm and the antenna feed when they changed
// (errors are logged: a dongle that rejects a gain still receives).
func (p *pipeline) applyDeviceSettings(d config.Device, first bool) {
	old := p.devCfg
	p.devCfg = d
	if p.iq != nil {
		p.iq.SetEnabled(d.IQCorrectionOn())
	}
	if first || gainChanged(old, d) {
		if g, err := parseGain(d.Gain); err != nil {
			p.e.logf("airband: device %s: %v", p.id, err)
		} else {
			p.gc = nil
			if g.Mode == driver.GainAuto && d.SmartGainOn() && !p.notCU8 {
				if p.gc = p.startGain(); p.gc != nil {
					g = driver.GainSpec{Mode: driver.GainDB, DB: p.gc.gainDB()}
				}
			}
			if err := p.dev.SetGain(g); err != nil {
				p.e.logf("airband: device %s gain: %v", p.id, err)
			}
			p.rfRebase()
		}
	}
	if !first && old.BiasTee != d.BiasTee {
		p.rfRebase()
	}
	p.applyPPM(old, d, first)
	if (first && d.BiasTee) || (!first && old.BiasTee != d.BiasTee) {
		if err := p.dev.SetBiasTee(d.BiasTee); err != nil {
			p.e.logf("airband: device %s bias-tee: %v", p.id, err)
		}
	}
	p.readBackBiasTee()
}

// gainChanged reports whether the dongle's gain setting changed: another value
// ("auto" and "AUTO", "25.4" and "25.40" are the same) or the smart-gain switch.
// Any other change leaves the smart-gain controller and what it learned alone.
func gainChanged(old, d config.Device) bool {
	if old.SmartGainOn() != d.SmartGainOn() {
		return true
	}
	a, errA := parseGain(old.Gain)
	b, errB := parseGain(d.Gain)
	if errA != nil || errB != nil {
		return old.Gain != d.Gain
	}
	return a.Mode != b.Mode || a.DB != b.DB // parseGain sets only these
}

// applyPPM sets the frequency correction: the configured value plus what drift tracking added. A new
// configured value (a calibration) or the switch turned off starts the tracking over.
func (p *pipeline) applyPPM(old, d config.Device, first bool) {
	track := d.PPMTrackingOn() && p.m.caps.PPM
	if !first && (old.PPM != d.PPM || !track) {
		p.ppmOffset, p.drift, p.driftEst = 0, nil, 0
	}
	if track && p.drift == nil {
		p.drift = calib.NewDrift(calib.DriftConfig{})
	}
	if want := d.PPM + p.ppmOffset; want != p.ppmApplied {
		p.setPPM(want)
	}
}

// deviceCaps keeps what the UI shows. A lease (the device manager's reconnecting wrapper) says by itself
// whether the device behind it can be read back.
func deviceCaps(dev driver.Device, c driver.Capabilities) DeviceCaps {
	_, can := biasReader(dev)
	return DeviceCaps{BiasTee: c.BiasTee, BiasTeeLocked: c.BiasTeeLocked, BiasTeeRead: can, AutoGain: c.AutoGain,
		GainsDB: c.GainsDB, PPM: c.PPM, SampleRates: c.SampleRates}
}

// biasReader returns the device's antenna-feed read-back, when it has one.
func biasReader(dev driver.Device) (driver.BiasTeeReader, bool) {
	if c, ok := dev.(interface{ CanReadBiasTee() bool }); ok && !c.CanReadBiasTee() {
		return nil, false
	}
	r, ok := dev.(driver.BiasTeeReader)
	return r, ok
}

// readBackBiasTee asks the hardware for the antenna-feed state (drivers that can) so the UI shows the
// confirmed state, not the requested one. A failed read leaves the state unknown.
func (p *pipeline) readBackBiasTee() {
	r, ok := biasReader(p.dev)
	if !ok {
		return
	}
	on, err := r.BiasTee()
	p.m.mu.Lock()
	p.m.biasOn, p.m.biasKnown = on, err == nil
	p.m.mu.Unlock()
}

// Push is the driver.Sink: it never blocks (unless Options.Lossless).
func (p *pipeline) Push(b *driver.Block) {
	now := time.Now()
	it := ringItem{b: b, at: now.UnixNano()}
	if p.link != nil {
		p.link.observe(b, now, p.rate)
	}
	if p.e.o.Lossless {
		select {
		case p.ring <- it:
		case <-p.stop:
			b.Release()
		}
		return
	}
	select {
	case p.ring <- it:
	default:
		b.Release()
		p.m.dropped.Add(1)
	}
}

// assign hands a new share of the plan to the pipeline goroutine ("latest wins").
func (p *pipeline) assign(a *assignment) {
	for {
		select {
		case p.assignC <- a:
			return
		default:
		}
		select {
		case <-p.assignC:
		default:
		}
	}
}

// close stops the goroutine, then the device, and releases queued blocks.
func (p *pipeline) close() {
	p.once.Do(func() {
		close(p.stop)
		<-p.done
		p.dev.Close()
		for {
			select {
			case it := <-p.ring:
				it.b.Release()
			default:
				return
			}
		}
	})
}

func (p *pipeline) run() {
	defer close(p.done)
	defer p.leaveWindow(true)
	for {
		select {
		case <-p.stop:
			return
		case req := <-p.calC:
			select { // a pending assignment first: the capture needs the window it tunes
			case a := <-p.assignC:
				p.applyAssignment(a)
			default:
			}
			p.startCal(req)
		case a := <-p.assignC:
			p.applyAssignment(a)
		case it := <-p.ring:
			select { // a pending assignment first: it may retune
			case a := <-p.assignC:
				p.applyAssignment(a)
			default:
			}
			p.process(it)
		}
	}
}

// fixedBlock is the block length asked of a device that stays on one window:
// fewer, longer blocks cost fewer callbacks, hand-offs and scheduler wake-ups
// (about 2 % of a Pi 3 core at 2.048 MS/s against 32 ms blocks). It is what
// rtl_airband reads too (320 000 bytes).
const fixedBlock = 80 * time.Millisecond

// streamBlock is the block length a stream starting with assignment a asks
// for: fixedBlock on one window, the driver's default (0) when scanning — the
// scanner steps once per block and the block spanning a retune is dropped.
// The length is chosen when the stream starts: a plan that turns a fixed
// device into a scanning one later keeps the long blocks.
func streamBlock(a *assignment) time.Duration {
	if a != nil && len(a.order) > 1 {
		return 0
	}
	return fixedBlock
}

// startStream starts the device once the first window is tuned.
func (p *pipeline) startStream() {
	if p.started {
		return
	}
	if bs, ok := p.dev.(driver.BlockSizer); ok {
		bs.SetBlockDuration(streamBlock(p.asg))
	}
	if err := p.dev.Start(p.e.ctx, p); err != nil {
		p.e.logf("airband: device %s start: %v", p.id, err)
		p.e.bg.Add(1)
		go func() { defer p.e.bg.Done(); p.e.deviceEnded(p, err) }()
		return
	}
	p.started = true
	if en, ok := p.dev.(ender); ok {
		if done := en.Done(); done != nil {
			p.e.bg.Add(1)
			go func() {
				defer p.e.bg.Done()
				select {
				case <-done:
				case <-p.stop:
					return
				}
				select {
				case <-p.stop:
					return
				default:
				}
				p.e.deviceEnded(p, en.Err())
			}()
		}
	}
}

// streamTime is the stream time received. The seconds are split from the remainder before scaling: samples*1e9
// overflows int64 after 9.22e9 samples (75 minutes at 2.048 Msps), which turned the time negative - the CPU load
// read 0 and a scanner measuring its dwell against it stood still for hours.
func (p *pipeline) streamTime() time.Duration {
	rate := int64(p.rate)
	sec, rem := p.samples/rate, p.samples%rate
	return time.Duration(sec)*time.Second + time.Duration(rem*int64(time.Second)/rate)
}

// process handles one block: settle/mismatch discard, convert, channelize,
// chains, spectrum and level leases, scan step.
func (p *pipeline) process(it ringItem) {
	b := it.b
	n := b.Len()
	if p.haveSeq && b.Seq > p.lastSeq+1 {
		p.m.gaps.Add(b.Seq - p.lastSeq - 1)
	}
	p.lastSeq, p.haveSeq = b.Seq, true
	p.m.blocks.Add(1)
	p.samples += int64(n)
	at := time.Now()
	if b.CaptureNs != 0 {
		at = time.Unix(0, b.CaptureNs)
	}

	if p.e.o.Share != nil && (p.guest.cur != nil || p.guest.plan.Load() != nil) {
		bi := blockInfo{block: b, retuned: b.Retuned, centre: b.Center, duration: time.Duration(n) * time.Second / time.Duration(max(p.rate, 1))}
		if p.guestStep(bi) {
			b.Release()
			p.blockDone()
			return
		}
	}

	discard := len(p.active) == 0
	if !discard && p.fixedCentre == 0 && b.Center != 0 && b.Center != p.tuned {
		// Still from the previous window. A driver that reports a slightly
		// different centre must not stall the pipeline: adopt it after a while.
		p.mismatch++
		if p.mismatch <= cap(p.ring)+8 {
			discard = true
		} else {
			p.e.logf("airband: device %s reports %d Hz for %d Hz, adopting it", p.id, b.Center, p.tuned)
			p.tuned = b.Center
			p.winCentre.Store(b.Center)
		}
	} else if !discard && b.Retuned {
		discard = true // settling samples after a retune
	}
	if !discard {
		p.mismatch = 0
		if p.rt.pending {
			p.rt.pending, p.rt.waitSq = false, true
			p.rt.validAt = time.Now()
			p.rt.firstDur = p.rt.validAt.Sub(p.rt.setEnd)
		}
	}
	p.lastAt = at
	if discard {
		if b.Retuned && p.iq != nil {
			p.iq.RetuneDC() // the offset moves with the tuning: re-seed it from the first kept block
		}
		if p.rt.pending {
			p.rt.staleBlocks++
			p.rt.staleDur += time.Duration(n) * time.Second / time.Duration(max(p.rate, 1))
		}
		b.Release()
		p.m.discarded.Add(1)
		p.scanStep(false, false, true)
		p.blockDone()
		return
	}

	for _, cs := range p.active {
		cs.iq = cs.iq[:0]
		cs.at = at
	}
	if hub := p.e.o.Share; hub != nil {
		hub.Publish(p.id, b)
	}
	p.gainStats(b)
	if cap(p.cx) < convChunk {
		p.cx = make([]complex64, convChunk)
	}
	watched := p.e.hub.specN.Load() > 0
	if !watched {
		p.spec.reset()
	}
	bps := max(b.Format.BytesPerSample(), 1)
	var conv, chz time.Duration
	// Nothing reads the converted block but the bank: an RTL-SDR block goes
	// from bytes straight into the bank's layout, the I/Q correction folded
	// into the conversion (its time counts as channelize).
	k, direct := p.cu8Direct(b.Format, watched)
	if direct {
		ta := time.Now()
		p.iq.ObserveCU8(p.bank.ProcessCU8(b.Samples[:n*bps], k), n)
		chz = time.Since(ta)
	}
	for off := 0; !direct && off < n; off += convChunk {
		ta := time.Now()
		cx := p.cx[:min(convChunk, n-off)]
		if p.iq != nil && b.Format == driver.FormatCU8 {
			p.iq.ProcessCU8(cx, b.Samples[off*bps:]) // converts and corrects in one pass
		} else {
			dsp.Convert(cx, b.Format, b.Samples[off*bps:])
			if p.iq != nil {
				p.iq.Process(cx, cx) // disabled: measures only, samples untouched
			}
		}
		if watched {
			p.spec.push(cx, p.rate, p.e.o.Profile.spectrumBinHz())
		}
		if p.cal != nil {
			p.feedCal(cx)
		}
		tb := time.Now()
		p.bank.Process(cx)
		conv += tb.Sub(ta)
		chz += time.Since(tb)
	}
	b.Release()
	t2 := time.Now()
	p.runChains()
	t3 := time.Now()
	p.retuneMeasuring(t3)
	p.adaptParallel(t3.Sub(t2), n)
	if p.e.hub.specN.Load() > 0 {
		p.spectrum(t3)
	}
	if p.e.hub.levelN.Load() > 0 && !t3.Before(p.nextLevel) {
		p.nextLevel = t3.Add(levelInterval)
		p.publishLevels(t3)
	}
	open := false
	for _, cs := range p.active {
		if cs.chain.Squelch().Open() {
			open = true
			break
		}
	}
	p.guest.voiceOpen = open
	if p.drift != nil {
		p.followDrift(at)
	}
	if p.gc != nil {
		p.gainStep(open, at)
	}
	p.smartTick(at)
	p.m.record(p, conv, chz, t3.Sub(t2), time.Duration(time.Now().UnixNano()-it.at))
	measured, carrier := p.probeVerdict()
	p.scanStep(open, measured, carrier)
	p.blockDone()
}

// cu8Direct reports whether a block of format f can be converted by the bank
// itself (Bank.ProcessCU8), and with which map: RTL-SDR bytes, an enabled and
// seeded I/Q corrector, no spectrum watcher and no calibration reading the
// converted samples.
func (p *pipeline) cu8Direct(f driver.Format, watched bool) ([5]float32, bool) {
	if f != driver.FormatCU8 || p.iq == nil || watched || p.cal != nil {
		return [5]float32{}, false
	}
	return p.iq.CU8Map()
}

func (p *pipeline) blockDone() {
	if h := p.e.o.onBlock; h != nil {
		h(p.id, p.streamTime())
	}
}

// adaptParallel follows the chains' share of real time and decides whether
// the next blocks use the worker pool (hysteresis between parallelOff and
// parallelOn).
func (p *pipeline) adaptParallel(chains time.Duration, samples int) {
	if samples <= 0 || p.rate <= 0 {
		return
	}
	load := chains.Seconds() * float64(p.rate) / float64(samples)
	p.chainLoad += (load - p.chainLoad) / 16
	switch {
	case !p.parallel && p.chainLoad > parallelOn:
		p.parallel = true
	case p.parallel && p.chainLoad < parallelOff:
		p.parallel = false
	}
}

// runChains runs every active channel that got samples: on the pipeline
// goroutine, or on the worker pool while the chains are heavy (adaptParallel).
func (p *pipeline) runChains() {
	ready := 0
	for _, cs := range p.active {
		if len(cs.iq) > 0 {
			ready++
		}
	}
	if ready == 0 {
		return
	}
	if ready == 1 || p.e.o.Workers == 1 || !p.parallel {
		for _, cs := range p.active {
			if len(cs.iq) > 0 {
				p.runChain(cs)
			}
		}
		return
	}
	p.jobsWG.Add(ready)
	for _, cs := range p.active {
		if len(cs.iq) > 0 {
			p.e.jobs <- job{p: p, cs: cs}
		}
	}
	p.jobsWG.Wait()
}

// runChain demodulates one channel's block and delivers events and audio.
func (p *pipeline) runChain(cs *chanState) {
	need := cs.chain.OutputsFor(len(cs.iq))
	if cap(cs.out) < need {
		cs.out = make([]float32, need+64)
	}
	k := cs.chain.Process(cs.out[:need], cs.iq)
	sq := cs.chain.Squelch()
	if cs.warm > 0 {
		// A new chain starts with empty filters: the first milliseconds have
		// too little power and would anchor the minimum-statistics noise
		// floor several dB low for its whole 3 s window, so the squelch
		// would not close on noise. Start the squelch once they are full.
		if cs.warm -= len(cs.iq); cs.warm <= 0 {
			sq.Reset()
		}
	}
	cs.ev = sq.Events(cs.ev[:0])
	if cs.div != nil {
		p.branchChain(cs, k)
		return
	}
	if cs.vad != nil {
		cs.vad.Feed(cs.out[:k]) // ignored until an opening starts it
	}
	for _, ev := range cs.ev {
		p.squelchEvent(cs, ev)
	}
	if sq.Open() {
		cs.lv.add(float64(sq.LevelDBFS()))
	}
	if p.drift != nil {
		p.trackCarrier(cs, sq.Open(), sq.SNRDB())
	}
	if s := p.e.o.IQ; s != nil {
		s.IQ(IQBlock{Channel: cs.id, Device: p.id, FreqHz: cs.freqHz, Rate: p.chRate, Samples: cs.iq, At: cs.at,
			Open: sq.Open(), First: cs.first})
	}
	cs.audioSamples += uint64(k)
	if s := p.e.o.Audio; s != nil && (k > 0 || cs.closed) {
		s.Audio(AudioBlock{Channel: cs.id, Device: p.id, Samples: cs.out[:k], Rate: cs.chain.Config().AudioRate,
			Open: sq.Open(), First: cs.first, Closed: cs.closed, Short: cs.short, At: cs.at})
	}
	cs.first, cs.closed, cs.short = false, false, false
}

func (p *pipeline) squelchEvent(cs *chanState, ev squelch.Event) {
	sq := cs.chain.Squelch()
	out := Event{Device: p.id, Channel: cs.id, Time: cs.at, StreamAt: ev.At, LevelDB: sq.LevelDBFS(), SNRDB: sq.SNRDB()}
	switch ev.Kind {
	case squelch.EventOpen:
		out.Kind, out.Open = EventSquelch, true
		cs.lv.reset()
		cs.first = true
		if cs.vad != nil {
			cs.vad.Start()
		}
	case squelch.EventClose:
		out.Kind, out.Duration, out.Short = EventSquelch, ev.Duration, ev.Short
		out.LevelStdDB = cs.lv.std()
		if cs.vad != nil && !cs.vad.Stop() && !ev.Short {
			// No voice in it: not recorded, not logged (an emergency watch channel never has a detector).
			out.Short, out.NoVoice = true, true
			cs.noVoice++
		}
		cs.closed, cs.short = true, out.Short
		if !out.Short {
			cs.transmissions++
		}
	case squelch.EventStuckRaised, squelch.EventStuckCleared:
		out.Kind, out.ValueDB = EventStuck, ev.ValueDB
	default:
		return // tuned/learned: visible in the channel metrics
	}
	p.e.hub.publish(out)
	if out.Kind == EventSquelch && cs.watch && p.e.emergency.Load() {
		out.Kind, out.FreqHz = EventEmergency, cs.freqHz
		p.e.hub.publish(out)
	}
}

// chainConfig maps a configured channel to its voice chain.
func chainConfig(c config.Channel, inRate float64, audioRate int) (demod.Config, error) {
	cfg := demod.Config{InputRate: inRate, AudioRate: audioRate, Mode: demod.ModeAM}
	switch c.Mode {
	case "", "am":
	case "nfm":
		cfg.Mode = demod.ModeNFM
	default:
		return cfg, fmt.Errorf("channel %s: mode %q", c.ID, c.Mode)
	}
	if c.Spacing == "8.33k" {
		cfg.BandwidthHz = 6000
	}
	m, ok := squelch.ParseMode(c.Squelch.Mode)
	if !ok {
		return cfg, fmt.Errorf("channel %s: squelch mode %q", c.ID, c.Squelch.Mode)
	}
	cfg.Squelch.Mode = m
	if v := c.Squelch.LevelDB; v != nil {
		switch m {
		case squelch.Level:
			cfg.Squelch.LevelDB = *v
		case squelch.SNR:
			cfg.Squelch.SNROpenDB = *v
		}
	}
	if a := c.Advanced; a != nil {
		if a.BandwidthHz != nil && *a.BandwidthHz > 0 {
			cfg.BandwidthHz = float64(*a.BandwidthHz)
		}
		if a.SyncAM != nil && *a.SyncAM && cfg.Mode == demod.ModeAM {
			cfg.Mode = demod.ModeSyncAM
		}
		if a.Notch != "" {
			if cfg.Enhance.Notch, ok = enhance.ParseNotch(a.Notch); !ok {
				return cfg, fmt.Errorf("channel %s: notch %q", c.ID, a.Notch)
			}
		}
		if a.NR != "" {
			if cfg.Enhance.NR, ok = enhance.ParseNR(a.NR); !ok {
				return cfg, fmt.Errorf("channel %s: nr %q", c.ID, a.NR)
			}
		}
		cfg.Enhance.Blanker = a.NB != nil && *a.NB
		cfg.Enhance.NoLimiter = a.Limiter != nil && !*a.Limiter
		cfg.Enhance.EQ = a.EQ != nil && *a.EQ
	}
	return cfg, nil
}

// counters are written by the pipeline goroutine and read by Metrics.
type counters struct {
	blocks, dropped, gaps, discarded, retunes, specFrames atomic.Uint64
	retune                                                retuneLog
	queueCap                                              int

	mu         sync.Mutex
	convert    time.Duration
	channelize time.Duration
	chains     time.Duration
	latAvg     float64 // EWMA, seconds
	latMax     time.Duration
	caps       DeviceCaps // set once at open
	capsSet    bool
	biasOn     bool // read back from the hardware
	biasKnown  bool
	iq         *IQMetrics // nil when the pipeline has no corrector
	gain       GainMetrics
	ppm        PPMMetrics
	ppmSet     bool
	rf         *RFState
	streamNs   time.Duration
	centre     int64
	window     int
	mode       string
	channels   map[string]ChannelMetrics
}

// record stores the per-block timings and the channel levels.
func (m *counters) record(p *pipeline, conv, chz, chains, lat time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.convert += conv
	m.channelize += chz
	m.chains += chains
	if m.latAvg == 0 {
		m.latAvg = lat.Seconds()
	} else {
		m.latAvg += (lat.Seconds() - m.latAvg) / 64
	}
	m.latMax = max(m.latMax, lat)
	m.streamNs = p.streamTime()
	if c := p.iq; c != nil {
		if m.iq == nil {
			m.iq = &IQMetrics{}
		}
		i, q := c.DC()
		g, ph := c.Imbalance()
		*m.iq = IQMetrics{On: c.Enabled(), DCDBFS: 20 * math.Log10(max(math.Hypot(i, q), 1e-10)), GainRatio: g, PhaseDeg: ph}
	}
	m.gain = p.gainMetrics()
	m.ppm, m.ppmSet = p.ppmMetrics()
	m.rf = nil
	if p.smartRF() {
		m.rf = p.rfMetrics()
	}
	p.snapshotChannelsLocked()
}

func (p *pipeline) snapshotChannelsLocked() {
	m := &p.m
	if m.channels == nil {
		m.channels = map[string]ChannelMetrics{}
	}
	m.centre, m.window = p.tuned, p.window
	if p.asg != nil {
		m.mode = p.asg.mode
	}
	for _, cs := range p.active {
		sq := cs.chain.Squelch()
		cm := ChannelMetrics{ID: cs.id, Device: p.id, Live: true, Open: sq.Open(),
			LevelDB: sq.LevelDBFS(), SNRDB: sq.SNRDB(), NoiseDB: sq.NoiseDBFS(), ThresholdDB: sq.ThresholdDB(),
			Transmissions: cs.transmissions, NoVoice: cs.noVoice, AudioSamples: cs.audioSamples, Covered: true,
			VAD: cs.vad != nil}
		if cs.rf != nil && p.smartRF() {
			if st := cs.rf.State(); st != (RFState{}) {
				cm.RF = &st
			}
		}
		m.channels[cs.id] = cm
	}
}

// retuneMeasuring closes the retune measurement once every active chain has data past its warm-up.
func (p *pipeline) retuneMeasuring(now time.Time) {
	if !p.rt.waitSq {
		return
	}
	for _, cs := range p.active {
		if cs.warm > 0 || cs.skip > 0 || len(cs.iq) == 0 {
			return
		}
	}
	p.rt.waitSq = false
	p.m.retune.add(p.rt.setDur, p.rt.firstDur, now.Sub(p.rt.validAt), p.rt.staleDur, p.rt.staleBlocks)
}
