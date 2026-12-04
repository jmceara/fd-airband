package engine

import (
	"math"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/discover"
	"git.jonis.com.br/jmaurin/fd-airband/rfhealth"
	"git.jonis.com.br/jmaurin/fd-sdr/channelizer"
)

// Active-frequency discovery and RF health read the channelizer's forward FFT
// (the bins of its last hop) at most every smartEvery: no FFT of their own and
// no spectrum lease. Only the candidates' bands are computed (BinsBands, in
// the order that keeps the bank's column spectra in cache): on a pruned bank
// the full spectrum costs four times more, mostly in memory traffic.
const (
	smartEvery     = 100 * time.Millisecond
	smartWarmTicks = 5 // after a retune or a bank reset the first hops filter zero history
	rfStateFloor   = "rise"
	rfStateOK      = "ok"
	rfStateRebased = "reset"
)

// smartCfg is the part of the configuration the pipelines read on every tick.
type smartCfg struct {
	discovery bool
	// discMinOn is how long a carrier must stay on to be counted by discovery: the VAD's minimum audio time while
	// watch.vad is on (never under the tracker's own 300 ms), else 0 = the tracker's default.
	discMinOn time.Duration
	rf        bool
	rfCfg     rfhealth.Config
}

func (e *Engine) applySmart(c *config.Config) {
	w := c.Watch
	s := &smartCfg{discovery: w.DiscoveryOn(), rf: w.RFHealthOn(), rfCfg: rfhealth.Config{RiseDB: w.RiseDB(),
		Window: time.Duration(w.RiseMinutes()) * time.Minute, Bucket: e.o.rfBucket, Settle: e.o.rfSettle}}
	if w.VAD {
		s.discMinOn = max(discover.DefaultMinOn, time.Duration(w.VADMinVoice())*time.Millisecond)
	}
	e.smart.Store(s)
}

// Discovered returns what active-frequency discovery heard (every frequency,
// configured or not; discover.Suggest picks the suggestions).
func (e *Engine) Discovered(now time.Time) []discover.Entry { return e.book.Entries(now) }

// DismissDiscovered hides a frequency from the suggestions until restart.
func (e *Engine) DismissDiscovered(hz int64) bool { return e.book.Dismiss(hz) }

// RFState is the noise-floor watch of a dongle (its tuned window) or a channel.
type RFState = rfhealth.State

// smartTick runs discovery and the RF-health trends on the bins of the last
// hop (pipeline goroutine, after the block was channelized).
func (p *pipeline) smartTick(at time.Time) {
	s := p.e.smart.Load()
	if s == nil || (!s.discovery && !s.rf) || len(p.active) == 0 || p.tuned == 0 {
		return
	}
	hops := p.bank.Hops()
	if at.Before(p.smartNext) || hops == p.smartHops {
		return
	}
	p.smartNext, p.smartHops = at.Add(smartEvery), hops
	n := p.bank.Config().FFTSize
	if cap(p.smartBins) < n {
		p.smartBins = make([]complex64, n)
	}
	bins := p.smartBins[:n]
	if p.disc == nil {
		p.disc = discover.NewTracker(discover.Config{})
	}
	p.disc.SetMinOn(s.discMinOn)
	if p.discCentre != p.tuned {
		p.disc.Reset(p.tuned, float64(p.rate), len(bins))
		p.discCentre, p.smartWarm = p.tuned, smartWarmTicks
		p.discBands = p.discBands[:0]
		p.disc.Bands(func(k0, nb int) { p.discBands = append(p.discBands, channelizer.Band{K0: k0, N: nb}) })
		if p.scanner == nil {
			for _, cs := range p.chains { // a fixed window moved: the channels sit elsewhere in the tuner's passband
				cs.rf = nil
			}
		}
	}
	if p.smartWarm > 0 {
		p.smartWarm--
		return
	}
	p.bank.BinsBands(bins, p.discBands)
	changes := p.disc.Tick(bins, at)
	if s.discovery {
		for _, c := range changes {
			p.e.book.Report(p.id, c)
		}
	}
	if !s.rf {
		return
	}
	if p.rfCfg != s.rfCfg {
		p.rfCfg, p.rfDev = s.rfCfg, RFState{}
		clear(p.rfWin)
		for _, cs := range p.chains {
			cs.rf = nil
		}
	}
	if fl := p.disc.FloorDBFS(); !math.IsNaN(fl) && p.disc.Candidates() > 0 {
		t := p.rfWin[p.tuned]
		if t == nil {
			if p.rfWin == nil {
				p.rfWin = map[int64]*rfhealth.Trend{}
			}
			t = rfhealth.New(p.rfCfg)
			p.rfWin[p.tuned] = t
		}
		if c, ok := t.Add(at, fl); ok {
			p.publishRF("", c)
		}
		p.rfDev = t.State()
	}
	if p.scanner != nil {
		return // a scanning dongle visits each channel briefly: only the windows are followed
	}
	for _, cs := range p.active {
		if cs.warm > 0 {
			continue
		}
		if cs.rf == nil {
			cs.rf = rfhealth.New(p.rfCfg)
		}
		if c, ok := cs.rf.Add(at, cs.chain.Squelch().NoiseDBFS()); ok {
			p.publishRF(cs.id, c)
		}
	}
}

// rfRebase starts every trend of the pipeline over: the floor moved by design
// (a gain step, a new frequency correction, other device settings, a re-plan).
func (p *pipeline) rfRebase() {
	at := p.lastAt
	for _, t := range p.rfWin {
		if c, ok := t.Rebase(at); ok {
			p.publishRF("", c)
		}
	}
	for _, cs := range p.chains {
		if cs.rf != nil {
			if c, ok := cs.rf.Rebase(at); ok {
				p.publishRF(cs.id, c)
			}
		}
	}
}

func (p *pipeline) publishRF(channel string, c rfhealth.Change) {
	state := rfStateOK
	switch {
	case c.Alarm:
		state = rfStateFloor
	case c.Rebased:
		state = rfStateRebased
	}
	p.e.hub.publish(Event{Kind: EventRFHealth, Device: p.id, Channel: channel, Time: c.At, ValueDB: c.State.RiseDB,
		LevelDB: c.State.FloorDB, State: state})
}

// leaveDiscovery tells the book this dongle's carriers in progress ended (it
// retunes or stops).
func (p *pipeline) leaveDiscovery() {
	if p.discCentre != 0 {
		p.e.book.Leave(p.id, p.lastAt)
		p.discCentre = 0
	}
}

// rfMetrics is the dongle's trend for DeviceMetrics (nil before its first bucket).
func (p *pipeline) rfMetrics() *RFState {
	if p.rfWin == nil || p.rfDev == (RFState{}) {
		return nil
	}
	st := p.rfDev
	return &st
}

// smartRF reports whether the RF-health watch is on.
func (p *pipeline) smartRF() bool {
	s := p.e.smart.Load()
	return s != nil && s.rf
}
