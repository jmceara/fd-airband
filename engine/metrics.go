package engine

import (
	"slices"
	"time"

	"github.com/jmceara/fd-airband/planner"
	"github.com/jmceara/fd-sdr/driver/remote"
)

// StageLoad is the share of real time each stage costs: busy time ÷ stream
// time (0.05 = 5 % of one core for this dongle). Above 1 the dongle cannot
// keep up.
type StageLoad struct {
	Convert    float64 `json:"convert"`
	Channelize float64 `json:"channelize"`
	Chains     float64 `json:"chains"`
	Total      float64 `json:"total"`
}

// DeviceMetrics is one dongle's counters.
type DeviceMetrics struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	Err        string `json:"err,omitempty"`
	Opens      int    `json:"opens"`
	SampleRate int    `json:"sample_rate,omitempty"`
	CentreHz   int64  `json:"centre_hz,omitempty"`
	Mode       string `json:"mode,omitempty"` // fixed, scan, idle
	Window     int    `json:"window"`         // plan window tuned, −1 none
	Blocks     uint64 `json:"blocks"`         // received from the driver
	Dropped    uint64 `json:"dropped"`        // ring full: lost before processing
	Gaps       uint64 `json:"gaps"`           // blocks the driver itself lost (Seq gaps)
	Discarded  uint64 `json:"discarded"`      // settling / previous-window blocks
	Retunes    uint64 `json:"retunes"`
	// Retune is what a window change costs (absent before the first measured retune): see RetuneStats.
	Retune     *RetuneStats `json:"retune,omitempty"`
	QueueDepth int          `json:"queue_depth"`
	QueueCap   int          `json:"queue_cap"`
	StreamS    float64      `json:"stream_s"` // stream time received
	Load       StageLoad    `json:"load"`
	LatencyMs  float64      `json:"latency_ms"` // push → processed, moving average
	LatencyMax float64      `json:"latency_max_ms"`
	Spectrum   uint64       `json:"spectrum_frames"` // computed (only while watched)
	// Caps is what the open driver reported (nil while the device is not open); the Devices screen
	// follows it.
	Caps *DeviceCaps `json:"caps,omitempty"`
	// IQ is what the IQ corrector measured; absent for drivers that correct by themselves (Airspy)
	// and before the first block.
	IQ *IQMetrics `json:"iq,omitempty"`
	// Gain is how the gain is controlled (absent before the device opens); PPM the frequency correction in
	// force and the drift tracking (absent when the driver has no correction).
	Gain *GainMetrics `json:"gain,omitempty"`
	PPM  *PPMMetrics  `json:"ppm,omitempty"`
	// RF is the noise-floor watch of the window tuned now (absent with watch.rf_health off or before its first
	// complete bucket).
	RF *RFState `json:"rf,omitempty"`
	// Link is the network judgement of a remote receiver (absent for local dongles): what arrives against
	// what the stream needs, the blocks lost on the way, and Slow when the network does not carry it.
	Link *remote.LinkState `json:"link,omitempty"`
}

// IQMetrics is the IQ corrector's state. It keeps measuring while switched off, so the offset it would
// remove stays visible.
type IQMetrics struct {
	On        bool    `json:"on"`         // iq_correction in effect
	DCDBFS    float64 `json:"dc_dbfs"`    // measured DC offset, dB full scale (the centre line's level)
	GainRatio float64 `json:"gain_ratio"` // Q/I amplitude ratio (1 = balanced)
	PhaseDeg  float64 `json:"phase_deg"`  // I/Q phase error (0 = orthogonal)
}

// DeviceCaps is the part of driver.Capabilities the UI needs, plus the antenna-feed read-back.
type DeviceCaps struct {
	BiasTee       bool `json:"bias_tee"`        // the feed can be switched
	BiasTeeLocked bool `json:"bias_tee_locked"` // forced on (RTL-SDR Blog EEPROM): shown on and disabled
	BiasTeeRead   bool `json:"bias_tee_read"`   // the driver can read the state back (driver.BiasTeeReader)
	// BiasTeeOn is the state read back from the hardware after the last settings write; nil when the
	// driver cannot read it (librtlsdr) or the read failed.
	BiasTeeOn   *bool     `json:"bias_tee_on,omitempty"`
	AutoGain    bool      `json:"auto_gain"`
	GainsDB     []float64 `json:"gains_db,omitempty"`
	PPM         bool      `json:"ppm"`
	SampleRates []int     `json:"sample_rates,omitempty"`
	// Remote marks a receiver on another machine; MaxSpanHz is then the band its stream shows (the planner
	// gives it only the windows that fit).
	Remote    bool `json:"remote,omitempty"`
	MaxSpanHz int  `json:"max_span_hz,omitempty"`
}

