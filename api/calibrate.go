package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/calib"
	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// calibrateTimeout bounds one measurement (about one second of stream).
const calibrateTimeout = 10 * time.Second

// maxNearOffsetHz is how far from the known frequency the operator may point:
// 100 ppm at 500 MHz.
const maxNearOffsetHz = 50_000

type calibrateBody struct {
	Device    string  `json:"device"`
	NominalHz int64   `json:"nominal_hz"`
	NearHz    int64   `json:"near_hz"`
	SpanHz    float64 `json:"span_hz"`
	Apply     bool    `json:"apply"`
}

type calibrateAnswer struct {
	Device     string  `json:"device"`
	NominalHz  int64   `json:"nominal_hz"`
	MeasuredHz float64 `json:"measured_hz"`
	OffsetHz   float64 `json:"offset_hz"`
	ErrorPPM   float64 `json:"error_ppm"`
	SNRDB      float64 `json:"snr_db"`
	PPMBefore  int     `json:"ppm_before"` // in force while measuring (configured + drift tracking)
	PPM        int     `json:"ppm"`        // the correction that cancels the error
	CanApply   bool    `json:"can_apply"`  // the driver takes a frequency correction
	Applied    bool    `json:"applied"`
}

// postCalibratePPM measures the frequency error of a device on a carrier whose
// frequency the operator knows (an ATIS, a VOLMET) and, with apply, writes the
// correction into the device's configuration.
func (h *Handler) postCalibratePPM(w http.ResponseWriter, r *http.Request) {
	var b calibrateBody
	if !readJSON(w, r, &b) {
		return
	}
	if b.NominalHz < 1_000_000 || b.NominalHz > 6_000_000_000 {
		writeError(w, http.StatusBadRequest, "bad_frequency", "nominal_hz: the carrier's known frequency in Hz")
		return
	}
	if b.NearHz == 0 {
		b.NearHz = b.NominalHz
	}
	if d := b.NearHz - b.NominalHz; d > maxNearOffsetHz || d < -maxNearOffsetHz {
		writeError(w, http.StatusBadRequest, "bad_frequency", "near_hz must be within 50 kHz of nominal_hz")
		return
	}
	if b.SpanHz < 0 || b.SpanHz > calib.MaxSpanHz {
		writeError(w, http.StatusBadRequest, "bad_span", "span_hz must be within 0..20000")
		return
	}
	met := h.o.Engine.Metrics()
	if b.Device == "" {
		var running []string
		for _, d := range met.Devices {
			if d.State == engine.StateRunning {
				running = append(running, d.ID)
			}
		}
		if len(running) != 1 {
			writeError(w, http.StatusBadRequest, "device_required", "say which device to calibrate")
			return
		}
		b.Device = running[0]
	}
	canApply := false
	for _, d := range met.Devices {
		if d.ID == b.Device && d.Caps != nil {
			canApply = d.Caps.PPM
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), calibrateTimeout)
	defer cancel()
	m, err := h.o.Engine.MeasureCarrier(ctx, b.Device, b.NearHz, b.SpanHz)
	if err != nil {
		writeCalibrateError(w, err)
		return
	}
	errPPM := calib.ErrorPPM(m.MeasuredHz, float64(b.NominalHz))
	ans := calibrateAnswer{Device: b.Device, NominalHz: b.NominalHz, MeasuredHz: math.Round(m.MeasuredHz*10) / 10,
		OffsetHz: math.Round((m.MeasuredHz-float64(b.NominalHz))*10) / 10, ErrorPPM: math.Round(errPPM*100) / 100,
		SNRDB: math.Round(m.SNRDB*10) / 10, PPMBefore: m.PPM, PPM: int(math.Round(calib.Correction(float64(m.PPM), errPPM))),
		CanApply: canApply}
	if b.Apply {
		if !canApply {
			writeError(w, http.StatusConflict, "ppm_unsupported", "this device takes no frequency correction")
			return
		}
		if _, err := setDevicePPM(h.o.Config, b.Device, ans.PPM); err != nil {
			writeUpdateError(w, err)
			return
		}
		ans.Applied = true
	}
	writeJSON(w, http.StatusOK, ans)
}

// setDevicePPM writes a device's configured correction (drift tracking starts over from it).
func setDevicePPM(s *ConfigStore, id string, ppm int) (*config.Config, error) {
	next, err := s.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == id {
				c.Devices[i].PPM = ppm
				return nil
			}
		}
		return errNotFound("device")
	})
	if next != nil {
		return next, nil // saved; an apply error is the engine's to log
	}
	return nil, err
}

func writeCalibrateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, engine.ErrDeviceNotRunning):
		writeError(w, http.StatusConflict, "not_running", "the device is not receiving")
	case errors.Is(err, engine.ErrNotTuned):
		writeError(w, http.StatusConflict, "not_tuned", "the frequency is not in the band the device receives now (a scanning device may have moved on: try again, or pick a carrier in a fixed window)")
	case errors.Is(err, engine.ErrCalibrationBusy):
		writeError(w, http.StatusConflict, "busy", "a calibration of this device is already running")
	case errors.Is(err, calib.ErrNoCarrier):
		writeError(w, http.StatusUnprocessableEntity, "no_carrier", "no carrier stands out of the noise there: pick a frequency while it is on the air")
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "timeout", "the device delivered no samples in time")
	default:
		writeError(w, http.StatusInternalServerError, "failed", err.Error())
	}
}
