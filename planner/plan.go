package planner

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// Planner defaults.
const (
	DefaultSampleRate   = 2_048_000
	DefaultSpanFraction = 0.8
	DefaultDCGuardHz    = 10_000
	DefaultChannelHz    = 16_000 // the channelizer output band
	cycleSimulation     = 60 * time.Second
)

// Options tunes Build. Zero fields take the defaults.
type Options struct {
	DefaultSampleRate int     // for devices with SampleRate 0
	SpanFraction      float64 // usable part of the sample rate
	DCGuardHz         int64   // no channel edge within ± this of the centre
	ChannelHz         int64   // band each channel occupies
	Scan              ScanConfig
}

func (o *Options) defaults() {
	if o.DefaultSampleRate == 0 {
		o.DefaultSampleRate = DefaultSampleRate
	}
	if o.SpanFraction == 0 {
		o.SpanFraction = DefaultSpanFraction
	}
	if o.DCGuardHz == 0 {
		o.DCGuardHz = DefaultDCGuardHz
	}
	if o.ChannelHz == 0 {
		o.ChannelHz = DefaultChannelHz
	}
	o.Scan.defaults()
}

// Plan modes.
const (
	ModeNone  = "none"  // nothing to receive, or no dongle
	ModeFixed = "fixed" // every covered channel live
	ModeScan  = "scan"  // every busy dongle scans
	ModeMixed = "mixed" // some dongles fixed, some scanning
	ModeIdle  = "idle"  // device only: nothing to do
)

// Channel states.
const (
	StateLive      = "live"
	StateScan      = "scan"
	StateUncovered = "uncovered"
)

// DevicePlan is what one dongle does.
type DevicePlan struct {
	Device     string `json:"device"`
	SampleRate int    `json:"sample_rate"`
	Mode       string `json:"mode"` // fixed, scan or idle
	Windows    []int  `json:"windows"`
	CycleMs    int    `json:"cycle_ms,omitempty"` // scan: time to visit every window once, no activity
	// Diversity: a spare dongle receiving a window that already has one, for its diversity channels only.
	Diversity bool `json:"diversity,omitempty"`
	// SpanHz is set for a remote receiver whose span is narrower than the windows: it receives only the
	// windows that fit it.
	SpanHz int    `json:"span_hz,omitempty"`
	Reason string `json:"reason"`
}

// ChannelPlan is how one channel is received.
type ChannelPlan struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Device string `json:"device,omitempty"`
	Window int    `json:"window"` // −1 when uncovered
	// RevisitMs is the mean time between visits of its window with no
	// activity (scan only).
	RevisitMs int `json:"revisit_ms,omitempty"`
	// Branches are the dongles receiving a diversity channel, its primary dongle first (absent: one dongle).
	Branches []string `json:"branches,omitempty"`
}

// Plan is the whole decision, as served by GET /plan and drawn by the UI.
type Plan struct {
	Mode     string        `json:"mode"`
	Windows  []Window      `json:"windows"`
	Devices  []DevicePlan  `json:"devices"`
	Channels []ChannelPlan `json:"channels"`
	Summary  string        `json:"summary"`
	// Revisit explains the order scan windows are visited in: "round-robin", or "activity" (the busier a window was
	// lately, the more often it comes back; priority windows keep their own revisit).
	Revisit string `json:"revisit,omitempty"`
}

