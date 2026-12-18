package engine

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/demod"
	"github.com/jmceara/fd-airband/planner"
	"github.com/jmceara/fd-airband/squelch"
	"github.com/jmceara/fd-airband/vad"
	"github.com/jmceara/fd-sdr/channelizer"
)

// warmUp is how long a new chain runs before its squelch starts measuring.
const warmUp = 50 * time.Millisecond

// assignment is one device's share of the plan: the windows it receives
// (fixed = one, scan = several) and the configuration of their channels.
type assignment struct {
	key       string // equal keys = nothing to change
	mode      string
	order     []int                     // plan window indices, in scan order
	windows   map[int]planner.Window    // by plan index
	prio      []bool                    // per entry of order
	channels  map[string]config.Channel // channels of these windows
	fps       map[string]string         // config fingerprint per channel
	scan      planner.ScanConfig
	audioRate int
	device    config.Device
	div       map[string]*combiner // diversity channels this device is a branch of
}

func newAssignment(plan planner.Plan, dp planner.DevicePlan, chs map[string]config.Channel,
	scan planner.ScanConfig, audioRate int, dev config.Device, divs map[string]*combiner) *assignment {
	a := &assignment{mode: dp.Mode, order: slices.Clone(dp.Windows), windows: map[int]planner.Window{},
		channels: map[string]config.Channel{}, fps: map[string]string{}, scan: scan, audioRate: audioRate, device: dev,
		div: map[string]*combiner{}}
	branches := map[string][]string{}
	for _, cp := range plan.Channels {
		if len(cp.Branches) > 1 {
			branches[cp.ID] = cp.Branches
		}
	}
	divKey := map[string]string{}
	for _, wi := range dp.Windows {
		w := plan.Windows[wi]
		a.windows[wi] = w
		a.prio = append(a.prio, w.Priority)
		for _, id := range w.Channels {
			isBranch := slices.Contains(branches[id], dp.Device) && divs[id] != nil
			if dp.Diversity && !isBranch {
				continue // a diversity dongle runs only the channels it is a branch of
			}
			if isBranch {
				a.div[id] = divs[id]
				divKey[id] = fmt.Sprintf("%p", divs[id])
			}
			c := chs[id]
			a.channels[id] = c
			b, _ := json.Marshal(c)
			a.fps[id] = string(b)
		}
	}
	key, _ := json.Marshal(struct {
		Mode    string
		Order   []int
		Windows map[int]planner.Window
		FPs     map[string]string
		Scan    planner.ScanConfig
		Rate    int
		Dev     config.Device
		Div     map[string]string
	}{a.mode, a.order, a.windows, a.fps, scan, audioRate, dev, divKey})
	a.key = string(key)
	return a
}

// applyAssignment runs on the pipeline goroutine: drops the chains whose
// channel left or changed, (re)starts the scan schedule and tunes the first
// window. The stream keeps running.
func (p *pipeline) applyAssignment(a *assignment) {
	p.applyDeviceSettings(a.device, false)
	old := p.asg
	p.asg = a
	for id, cs := range p.chains {
		if a.fps[id] != cs.fp || (old != nil && old.audioRate != a.audioRate) {
			p.closeChain(cs)
			delete(p.chains, id)
		}
	}
	for id, cs := range p.chains {
		if d := a.div[id]; d != cs.div {
			p.cutOpen(cs) // the transmission in progress ends where its output changes
			cs.div = d
		}
	}
	p.scanner = nil
	p.scanning.Store(len(a.order) > 1)
	if len(a.order) == 0 {
		p.leaveWindow(true)
		p.m.mu.Lock()
		p.snapshotChannelsLocked()
		p.m.mode = a.mode
		p.m.mu.Unlock()
		return
	}
	if len(a.order) > 1 {
		p.scanner = planner.NewScanner(a.order, a.prio, a.scan)
	}
	p.window = -1 // force a rebuild even when the centre stays
	p.setWindow(a.order[0])
	p.startStream()
}

// scanStep advances the scan schedule with the stream time; open says whether
// a channel of the current window has its squelch open (hang included).
func (p *pipeline) scanStep(open, measured, carrier bool) {
	if p.scanner == nil {
		return
	}
	if wi, changed := p.scanner.StepProbe(p.streamTime(), open, measured, carrier); changed {
		if open { // the scanner leaves a window with a squelch still open only when its max hold ran out
			p.cutWhy = "scan max hold"
		}
		p.setWindow(wi)
		p.cutWhy = ""
	}
}

