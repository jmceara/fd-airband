package api

import (
	"io"
	"net/http"
	"strings"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/rtlairbandconf"
)

// importRequest is the JSON form of POST import/rtl-airband. The raw .conf
// may also be posted as text/plain with ?apply=true|false.
type importRequest struct {
	Conf  string `json:"conf"`
	Apply bool   `json:"apply"`
}

// importReply shows what the import adds (dry run) or added (apply), what
// did not map, and the resulting configuration (secrets blanked).
type importReply struct {
	Applied bool                `json:"applied"`
	Report  config.ImportReport `json:"report"`
	Config  *config.Config      `json:"config"`
}

// postImportRTLAirband converts an rtl_airband.conf (dongles, channels,
// squelch, mixers, outputs) into our schema, merged into the current
// configuration without replacing anything. By default it is a dry run: the
// reply shows the result and the report; "apply": true saves it.
func (h *Handler) postImportRTLAirband(w http.ResponseWriter, r *http.Request) {
	var req importRequest
	ct := r.Header.Get("Content-Type")
	switch {
	case strings.HasPrefix(ct, "application/json"):
		if !readJSON(w, r, &req) {
			return
		}
	case strings.HasPrefix(ct, "text/plain"):
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
			return
		}
		req.Conf = string(data)
		req.Apply = r.URL.Query().Get("apply") == "true"
	default:
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type",
			"Content-Type must be application/json or text/plain")
		return
	}
	if strings.TrimSpace(req.Conf) == "" {
		writeError(w, http.StatusBadRequest, "empty", "no rtl_airband configuration given")
		return
	}
	rc, err := rtlairbandconf.Parse(req.Conf)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_conf", err.Error())
		return
	}
	var rep config.ImportReport
	if !req.Apply {
		next := cloneConfig(h.o.Config.Current())
		rep = config.ImportRTLAirband(next, rc)
		next.ApplyDefaults()
		if err := next.Validate(); err != nil {
			writeUpdateError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, importReply{Report: rep, Config: next.Public()})
		return
	}
	next, err := h.o.Config.Update(func(c *config.Config) error {
		rep = config.ImportRTLAirband(c, rc)
		if len(rep.Devices)+len(rep.Channels)+len(rep.Mixers)+len(rep.Outputs) == 0 {
			return &httpError{status: http.StatusConflict, code: "nothing_to_import",
				msg: "everything in this configuration is already configured"}
		}
		return nil
	})
	if next == nil {
		writeUpdateError(w, err)
		return
	}
	if err != nil {
		h.o.Logf("airband import: %v", err)
	}
	writeJSON(w, http.StatusOK, importReply{Applied: true, Report: rep, Config: next.Public()})
}
