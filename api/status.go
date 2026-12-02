package api

import (
	"net/http"

	"git.jonis.com.br/jmaurin/fd-airband/engine"
	"git.jonis.com.br/jmaurin/fd-airband/output"
)

// statusBody is GET status: everything the UI header and overview poll.
type statusBody struct {
	Engine  engine.Metrics    `json:"engine"`
	Outputs []output.Status   `json:"outputs"`
	Live    *output.LiveStats `json:"live,omitempty"`
	Watch   watchStatus       `json:"watch"`
}

// watchStatus is the state of the automatic watches.
type watchStatus struct {
	// Emergency: the emergency watch is on.
	Emergency bool `json:"emergency"`
	// Aircraft: the host supplies aircraft positions and the correlation is on.
	Aircraft bool `json:"aircraft"`
	// AircraftSource: the host supplies aircraft positions (false in a standalone receiver).
	AircraftSource bool                   `json:"aircraft_source"`
	RadiusKm       float64                `json:"radius_km"`
	IQSnippets     *output.IQSnippetStats `json:"iq_snippets,omitempty"`
}

// getStatus is polled: engine and router snapshots, all in memory.
func (h *Handler) getStatus(w http.ResponseWriter, _ *http.Request) {
	w2 := h.o.Config.Current().Watch
	b := statusBody{Engine: h.o.Engine.Metrics(), Outputs: h.outputStatus(), Watch: watchStatus{Emergency: w2.EmergencyOn(),
		Aircraft: h.o.Aircraft && w2.AircraftOn(), AircraftSource: h.o.Aircraft, RadiusKm: w2.Radius()}}
	if h.o.Snippets != nil {
		s := h.o.Snippets.Stats()
		b.Watch.IQSnippets = &s
	}
	if h.o.Live != nil {
		s := h.o.Live.Stats()
		b.Live = &s
	}
	writeJSON(w, http.StatusOK, b)
}

func (h *Handler) outputStatus() []output.Status {
	if h.o.Router == nil {
		return []output.Status{}
	}
	return h.o.Router.Status()
}
