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
}

// getStatus is polled: engine and router snapshots, all in memory.
func (h *Handler) getStatus(w http.ResponseWriter, _ *http.Request) {
	b := statusBody{Engine: h.o.Engine.Metrics(), Outputs: h.outputStatus()}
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
