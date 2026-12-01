package api

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"sync"

	"git.jonis.com.br/jmaurin/fd-airband/eeprom"
	"git.jonis.com.br/jmaurin/fd-sdr/device"
)

// SerialWriter gives an RTL-SDR dongle its own serial (eeprom.Writer runs rtl_eeprom).
type SerialWriter interface {
	Available() bool
	SetSerial(ctx context.Context, index int, serial, backupDir string) (eeprom.Result, error)
}

type serialBody struct {
	Key    string `json:"key"`
	Serial string `json:"serial"`
}

type serialAnswer struct {
	eeprom.Result
	Replug bool `json:"replug"`
}

// serialMu: one EEPROM write at a time (each takes a few seconds).
var serialMu sync.Mutex

// setDeviceSerial writes a new serial into the EEPROM of a free RTL-SDR the
// manager lists. Only a unit nobody holds is written: the receiver
// never opens a unit whose serial another one shares, nor one it has not been
// told to use, so rtl_eeprom gets the USB device to itself.
func (h *Handler) setDeviceSerial(w http.ResponseWriter, r *http.Request) {
	m := h.o.Devices
	if m == nil {
		writeError(w, http.StatusServiceUnavailable, "no_device_manager", "device discovery is not available in this mode")
		return
	}
	if h.o.Serials == nil || !h.o.Serials.Available() {
		writeError(w, http.StatusServiceUnavailable, "no_tool", eeprom.ErrNoTool.Error())
		return
	}
	var b serialBody
	if !readJSON(w, r, &b) {
		return
	}
	if !eeprom.ValidSerial(b.Serial) {
		writeError(w, http.StatusUnprocessableEntity, "bad_serial", eeprom.ErrBadSerial.Error())
		return
	}
	en, ok := m.Get(b.Key)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such device")
		return
	}
	if en.Info.Driver != "rtlsdr" {
		writeError(w, http.StatusUnprocessableEntity, "not_rtlsdr", "only RTL-SDR dongles have a writable serial here")
		return
	}
	if en.Owner != "" || en.External || en.State != device.Detected {
		writeError(w, http.StatusConflict, "in_use", "the dongle is in use: stop using it (or close the other program) first")
		return
	}
	for _, other := range m.Snapshot() {
		if other.Key != en.Key && other.Info.Driver == "rtlsdr" && other.Info.Serial == b.Serial {
			writeError(w, http.StatusConflict, "serial_taken", "another dongle already has this serial")
			return
		}
	}
	serialMu.Lock()
	defer serialMu.Unlock()
	res, err := h.o.Serials.SetSerial(r.Context(), en.Index, b.Serial, filepath.Join(h.o.BaseDir, "eeprom-backup"))
	if err != nil {
		code, status := "failed", http.StatusInternalServerError
		if errors.Is(err, eeprom.ErrNoTool) {
			code, status = "no_tool", http.StatusServiceUnavailable
		}
		h.o.Logf("airband: serial of %s not written: %v", en.Key, err)
		writeError(w, status, code, err.Error())
		return
	}
	h.o.Logf("airband: dongle %s (index %d) serial %q -> %q, EEPROM backup %s", en.Key, en.Index, res.Old, res.Serial, res.Backup)
	m.Rescan()
	writeJSON(w, http.StatusOK, serialAnswer{Result: res, Replug: res.Old != res.Serial})
}
