package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/remote"
	"github.com/jmceara/fd-sdr/driver/remote/registry"
)

// RemoteProber connects to a remote receiver, reads what it offers and measures the link
// (*registry.Registry in production; tests inject fakes).
type RemoteProber interface {
	Probe(ctx context.Context, s string, o registry.ProbeOptions) (registry.Report, error)
}

// Bounds of POST devices/remote/test: the stream is measured for remoteMeasure after the handshake,
// and the whole test never takes longer than remoteTestTimeout.
const (
	remoteMeasure     = 2 * time.Second
	remoteTestTimeout = 12 * time.Second
)

type remoteTestBody struct {
	URL string `json:"url"`
}

// remoteTestAnswer is what the "Test the connection" button shows. Every address is masked.
type remoteTestAnswer struct {
	URL          string  `json:"url"`
	Driver       string  `json:"driver"`
	Name         string  `json:"name"`
	Tuner        string  `json:"tuner,omitempty"`
	FreqMinHz    int64   `json:"freq_min_hz"`
	FreqMaxHz    int64   `json:"freq_max_hz"`
	SampleRates  []int   `json:"sample_rates,omitempty"`
	Rate         int     `json:"rate"`
	Format       string  `json:"format"`
	SpanHz       int     `json:"span_hz"`
	NeedMbps     float64 `json:"need_mbps"`
	Measured     bool    `json:"measured"`
	MeasuredMbps float64 `json:"measured_mbps"`
	Sustains     bool    `json:"sustains"`
	ReadOnly     bool    `json:"read_only,omitempty"`
}

// postRemoteTest connects to the address given, reports the receiver's model, ranges and stream, and
// whether the network carries it. A receiver this one already uses is not opened a second time (an
// rtl_tcp server takes one client): its card shows the same facts.
func (h *Handler) postRemoteTest(w http.ResponseWriter, r *http.Request) {
	if h.o.Remote == nil {
		writeError(w, http.StatusServiceUnavailable, "no_remote", "remote receivers are not available in this mode")
		return
	}
	var b remoteTestBody
	if !readJSON(w, r, &b) {
		return
	}
	u, err := remote.Parse(b.URL)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "bad_url", err.Error())
		return
	}
	for _, d := range h.o.Config.Current().Devices {
		if !d.Enabled || !engine.IsRemote(d) {
			continue
		}
		if c, err := remote.ParseFor(d.Driver, d.URL); err == nil && c.Driver == u.Driver && c.Addr() == u.Addr() {
			writeError(w, http.StatusConflict, "in_use", "this receiver is already in use here as "+d.ID+": its card shows what it offers")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), remoteTestTimeout)
	defer cancel()
	rep, err := h.o.Remote.Probe(ctx, b.URL, registry.ProbeOptions{Measure: remoteMeasure})
	if err != nil {
		msg := remote.Mask(err.Error())
		h.o.Logf("airband: remote test %s: %s", u, msg)
		status, code := http.StatusBadGateway, "unreachable"
		switch {
		case errors.Is(err, driver.ErrUnavailable):
			status, code = http.StatusUnprocessableEntity, "unavailable"
		case errors.Is(err, driver.ErrBusy):
			status, code = http.StatusConflict, "busy"
		}
		writeError(w, status, code, msg)
		return
	}
	writeJSON(w, http.StatusOK, remoteTestAnswer{URL: rep.URL, Driver: rep.Driver, Name: rep.Info.Name, Tuner: rep.Info.Tuner,
		FreqMinHz: rep.Caps.FreqMinHz, FreqMaxHz: rep.Caps.FreqMaxHz, SampleRates: rep.Caps.SampleRates, Rate: rep.Rate,
		Format: rep.Format.String(), SpanHz: rep.SpanHz, NeedMbps: rep.NeedMbps, Measured: rep.Measured,
		MeasuredMbps: rep.MeasuredMbps, Sustains: rep.Sustains, ReadOnly: rep.ReadOnly})
}
