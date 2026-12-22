package api

import (
	"net/http"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
)

// detected is one unit the SDR device manager knows.
type detected struct {
	Key        string `json:"key"`
	Driver     string `json:"driver"`
	ID         string `json:"id"`
	Serial     string `json:"serial,omitempty"`
	Name       string `json:"name,omitempty"`
	Tuner      string `json:"tuner,omitempty"`
	Index      int    `json:"index"`
	State      string `json:"state"`
	Owner      string `json:"owner,omitempty"`
	External   bool   `json:"external,omitempty"`
	Duplicate  bool   `json:"duplicate,omitempty"`
	Err        string `json:"err,omitempty"`
	Reconnects int    `json:"reconnects"`
}

// devicesBody is GET devices: configured dongles, their engine counters and,
// with a device manager, every detected unit (claimed, free or held by an
// external program).
type devicesBody struct {
	Configured []config.Device        `json:"configured"`
	Metrics    []engine.DeviceMetrics `json:"metrics"`
	Detected   []detected             `json:"detected"`
	// Managed is true when a device manager scans for dongles: only then does an
	// empty or partial Detected list mean "not plugged in".
	Managed bool `json:"managed"`
}

// getDevices is polled: config, engine and manager snapshots (memory).
func (h *Handler) getDevices(w http.ResponseWriter, _ *http.Request) {
	if h.o.Identity != nil && h.o.Devices != nil {
		h.o.Identity.Reconcile() // a renamed dongle that was replugged: the settings follow its new serial
	}
	b := devicesBody{Configured: h.o.Config.Current().Devices, Metrics: h.o.Engine.Metrics().Devices, Detected: []detected{}}
	if b.Configured == nil {
		b.Configured = []config.Device{}
	}
	if m := h.o.Devices; m != nil {
		b.Managed = true
		for _, e := range m.Snapshot() {
			b.Detected = append(b.Detected, detected{Key: e.Key, Driver: e.Info.Driver, ID: e.Info.ID, Serial: e.Info.Serial,
				Name: e.Info.Name, Tuner: e.Info.Tuner, Index: e.Index, State: e.State.String(), Owner: e.Owner,
				External: e.External, Duplicate: e.Duplicate, Err: e.Err, Reconnects: e.Reconnects})
		}
	}
	writeJSON(w, http.StatusOK, b)
}

// rescanDevices asks the manager for a discovery pass (asynchronous).
func (h *Handler) rescanDevices(w http.ResponseWriter, _ *http.Request) {
	if h.o.Devices == nil {
		writeError(w, http.StatusServiceUnavailable, "no_device_manager", "device discovery is not available in this mode")
		return
	}
	h.o.Devices.Rescan()
	writeJSON(w, http.StatusAccepted, map[string]bool{"rescanning": true})
}
