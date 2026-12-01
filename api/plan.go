package api

import "net/http"

// getPlan is polled: the engine's current plan (atomic load).
func (h *Handler) getPlan(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.o.Engine.Plan())
}
