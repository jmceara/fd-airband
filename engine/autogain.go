package engine

import (
	"math"
	"slices"
	"time"

	"git.jonis.com.br/jmaurin/fd-sdr/driver"
)

// Smart gain: with gain "auto" on an 8-bit receiver that has a gain table, the
// engine steps the tuner gain itself instead of leaving it to the tuner's AGC
// (which follows the strongest signal in the whole band and pumps the noise
// floor of every channel). It looks at two things over a window of stream time:
//
//   - clipping: the share of 8-bit samples at 0 or 255. Above gainClipHigh the
//     ADC is overloaded (intermodulation, spurious signals): one step down.
//   - the noise floor: the quietest block's mean power. Below the ADC's own
//     quantisation noise plus gainFloorMarginDB, the weak signals are lost in
//     the converter: one step up, if nothing clipped (below gainClipLow).
//
// At most one step per gainWindow. Every step is handed to the squelches of the
// dongle (Squelch.ShiftGain), so a step up does not look like a carrier. A step
// down for clipping is taken even while a squelch is open (an overloaded ADC
// spoils the transmission anyway); a step up waits for the squelches to close,
// but no longer than gainOpenDefer, so a channel that stays open (a stuck
// carrier, a busy frequency) cannot hold the gain where it is forever. After a
// step down no step up for gainUpHold, so it does not oscillate around the
// clipping point.
//
// The ceiling: after a step up of S dB the next window compares the noise floor
// with the one before. If it rose by gainUselessRise·S or more, the noise is the
// antenna's and the tuner's, not the converter's: the extra gain bought no
// sensitivity, only less headroom. The step is undone and no step up is tried
// for gainCeilHold.
//
// The start: the gain this dongle last held for gainStableAfter since the
// receiver started (a gain or switch change, a reconnect), else the table entry
// nearest gainStartDB. Starting from below is the safe side: a step up is
// judged by the ceiling, while a gain too high clips and lifts the noise until
// the first step down. After a start from the remembered gain no step up is
// tried for gainUpHold (it was already where the floor and the ceiling put it).
// A configuration change that leaves the dongle's gain alone keeps the
// controller as it is.
const (
	gainWindow        = 10 * time.Second
	gainUpHold        = 2 * time.Minute
	gainClipHigh      = 1e-3 // 0.1 %
	gainClipLow       = 1e-5
	gainFloorMarginDB = 10.0
	gainOpenDefer     = 30 * time.Second
	gainUselessRise   = 0.8
	gainCeilHold      = 15 * time.Minute
	gainStartDB       = 25.0
	gainStableAfter   = 2 * time.Minute
	// gainStatsEvery: the statistics read one block in this many (they decide every 10 s; reading every
	// byte of every block would cost the Raspberry Pi more than the decision is worth).
	gainStatsEvery = 4
)

// adcNoiseDBFS is the quantisation noise of an 8-bit I/Q pair in the converter's
// full scale (±1 per component, step 1/127.5): 2·Δ²/12.
var adcNoiseDBFS = 10 * math.Log10(2*(1/127.5)*(1/127.5)/12)

// cu8Stats counts the clipped components (0 or 255) of an 8-bit I/Q block and
// returns their mean power per complex sample in full-scale units.
func cu8Stats(b []byte) (clipped int, power float64) {
	var sum float64
	for _, v := range b {
		if uint8(v+1) < 2 { // 255 → 0, 0 → 1
			clipped++
		}
		d := float64(v) - 127.5
		sum += d * d
	}
	if len(b) >= 2 {
		power = sum / (127.5 * 127.5) / float64(len(b)/2)
	}
	return clipped, power
}

// gainController decides the steps; the pipeline feeds it and applies them.
// Pipeline goroutine only.
type gainController struct {
	table []float64 // ascending dB
	idx   int

	winStart time.Duration // stream time the window started
	upAfter  time.Duration // no step up before this stream time
	clipped  uint64
	total    uint64
	floor    float64 // quietest block's power (full scale), 0 = none yet
	steps    uint64
	lastStep time.Duration // stream time of the last step (or the start)

	deferFrom time.Duration // stream time a finished window started waiting for the squelches (-1 = not waiting)
	// after a step up: the floor before it and the step's size, judged by the next window
	upFloorDB float64
	upStepDB  float64
	upJudge   bool

	// last window, for the metrics
	lastClip  float64
	lastFloor float64
}