// Build plans chs (enabled channels) on devs (dongles present). It is pure
// and deterministic: the engine calls it again on a config change, a dongle
// lost or back, or a sample-rate change. Windows are sized for the smallest
// sample rate among the local dongles so any window fits any of them; a
// remote receiver (MaxSpanHz set) narrower than that takes only the windows
// that fit its span. With remote receivers only, the narrowest one sizes them.
func Build(chs []Channel, devs []Device, o Options) Plan {
	o.defaults()
	ds := make([]Device, len(devs))
	span := func(d Device) int {
		if d.MaxSpanHz > 0 && d.MaxSpanHz < d.SampleRate {
			return d.MaxSpanHz
		}
		return d.SampleRate
	}
	local, all := 0, 0
	for i, d := range devs {
		if d.SampleRate == 0 {
			d.SampleRate = o.DefaultSampleRate
		}
		ds[i] = d
		if sp := span(d); all == 0 || sp < all {
			all = sp
		}
		if d.MaxSpanHz == 0 && (local == 0 || d.SampleRate < local) {
			local = d.SampleRate
		}
	}
	rate := cmp.Or(local, all, o.DefaultSampleRate)
	g := geometry{half: usableHalfSpan(rate, o.SpanFraction), guard: o.DCGuardHz, width: o.ChannelHz}
	p := Plan{Mode: ModeNone, Windows: windows(chs, g), Devices: []DevicePlan{},
		Channels: make([]ChannelPlan, len(chs))}
	if p.Windows == nil {
		p.Windows = []Window{}
	}
	rateOf := map[string]int{}
	halfOf := map[string]int64{}
	limited := map[string]int{}
	for _, d := range ds {
		rateOf[d.ID] = d.SampleRate
		halfOf[d.ID] = usableHalfSpan(span(d), o.SpanFraction)
		if halfOf[d.ID] < g.half {
			limited[d.ID] = span(d)
		}
	}
	freqOf := map[string]int64{}
	for _, c := range chs {
		freqOf[c.ID] = c.FreqHz
	}
	fit := func(wi int, dev string) bool {
		if _, ok := limited[dev]; !ok {
			return true
		}
		w := p.Windows[wi]
		fs := make([]int64, 0, len(w.Channels))
		for _, id := range w.Channels {
			fs = append(fs, freqOf[id])
		}
		slices.Sort(fs)
		return geometry{half: halfOf[dev], guard: g.guard, width: g.width}.fits(w.CentreHz, fs)
	}
	byID := map[string]*ChannelPlan{}
	for i, c := range chs {
		p.Channels[i] = ChannelPlan{ID: c.ID, State: StateUncovered, Window: -1}
		byID[c.ID] = &p.Channels[i]
	}
	fixed, scanning := 0, 0
	for _, a := range assign(p.Windows, ds, fit) {
		dp := DevicePlan{Device: a.device, SampleRate: rateOf[a.device], Windows: a.windows, Mode: ModeIdle,
			Reason: "no window left for this dongle", SpanHz: limited[a.device]}
		if dp.SpanHz > 0 && len(p.Windows) > 0 {
			dp.Reason = fmt.Sprintf("no window left that fits its %d kHz span", dp.SpanHz/1000)
		}
		if dp.Windows == nil {
			dp.Windows = []int{}
		}
		switch len(a.windows) {
		case 0:
		case 1:
			dp.Mode, fixed = ModeFixed, fixed+1
			w := p.Windows[a.windows[0]]
			dp.Reason = fmt.Sprintf("fixed on %.3f MHz: %d channel(s) live", float64(w.CentreHz)/1e6, len(w.Channels))
			for _, id := range w.Channels {
				*byID[id] = ChannelPlan{ID: id, State: StateLive, Device: a.device, Window: a.windows[0]}
			}
		default:
			dp.Mode, scanning = ModeScan, scanning+1
			revisit, cycle := simulate(p.Windows, a.windows, o.Scan)
			dp.CycleMs = int(cycle.Milliseconds())
			dp.Reason = fmt.Sprintf("scans %d windows (more windows than dongles), cycle %d ms",
				len(a.windows), dp.CycleMs)
			for _, wi := range a.windows {
				for _, id := range p.Windows[wi].Channels {
					*byID[id] = ChannelPlan{ID: id, State: StateScan, Device: a.device, Window: wi,
						RevisitMs: int(revisit[wi].Milliseconds())}
				}
			}
		}
		p.Devices = append(p.Devices, dp)
	}
	div := spreadDiversity(&p, chs, fit)
	switch {
	case fixed > 0 && scanning > 0:
		p.Mode = ModeMixed
	case scanning > 0:
		p.Mode = ModeScan
	case fixed > 0:
		p.Mode = ModeFixed
	}
	var live, scan, unc int
	for _, c := range p.Channels {
		switch c.State {
		case StateLive:
			live++
		case StateScan:
			scan++
		default:
			unc++
		}
	}
	p.Summary = fmt.Sprintf("%d channel(s) in %d window(s) on %d dongle(s): %d live, %d scanned, %d uncovered",
		len(chs), len(p.Windows), len(ds), live, scan, unc)
	if o.Scan.ByActivity {
		p.Revisit = "activity"
	} else if p.Mode == ModeScan || p.Mode == ModeMixed {
		p.Revisit = "round-robin"
	}
	if div > 0 {
		p.Summary += fmt.Sprintf(", %d with diversity", div)
	}
	return p
}

// simulate runs a scanner with no activity for a minute and returns the mean
// interval between visits of each window and the time to visit all of them.
func simulate(ws []Window, idx []int, cfg ScanConfig) (map[int]time.Duration, time.Duration) {
	prio := make([]bool, len(idx))
	for i, wi := range idx {
		prio[i] = ws[wi].Priority
	}
	s := NewScanner(idx, prio, cfg)
	visits := map[int][]time.Duration{}
	seen := map[int]bool{}
	var cycle time.Duration
	step := cfg.Dwell / 4
	cur, _ := s.Step(0, false)
	visits[cur] = append(visits[cur], 0)
	seen[cur] = true
	for t := step; t <= cycleSimulation; t += step {
		w, changed := s.Step(t, false)
		if !changed {
			continue
		}
		visits[w] = append(visits[w], t)
		if !seen[w] {
			seen[w] = true
			if len(seen) == len(idx) {
				cycle = t + cfg.Dwell
			}
		}
	}
	out := map[int]time.Duration{}
	for w, v := range visits {
		if len(v) > 1 {
			out[w] = (v[len(v)-1] - v[0]) / time.Duration(len(v)-1)
		}
	}
	return out, cycle
}
