package api

import (
	"net/http"
	"strconv"

	"git.jonis.com.br/jmaurin/fd-airband/discover"
)

// discoveryBody is GET discovery: the frequencies heard inside the tuned
// windows that no channel has, worth adding (in memory, cheap to poll).
type discoveryBody struct {
	On      bool             `json:"on"`
	MinHits int              `json:"min_hits"`
	Items   []discover.Entry `json:"items"`
	// Heard is every frequency discovery knows, configured or not (only with ?all=1).
	Heard []discover.Entry `json:"heard,omitempty"`
}

// getDiscovery answers from memory: the engine's book filtered by the configuration in force.
func (h *Handler) getDiscovery(w http.ResponseWriter, r *http.Request) {
	cfg := h.o.Config.Current()
	conf := make([]int64, 0, len(cfg.Channels))
	for _, c := range cfg.Channels {
		conf = append(conf, c.FreqHz)
	}
	all := h.o.Engine.Discovered(h.o.Now())
	b := discoveryBody{On: cfg.Watch.DiscoveryOn(), MinHits: cfg.Watch.MinHits(),
		Items: discover.Suggest(all, conf, cfg.Watch.MinHits())}
	if r.URL.Query().Get("all") == "1" {
		b.Heard = all
	}
	writeJSON(w, http.StatusOK, b)
}

// deleteDiscovery hides one suggestion until the receiver restarts (it is still counted).
func (h *Handler) deleteDiscovery(w http.ResponseWriter, r *http.Request) {
	hz, err := strconv.ParseInt(r.PathValue("freq"), 10, 64)
	if err != nil || hz <= 0 {
		writeError(w, http.StatusBadRequest, "bad_freq", "the frequency must be in Hz")
		return
	}
	if !h.o.Engine.DismissDiscovered(hz) {
		writeError(w, http.StatusNotFound, "not_found", "frequency not heard")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
