package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/calib"
)

// Frequency correction: a one-off measurement on a carrier the operator knows
// (MeasureCarrier, the "calibrate" action) and the slow drift tracking that
// follows the strong carriers the dongle hears anyway.
const (
	// driftChunk: an open transmission gives one drift measurement per this much
	// carrier (a continuous ATIS gives one every 10 s); driftMinCarrier is the
	// shortest that counts.
	driftChunk      = 10 * time.Second
	driftMinCarrier = time.Second
	// driftMaxOffset bounds what tracking may add to the configured correction:
	// more than this means the configured value is wrong, which a calibration fixes.
	driftMaxOffset = 20
)

// Calibration errors.
var (
	ErrDeviceNotRunning = errors.New("engine: the device is not receiving")
	ErrNotTuned         = errors.New("engine: the frequency is not inside the band the device receives now")
	ErrCalibrationBusy  = errors.New("engine: a calibration of this device is already running")
)

// CarrierMeasurement is the result of MeasureCarrier.
type CarrierMeasurement struct {
	Device     string  `json:"device"`
	NearHz     int64   `json:"near_hz"`     // where the search was centred
	MeasuredHz float64 `json:"measured_hz"` // the carrier's frequency as the dongle sees it
	SNRDB      float64 `json:"snr_db"`
	// PPM is the correction in force while measuring (configured + drift tracking).
	PPM int `json:"ppm"`
}

type calRequest struct {
	nearHz int64
	spanHz float64
	reply  chan calReply // buffered 1: the pipeline never waits for the caller
}

type calReply struct {
	cap *calib.Capture
	ppm int
	err error
}

// calRun is a capture in progress (pipeline goroutine only).
type calRun struct {
	req *calRequest
	cap *calib.Capture
}

// MeasureCarrier measures the frequency of the strongest carrier within
// ±spanHz of nearHz as device sees it: about one second of its stream around
// nearHz is captured by the pipeline and analysed here. The frequency must lie
// in the band the device receives now (a scanning dongle that moves away
// during the capture gives ErrNotTuned). spanHz ≤ 0 means calib.DefaultSpanHz.
func (e *Engine) MeasureCarrier(ctx context.Context, device string, nearHz int64, spanHz float64) (CarrierMeasurement, error) {
	if spanHz <= 0 {
		spanHz = calib.DefaultSpanHz
	}
	spanHz = min(spanHz, calib.MaxSpanHz)
	var p *pipeline
	for _, v := range *e.view.Load() {
		if v.id == device && v.p != nil {
			p = v.p
		}
	}
	if p == nil {
		return CarrierMeasurement{}, ErrDeviceNotRunning
	}
	req := &calRequest{nearHz: nearHz, spanHz: spanHz, reply: make(chan calReply, 1)}
	select {
	case p.calC <- req:
	default:
		return CarrierMeasurement{}, ErrCalibrationBusy
	}
	var r calReply
	select {
	case r = <-req.reply:
	case <-p.done:
		return CarrierMeasurement{}, ErrDeviceNotRunning
	case <-ctx.Done():
		return CarrierMeasurement{}, ctx.Err()
	}
	if r.err != nil {
		return CarrierMeasurement{}, r.err
	}
	c, err := calib.FindCarrier(r.cap.Samples(), r.cap.Rate(), spanHz)
	if err != nil {
		return CarrierMeasurement{SNRDB: c.SNRDB}, err
	}
	return CarrierMeasurement{Device: device, NearHz: nearHz, MeasuredHz: float64(nearHz) + c.OffsetHz, SNRDB: c.SNRDB, PPM: r.ppm}, nil
}

// startCal begins a capture requested by MeasureCarrier.
func (p *pipeline) startCal(req *calRequest) {
	if p.cal != nil {
		req.reply <- calReply{err: ErrCalibrationBusy}
		return
	}
	off := float64(req.nearHz - p.tuned)
	if len(p.active) == 0 || p.tuned == 0 || math.Abs(off)+req.spanHz > float64(p.rate)/2*0.9 {
		req.reply <- calReply{err: ErrNotTuned}
		return
	}
	c, err := calib.NewCapture(float64(p.rate), off)
	if err != nil {
		req.reply <- calReply{err: fmt.Errorf("engine: capture: %w", err)}
		return
	}
	p.cal = &calRun{req: req, cap: c}
}

// feedCal adds converted samples to the capture in progress and hands it over when full.
func (p *pipeline) feedCal(cx []complex64) {
	if p.cal.cap.Push(cx) {
		p.cal.req.reply <- calReply{cap: p.cal.cap, ppm: p.ppmApplied}
		p.cal = nil
	}
}