// newGainController starts at the table entry nearest startDB at stream time
// now; nil when there is no table.
func newGainController(table []float64, startDB float64, now time.Duration) *gainController {
	if len(table) < 2 {
		return nil
	}
	t := slices.Clone(table)
	slices.Sort(t)
	c := &gainController{table: t, lastFloor: math.Inf(-1), deferFrom: -1, winStart: now, lastStep: now}
	for i, v := range t {
		if math.Abs(v-startDB) < math.Abs(t[c.idx]-startDB) {
			c.idx = i
		}
	}
	return c
}

// stable reports whether the gain has held for gainStableAfter at stream time
// now, with no step up waiting for its judgement.
func (c *gainController) stable(now time.Duration) bool {
	return !c.upJudge && now-c.lastStep >= gainStableAfter
}

// gainDB is the gain the controller wants set.
func (c *gainController) gainDB() float64 { return c.table[c.idx] }

// observe adds one block's statistics: clipped of total components, mean power.
func (c *gainController) observe(clipped, total int, power float64) {
	c.clipped += uint64(clipped)
	c.total += uint64(total)
	if total > 0 && (c.floor == 0 || power < c.floor) {
		c.floor = max(power, 1e-20)
	}
}

// decide runs after a block at stream time now; open says whether a squelch
// of this dongle is open. It returns the new gain and why ("clip", "floor" or
// "ceiling") when it takes a step.
func (c *gainController) decide(now time.Duration, open bool) (db float64, why string, step bool) {
	if now-c.winStart < gainWindow || c.total == 0 {
		return 0, "", false
	}
	clip := float64(c.clipped) / float64(c.total)
	if open && clip <= gainClipHigh {
		// Nothing urgent: keep gathering and decide once the transmission ended, unless a squelch stays
		// open past gainOpenDefer (then it is not a transmission worth protecting from a level jump).
		if c.deferFrom < 0 {
			c.deferFrom = now
		}
		if now-c.deferFrom < gainOpenDefer {
			return 0, "", false
		}
	}
	c.deferFrom = -1
	floorDB := 10 * math.Log10(c.floor)
	c.lastClip, c.lastFloor = clip, floorDB
	c.winStart, c.clipped, c.total, c.floor = now, 0, 0, 0
	judge := c.upJudge
	c.upJudge = false
	switch {
	case clip > gainClipHigh && c.idx > 0:
		c.idx--
		c.upAfter = now + gainUpHold
		why = "clip"
	case judge && c.idx > 0 && floorDB-c.upFloorDB >= gainUselessRise*c.upStepDB:
		c.idx--
		c.upAfter = now + gainCeilHold
		why = "ceiling"
	case clip < gainClipLow && floorDB < adcNoiseDBFS+gainFloorMarginDB && c.idx < len(c.table)-1 && now >= c.upAfter:
		c.upFloorDB, c.upStepDB, c.upJudge = floorDB, c.table[c.idx+1]-c.table[c.idx], true
		c.idx++
		why = "floor"
	default:
		return 0, "", false
	}
	c.steps++
	c.lastStep = now
	return c.gainDB(), why, true
}

// metrics is the controller's state for GainMetrics.
func (c *gainController) metrics() GainMetrics {
	g := GainMetrics{Mode: GainModeSmart, DB: c.gainDB(), Steps: c.steps, ClipPct: c.lastClip * 100}
	if !math.IsInf(c.lastFloor, 0) {
		g.FloorDBFS = math.Round(c.lastFloor*10) / 10
	}
	return g
}

// Gain modes reported by GainMetrics.
const (
	GainModeSmart = "smart" // the engine steps the gain table
	GainModeTuner = "tuner" // the tuner's own AGC
	GainModeFixed = "fixed" // the operator's dB
)

// GainMetrics is how a dongle's gain is controlled now.
type GainMetrics struct {
	Mode string  `json:"mode"`
	DB   float64 `json:"db,omitempty"` // smart: the gain set now
	// ClipPct and FloorDBFS are the last smart window's clipped share (%) and quietest block's power
	// (FloorDBFS 0 = no window finished yet).
	ClipPct   float64 `json:"clip_pct,omitempty"`
	FloorDBFS float64 `json:"floor_dbfs,omitempty"`
	Steps     uint64  `json:"steps,omitempty"`
}

