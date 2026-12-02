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
// At most one step per gainWindow, never while a squelch is open (a level jump
// in the middle of a transmission is heard, and the squelch would follow it),
// and after a step down no step up for gainUpHold, so it does not oscillate
// around the clipping point.
const (
	gainWindow        = 10 * time.Second
	gainUpHold        = 2 * time.Minute
	gainClipHigh      = 1e-3 // 0.1 %
	gainClipLow       = 1e-5
	gainFloorMarginDB = 15.0
	gainStartDB       = 30.0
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

	// last window, for the metrics
	lastClip  float64
	lastFloor float64
}

// newGainController starts at the table entry nearest gainStartDB; nil when
// there is no table.
func newGainController(table []float64) *gainController {
	if len(table) < 2 {
		return nil
	}
	t := slices.Clone(table)
	slices.Sort(t)
	c := &gainController{table: t, lastFloor: math.Inf(-1)}
	for i, v := range t {
		if math.Abs(v-gainStartDB) < math.Abs(t[c.idx]-gainStartDB) {
			c.idx = i
		}
	}
	return c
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
// of this dongle is open. It returns the new gain and why ("clip" or "floor")
// when it takes a step.
func (c *gainController) decide(now time.Duration, open bool) (db float64, why string, step bool) {
	if now-c.winStart < gainWindow || c.total == 0 {
		return 0, "", false
	}
	if open {
		return 0, "", false // keep gathering; decide once the transmission ended
	}
	clip := float64(c.clipped) / float64(c.total)
	floorDB := 10 * math.Log10(c.floor)
	c.lastClip, c.lastFloor = clip, floorDB
	c.winStart, c.clipped, c.total, c.floor = now, 0, 0, 0
	switch {
	case clip > gainClipHigh && c.idx > 0:
		c.idx--
		c.upAfter = now + gainUpHold
		why = "clip"
	case clip < gainClipLow && floorDB < adcNoiseDBFS+gainFloorMarginDB && c.idx < len(c.table)-1 && now >= c.upAfter:
		c.idx++
		why = "floor"
	default:
		return 0, "", false
	}
	c.steps++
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
	if p.gainBlocks++; p.gainBlocks%gainStatsEvery != 0 {
		return
	}
	raw := b.Samples[:2*b.Len()]
	c, pw := cu8Stats(raw)
	p.gc.observe(c, len(raw), pw)
}

// gainStep applies the controller's decision after a block.
func (p *pipeline) gainStep(open bool, at time.Time) {
	db, why, ok := p.gc.decide(p.streamTime(), open)
	if !ok {
		return
	}
	if err := p.dev.SetGain(driver.GainSpec{Mode: driver.GainDB, DB: db}); err != nil {
		p.e.logf("airband: device %s gain: %v", p.id, err)
	}
	p.gainSettle = cap(p.ring) + 2
	p.rfRebase() // the floor moves with the gain by design
	p.e.hub.publish(Event{Kind: EventGain, Device: p.id, Time: at, ValueDB: db, State: why})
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