// abortCal ends a capture in progress (the dongle moved or stopped).
func (p *pipeline) abortCal(err error) {
	if p.cal != nil {
		p.cal.req.reply <- calReply{err: err}
		p.cal = nil
	}
}

// driftObs is one transmission's carrier measurement, left by the chain for
// the pipeline goroutine.
type driftObs struct {
	errPPM float64
	dur    time.Duration
	snrDB  float64
}

// trackCarrier accumulates the carrier frequency of an open transmission and
// leaves a measurement when it closes or every driftChunk (runChain: pipeline
// goroutine or the one worker running this chain).
func (p *pipeline) trackCarrier(cs *chanState, open bool, snrDB float64) {
	if cs.warm > 0 {
		return
	}
	if open && snrDB >= calib.DefaultDriftMinSNRDB { // the hang after the carrier dropped is noise: left out
		cs.pp.Add(cs.iq)
		cs.ppSNR += snrDB * float64(len(cs.iq))
	}
	n := cs.pp.Samples()
	if n == 0 || (open && float64(n) < driftChunk.Seconds()*p.chRate) {
		return
	}
	if dur := time.Duration(float64(n) / p.chRate * float64(time.Second)); dur >= driftMinCarrier && cs.freqHz > 0 {
		cs.obs = append(cs.obs, driftObs{errPPM: calib.ErrorPPM(float64(cs.freqHz)+cs.pp.OffsetHz(p.chRate), float64(cs.freqHz)),
			dur: dur, snrDB: cs.ppSNR / float64(n)})
	}
	cs.pp.Reset()
	cs.ppSNR = 0
}

// followDrift feeds the measurements of this block to the tracker and moves the
// correction when the estimate reaches a whole ppm (pipeline goroutine).
func (p *pipeline) followDrift(at time.Time) {
	for _, cs := range p.active {
		for _, o := range cs.obs {
			p.drift.Observe(at, o.errPPM, o.dur, o.snrDB)
		}
		cs.obs = cs.obs[:0]
	}
	est := p.drift.Estimate(at)
	p.driftEst = est
	if math.Abs(est) < 1 {
		return
	}
	step := -int(math.Round(est))
	if next := p.ppmOffset + step; next < -driftMaxOffset || next > driftMaxOffset {
		return
	}
	p.ppmOffset += step
	p.drift.Shift(float64(step))
	p.driftEst = p.drift.Estimate(at)
	p.setPPM(p.devCfg.PPM + p.ppmOffset)
	p.e.logf("airband: device %s follows its drift: correction %d ppm (configured %d)", p.id, p.ppmApplied, p.devCfg.PPM)
	p.e.hub.publish(Event{Kind: EventPPM, Device: p.id, Time: at, PPM: p.ppmApplied, ValueDB: p.driftEst})
}

// setPPM writes the correction to the device.
func (p *pipeline) setPPM(ppm int) {
	if err := p.dev.SetPPM(ppm); err != nil {
		p.e.logf("airband: device %s ppm: %v", p.id, err)
	}
	p.ppmApplied = ppm
	p.rfRebase()
}

// PPMMetrics is a dongle's frequency correction.
type PPMMetrics struct {
	Applied  int  `json:"applied"`  // in force: configured + tracking
	Tracking bool `json:"tracking"` // drift tracking runs
	// DriftPPM is the residual error the tracker estimates now (it moves the correction at ±1 ppm, and
	// follows MeasuredPPM at most 2 ppm a day); MeasuredPPM is the filtered measurement of the carriers
	// heard; Observations the transmissions it used.
	DriftPPM     float64 `json:"drift_ppm"`
	MeasuredPPM  float64 `json:"measured_ppm"`
	Offset       int     `json:"offset"`
	Observations int     `json:"observations"`
}

// ppmMetrics is the correction for DeviceMetrics; false when the driver has none.
func (p *pipeline) ppmMetrics() (PPMMetrics, bool) {
	if !p.m.caps.PPM {
		return PPMMetrics{}, false
	}
	m := PPMMetrics{Applied: p.ppmApplied, Tracking: p.drift != nil, Offset: p.ppmOffset}
	if p.drift != nil {
		m.DriftPPM = round2(p.driftEst)
		m.MeasuredPPM = round2(p.drift.Filtered())
		m.Observations, _ = p.drift.Observations()
	}
	return m, true
}

// round2 rounds to 0.01 (and never gives −0, which JSON would print).
func round2(v float64) float64 { return math.Round(v*100)/100 + 0 }