// ChannelMetrics is one channel's state.
type ChannelMetrics struct {
	ID            string  `json:"id"`
	State         string  `json:"state"` // live, scan, uncovered (plan)
	Device        string  `json:"device,omitempty"`
	Live          bool    `json:"live"`    // its window is tuned now
	Covered       bool    `json:"covered"` // fits the tuned window
	Open          bool    `json:"open"`
	LevelDB       float64 `json:"level_db"`
	SNRDB         float64 `json:"snr_db"`
	NoiseDB       float64 `json:"noise_db"`
	ThresholdDB   float64 `json:"threshold_db"`
	Transmissions uint64  `json:"transmissions"`
	AudioSamples  uint64  `json:"audio_samples"`
	// VAD: voice-activity detection judges the openings; NoVoice counts the ones it dropped.
	VAD     bool   `json:"vad,omitempty"`
	NoVoice uint64 `json:"no_voice,omitempty"`
	// RF is the channel's noise-floor watch (fixed windows only; absent with watch.rf_health off).
	RF *RFState `json:"rf,omitempty"`
	// Branch is the dongle heard now on a diversity channel; Branches every dongle receiving it (absent: one).
	Branch   string          `json:"branch,omitempty"`
	Branches []BranchMetrics `json:"branches,omitempty"`
}

// Metrics is the engine's state for GET status (in memory, cheap to poll).
type Metrics struct {
	UptimeS       float64          `json:"uptime_s"`
	Workers       int              `json:"workers"`
	PlanMode      string           `json:"plan_mode"`
	Devices       []DeviceMetrics  `json:"devices"`
	Channels      []ChannelMetrics `json:"channels"`
	EventsDropped uint64           `json:"events_dropped"`
}

// Metrics returns a snapshot.
func (e *Engine) Metrics() Metrics {
	plan := e.Plan()
	out := Metrics{UptimeS: time.Since(e.start).Seconds(), Workers: e.o.Workers, PlanMode: plan.Mode,
		Devices: []DeviceMetrics{}, Channels: []ChannelMetrics{}, EventsDropped: e.hub.dropped.Load()}
	byDev := map[string]map[string]ChannelMetrics{}
	for _, v := range *e.view.Load() {
		d := DeviceMetrics{ID: v.id, State: v.state, Err: v.err, Opens: v.opens, Window: -1}
		if p := v.p; p != nil {
			m := &p.m
			d.SampleRate = p.rate
			d.Blocks, d.Dropped, d.Gaps = m.blocks.Load(), m.dropped.Load(), m.gaps.Load()
			d.Discarded, d.Retunes, d.Spectrum = m.discarded.Load(), m.retunes.Load(), m.specFrames.Load()
			d.Retune = m.retune.snapshot()
			d.QueueDepth, d.QueueCap = len(p.ring), m.queueCap
			m.mu.Lock()
			d.CentreHz, d.Window, d.Mode = m.centre, m.window, m.mode
			d.StreamS = m.streamNs.Seconds()
			if d.StreamS > 0 {
				d.Load = StageLoad{Convert: m.convert.Seconds() / d.StreamS, Channelize: m.channelize.Seconds() / d.StreamS,
					Chains: m.chains.Seconds() / d.StreamS}
				d.Load.Total = d.Load.Convert + d.Load.Channelize + d.Load.Chains
			}
			d.LatencyMs, d.LatencyMax = m.latAvg*1e3, float64(m.latMax)/float64(time.Millisecond)
			if m.capsSet {
				c := m.caps
				c.GainsDB = slices.Clone(c.GainsDB)
				c.SampleRates = slices.Clone(c.SampleRates)
				if m.biasKnown {
					on := m.biasOn
					c.BiasTeeOn = &on
				}
				d.Caps = &c
			}
			if m.iq != nil {
				q := *m.iq
				d.IQ = &q
			}
			if m.gain.Mode != "" {
				g := m.gain
				d.Gain = &g
			}
			if m.ppmSet {
				q := m.ppm
				d.PPM = &q
			}
			if m.rf != nil {
				q := *m.rf
				d.RF = &q
			}
			if p.link != nil {
				q := p.link.state()
				d.Link = &q
			}
			chs := make(map[string]ChannelMetrics, len(m.channels))
			for k, c := range m.channels {
				chs[k] = c
			}
			m.mu.Unlock()
			byDev[v.id] = chs
		}
		out.Devices = append(out.Devices, d)
	}
	for _, cp := range plan.Channels {
		c := ChannelMetrics{ID: cp.ID, State: cp.State, Device: cp.Device, LevelDB: -200, SNRDB: 0, NoiseDB: -200}
		if got, ok := byDev[cp.Device][cp.ID]; ok {
			got.State = cp.State
			c = got
		}
		if d := e.divOf(cp.ID); d != nil && len(cp.Branches) > 1 {
			act, brs, tx, nv := d.metrics()
			if got, ok := byDev[act][cp.ID]; ok { // levels and squelch of the branch heard
				got.State = cp.State
				c = got
			}
			c.Branch, c.Branches, c.Transmissions, c.NoVoice, c.VAD = act, brs, tx, nv, d.vadOn()
		}
		if cp.State == planner.StateUncovered {
			c.Live, c.Covered, c.Open = false, false, false
		}
		out.Channels = append(out.Channels, c)
	}
	slices.SortFunc(out.Channels, func(a, b ChannelMetrics) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		}
		return 0
	})
	return out
}
