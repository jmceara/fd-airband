package api

import "net/http"

// identity serves devices/identity/…: the rename of a dongle's EEPROM identity, done by package eeprom of the SDR
// library (GET status, POST check, POST apply, POST verify). The login of this API covers it like every other route.
func (h *Handler) identity(w http.ResponseWriter, r *http.Request) {
	if h.ident == nil {
		writeError(w, http.StatusServiceUnavailable, "no_identity", "renaming a dongle is not available in this mode")
		return
	}
	h.ident.ServeHTTP(w, r)
}