// setWindow tunes plan window wi and rebuilds the channelizer channels.
func (p *pipeline) setWindow(wi int) {
	w, ok := p.asg.windows[wi]
	if !ok {
		return
	}
	centre := w.CentreHz
	if p.fixedCentre != 0 {
		centre = p.fixedCentre
	}
	if centre == p.tuned && p.window == wi {
		// Already tuned there (the scanner re-picks the current window, e.g.
		// a priority revisit with no other normal window): re-adding its
		// channels would put the same chain in p.active twice and run it on
		// two workers at once. applyAssignment sets p.window = -1
		// to force a rebuild.
		return
	}
	p.leaveWindow(centre != p.tuned)
	if p.fixedCentre == 0 && centre != p.tuned {
		t0 := time.Now()
		if err := p.dev.SetCenter(centre); err != nil {
			p.e.logf("airband: device %s tune %d Hz: %v", p.id, centre, err)
		}
		if p.tuned != 0 {
			p.m.retunes.Add(1)
			p.rt = retuneTrack{pending: true, setDur: time.Since(t0), setEnd: time.Now()}
		}
		p.bank.Reset()
		p.mismatch = 0
	}
	fresh := p.bank.Hops() == 0 || centre != p.tuned
	p.tuned = centre
	p.winCentre.Store(centre)
	p.window = wi
	if h := p.e.o.onRetune; h != nil {
		h(p.id, wi, p.streamTime())
	}
	for _, id := range w.Channels {
		c, ok := p.asg.channels[id]
		if !ok {
			continue
		}
		cs := p.chains[id]
		if cs == nil {
			var err error
			if cs, err = p.newChain(c, p.asg.fps[id]); err != nil {
				p.e.logf("airband: channel %s: %v", id, err)
				continue
			}
			p.chains[id] = cs
		}
		if p.addToBank(cs, centre) {
			cs.skip = 0
			if fresh {
				cs.skip = 1
			}
			p.active = append(p.active, cs)
		}
	}
	p.m.mu.Lock()
	p.snapshotChannelsLocked()
	p.m.mu.Unlock()
	if h := p.e.o.onActive; h != nil {
		ids := make([]string, len(p.active))
		for i, cs := range p.active {
			ids[i] = cs.id
		}
		h(p.id, ids)
	}
}

// addToBank adds cs to the filter bank at its offset from centre; false when
// it does not fit (a fixed-centre source too far from the channel).
func (p *pipeline) addToBank(cs *chanState, centre int64) bool {
	spec := channelizer.ChannelSpec{OffsetHz: float64(cs.freqHz - centre)}
	// Keep the chain's channel filter band flat (±bandwidth/2, wider than the
	// bank default for 25 kHz channels).
	if half := cs.chain.Config().BandwidthHz / 2; half > channelizer.DefaultPassbandHz && half < p.chRate/2-1000 {
		spec.PassbandHz = half
	}
	ch, err := p.bank.AddChannel(spec, cs.sink)
	if err != nil && spec.PassbandHz != 0 {
		spec.PassbandHz = 0
		ch, err = p.bank.AddChannel(spec, cs.sink)
	}
	cs.covered = err == nil
	if err != nil {
		p.e.logf("airband: channel %s at %d Hz does not fit device %s at %d Hz: %v", cs.id, cs.freqHz, p.id, centre, err)
		p.m.mu.Lock()
		if p.m.channels == nil {
			p.m.channels = map[string]ChannelMetrics{}
		}
		p.m.channels[cs.id] = ChannelMetrics{ID: cs.id, Device: p.id}
		p.m.mu.Unlock()
		return false
	}
	cs.bankCh = ch
	return true
}

func (p *pipeline) newChain(c config.Channel, fp string) (*chanState, error) {
	cfg, err := chainConfig(c, p.chRate, p.asg.audioRate)
	if err != nil {
		return nil, err
	}
	ch, err := demod.NewChain(cfg)
	if err != nil {
		return nil, err
	}
	cs := &chanState{id: c.ID, fp: fp, freqHz: c.FreqHz, watch: c.WatchOn(), chain: ch, warm: p.warmSamples(),
		div: p.asg.div[c.ID]}
	if c.VAD != nil && *c.VAD && cs.div == nil { // a diversity channel is judged once, in its combiner
		cs.vad = vad.New(p.asg.audioRate)
		cs.vad.SetMinAudio(vadMinMs(c))
		cs.vad.SetShortOpen(vadShortMs(c))
	}
	// Room for the hops of one block; append grows it once if a driver
	// delivers bigger blocks.
	cs.iq = make([]complex64, 0, 4096)
	return cs, nil
}

// sink collects one hop of channel baseband (bank goroutine = pipeline
// goroutine). The first hop after a bank reset is filtered over zero history
// (too little power): fed to the squelch it would pull the minimum-statistics
// noise floor down and hold the squelch open on noise, so it is skipped.
func (cs *chanState) sink(_ *channelizer.Channel, bb []complex64) {
	if cs.skip > 0 {
		cs.skip--
		return
	}
	cs.iq = append(cs.iq, bb...)
}