// gainStats feeds one block in gainStatsEvery to the controller; a stream that
// is not 8-bit hands the gain back to the tuner's AGC (pipeline goroutine).
func (p *pipeline) gainStats(b *driver.Block) {
	if p.gc == nil {
		return
	}
	if b.Format != driver.FormatCU8 {
		p.gc, p.notCU8 = nil, true
		if err := p.dev.SetGain(driver.GainSpec{Mode: driver.GainAuto}); err != nil {
			p.e.logf("airband: device %s gain: %v", p.id, err)
		}
		return
	}
	if p.gainSettle > 0 {
		// Captured before the last step reached the tuner: they would count the old gain's clipping in the new window.
		p.gainSettle--
		return
	}
	if p.gainShift != 0 {
		p.shiftSquelch(p.gainShift)
		p.gainShift = 0
	}
	if p.gainBlocks++; p.gainBlocks%gainStatsEvery != 0 {
		return
	}
	raw := b.Samples[:2*b.Len()]
	c, pw := cu8Stats(raw)
	p.gc.observe(c, len(raw), pw)
}

// startGain makes the smart-gain controller of the dongle (nil without a gain
// table) and logs where it starts: the gain it last held for gainStableAfter
// since the receiver started, else the default (pipeline goroutine, or before it
// runs).
func (p *pipeline) startGain() *gainController {
	start, from := gainStartDB, "default"
	if p.e.o.gainStart != 0 {
		start = p.e.o.gainStart
	}
	now := p.streamTime()
	remembered := false
	if v, ok := p.e.gainMemo.Load(p.gainKey()); ok {
		start, from, remembered = v.(float64), "last stable", true
	}
	gc := newGainController(p.m.caps.GainsDB, start, now)
	if gc == nil {
		return nil
	}
	if remembered {
		gc.upAfter = now + gainUpHold
	}
	p.gainMemoDB = gc.gainDB()
	p.e.logf("airband: device %s smart gain starts at %.1f dB (%s)", p.id, gc.gainDB(), from)
	return gc
}

// gainKey names the dongle in the engine's memory of stable gains: the same
// configured device on the same unit.
func (p *pipeline) gainKey() string {
	d := p.devCfg
	return d.ID + "|" + d.Driver + "|" + d.Serial + "|" + d.URL
}

// gainStep applies the controller's decision after a block.
func (p *pipeline) gainStep(open bool, at time.Time) {
	prev := p.gc.gainDB()
	now := p.streamTime()
	db, why, ok := p.gc.decide(now, open)
	if !ok {
		if p.gc.gainDB() != p.gainMemoDB && p.gc.stable(now) {
			p.gainMemoDB = p.gc.gainDB()
			p.e.gainMemo.Store(p.gainKey(), p.gainMemoDB)
		}
		return
	}
	p.e.logf("airband: device %s gain %.1f -> %.1f dB (%s, clip %.3f %%, floor %.1f dBFS)", p.id, prev, db, why,
		p.gc.lastClip*100, p.gc.lastFloor)
	// The squelches move with the step, at the side of the settle that never raises their SNR: a step up at once
	// (the blocks still at the old gain only look quieter), a step down once the blocks captured at the old gain are
	// through (before, they would look louder than the lowered floor and open the channel).
	if d := db - prev; d > 0 {
		p.shiftSquelch(d)
	} else {
		p.gainShift += d
	}
	if err := p.dev.SetGain(driver.GainSpec{Mode: driver.GainDB, DB: db}); err != nil {
		p.e.logf("airband: device %s gain: %v", p.id, err)
	}
	p.gainSettle = cap(p.ring) + 2
	p.rfRebase() // the floor moves with the gain by design
	p.e.hub.publish(Event{Kind: EventGain, Device: p.id, Time: at, ValueDB: db, State: why})
}

// shiftSquelch hands a gain step of db to the squelch of every chain of the
// dongle (pipeline goroutine; the chains are idle between blocks).
func (p *pipeline) shiftSquelch(db float64) {
	for _, cs := range p.chains {
		cs.chain.Squelch().ShiftGain(db)
	}
}

// gainMetrics says how the gain is controlled now.
func (p *pipeline) gainMetrics() GainMetrics {
	if p.gc != nil {
		return p.gc.metrics()
	}
	g, err := parseGain(p.devCfg.Gain)
	if err != nil || g.Mode == driver.GainAuto {
		return GainMetrics{Mode: GainModeTuner}
	}
	return GainMetrics{Mode: GainModeFixed, DB: g.DB}
}