// leaveWindow takes the active channels out of the bank. With cut (the
// dongle retunes or stops), a channel left with its squelch open (max hold
// reached while scanning) is reset and its transmission closed, so it does
// not resume half-open on the next visit.
func (p *pipeline) leaveWindow(cut bool) {
	p.abortCal(ErrNotTuned)
	if cut {
		p.leaveDiscovery()
	}
	for _, cs := range p.active {
		cs.pp.Reset()
		cs.ppSNR = 0
		if cs.bankCh != nil {
			p.bank.RemoveChannel(cs.bankCh)
			cs.bankCh = nil
		}
		if cut {
			p.cutOpen(cs)
		}
	}
	p.active = p.active[:0]
	p.m.mu.Lock()
	for id, cm := range p.m.channels {
		cm.Live = false
		cm.Open = false
		p.m.channels[id] = cm
	}
	p.m.mu.Unlock()
}

// cutOpen closes an open transmission of cs (the dongle moves away): it counts as a
// transmission, or as no voice when the channel's detector heard none, exactly like
// a close of the squelch. A cut by the scanner's max hold is logged with the verdict.
func (p *pipeline) cutOpen(cs *chanState) {
	sq := cs.chain.Squelch()
	if cs.div != nil {
		// A diversity branch: the combiner closes the channel when no branch is left.
		cs.div.cut(p.id)
		if sq.Open() && sq.Mode() != squelch.Off {
			cs.chain.Reset()
			cs.warm = p.warmSamples()
		}
		return
	}
	if !sq.Open() || sq.Mode() == squelch.Off {
		return
	}
	noVoice := cs.vad != nil && !cs.vad.Stop()
	p.e.hub.publish(Event{Kind: EventSquelch, Device: p.id, Channel: cs.id, Time: cs.at,
		StreamAt: sq.Now(), LevelDB: sq.LevelDBFS(), SNRDB: sq.SNRDB(), Cut: true, Short: noVoice, NoVoice: noVoice})
	if s := p.e.o.Audio; s != nil {
		s.Audio(AudioBlock{Channel: cs.id, Device: p.id, Rate: cs.chain.Config().AudioRate, Closed: true, Short: noVoice,
			At: cs.at})
	}
	if noVoice {
		cs.noVoice++
	} else {
		cs.transmissions++
	}
	if p.cutWhy != "" {
		verdict := "transmission"
		if noVoice {
			verdict = "no voice"
		}
		p.e.logf("airband: device %s channel %s cut by the %s (%s)", p.id, cs.id, p.cutWhy, verdict)
	}
	cs.chain.Reset()
	cs.warm = p.warmSamples()
}

// warmSamples is the chain warm-up (warmUp of channel samples).
func (p *pipeline) warmSamples() int { return int(p.chRate * warmUp.Seconds()) }

// closeChain ends cs for good (channel removed or reconfigured).
func (p *pipeline) closeChain(cs *chanState) {
	if cs.bankCh != nil {
		p.bank.RemoveChannel(cs.bankCh)
		cs.bankCh = nil
		p.active = slices.DeleteFunc(p.active, func(x *chanState) bool { return x == cs })
	}
	p.cutOpen(cs)
	p.m.mu.Lock()
	delete(p.m.channels, cs.id)
	p.m.mu.Unlock()
}

// dbfs is 10·log10(power), floored.
func dbfs(power float32) float32 {
	if power <= 1e-20 {
		return -200
	}
	return float32(10 * math.Log10(float64(power)))
}

// vadShortMs is the audio length under which an opening of c needs the stronger rhythm (the engine puts the effective
// value in c).
func vadShortMs(c config.Channel) int {
	if c.VADShortOpenMs != nil {
		return *c.VADShortOpenMs
	}
	return vad.DefaultShortOpenMs
}

// vadMinMs is the least audio, in ms, that makes an opening of c a voice (the engine puts the effective value in c).
func vadMinMs(c config.Channel) int {
	if c.VADMinVoiceMs != nil {
		return *c.VADMinVoiceMs
	}
	return 0
}

// probeVerdict says whether every active chain has measured data past the settling of the window and whether any of them
// shows a carrier (squelch open or SNR over planner.ProbeSNRdB). Only the scanner's probe phase uses it.
func (p *pipeline) probeVerdict() (measured, carrier bool) {
	if p.scanner == nil || len(p.active) == 0 {
		return false, true
	}
	for _, cs := range p.active {
		if cs.warm > 0 || cs.skip > 0 || len(cs.iq) == 0 {
			return false, true
		}
		sq := cs.chain.Squelch()
		if sq.Open() || sq.SNRDB() >= planner.ProbeSNRdB {
			carrier = true
		}
	}
	return true, carrier
}
