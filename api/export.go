package api

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// sectionsOf reads ?sections=channels,settings (empty = the caller's default).
func sectionsOf(r *http.Request) []string {
	var out []string
	for _, s := range strings.Split(r.URL.Query().Get("sections"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// getExport serves the portable document (config.Portable) as a download: ?sections= picks channels, devices,
// settings and outputs (default: channels, settings, outputs). Secrets, pipe outputs and program paths are never in
// it; what was left out is listed in the X-Export-Notes header (JSON) for the interface.
func (h *Handler) getExport(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("format") == "csv" {
		h.writeChannelsCSV(w)
		return
	}
	p, notes, err := config.ExportPortable(h.o.Config.Current(), sectionsOf(r), time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_sections", err.Error())
		return
	}
	if len(notes) > 0 {
		if b, err := json.Marshal(notes); err == nil && len(b) < 4000 {
			w.Header().Set("X-Export-Notes", string(b))
		}
	}
	w.Header().Set("Content-Disposition", `attachment; filename="airband-config-`+time.Now().Format("2006-01-02")+`.json"`)
	writeJSON(w, http.StatusOK, p)
}

// portableReply is the answer of POST import/config.
type portableReply struct {
	Applied bool                  `json:"applied"`
	Report  config.PortableReport `json:"report"`
	Config  *config.Config        `json:"config"`
}

// presentFunc says whether a dongle of a document is plugged in here; nil without a device manager (unknown).
func (h *Handler) presentFunc() func(config.Device) bool {
	m := h.o.Devices
	if m == nil {
		return nil
	}
	snap := m.Snapshot()
	return func(d config.Device) bool {
		if d.Serial == "" {
			return true // a remote receiver or a file: not something to unplug
		}
		for _, e := range snap {
			if e.Info.Serial == d.Serial && e.Info.Driver == d.Driver {
				return true
			}
		}
		return false
	}
}

// postImportConfig reads a portable document (the body, JSON) and merges it into the configuration. Query:
// apply=true saves (default: a dry run that only reports), mode=merge|replace (default merge), sections= (default:
// every section the file holds). 400 bad_document/bad_sections, 409 nothing_to_import, 422 invalid.
func (h *Handler) postImportConfig(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImportBody))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
		return
	}
	var doc config.Portable
	if err := json.Unmarshal(data, &doc); err != nil {
		writeError(w, http.StatusBadRequest, "bad_document", "not a JSON document: "+err.Error())
		return
	}
	if err := config.CheckPortable(&doc); err != nil {
		writeError(w, http.StatusBadRequest, "bad_document", err.Error())
		return
	}
	h.importPortable(w, r, &doc, nil)
}

// importPortable merges doc as the query says (see postImportConfig); extra are notes of the reading step.
func (h *Handler) importPortable(w http.ResponseWriter, r *http.Request, doc *config.Portable, extra []config.ImportNote) {
	q := r.URL.Query()
	mode := q.Get("mode")
	if mode != "" && mode != "merge" && mode != "replace" {
		writeError(w, http.StatusBadRequest, "bad_mode", "mode must be merge or replace")
		return
	}
	opt := config.PortableOptions{Sections: sectionsOf(r), Replace: mode == "replace", Present: h.presentFunc()}
	var rep config.PortableReport
	var err error
	if q.Get("apply") != "true" {
		next := cloneConfig(h.o.Config.Current())
		if rep, err = next.MergePortable(doc, opt); err != nil {
			writeError(w, http.StatusBadRequest, "bad_sections", err.Error())
			return
		}
		next.ApplyDefaults()
		if err := next.Validate(); err != nil {
			writeUpdateError(w, err)
			return
		}
		rep.Notes = append(slices.Clone(extra), rep.Notes...)
		writeJSON(w, http.StatusOK, portableReply{Report: rep, Config: next.Public()})
		return
	}
	next, err := h.o.Config.Update(func(c *config.Config) error {
		var e error
		if rep, e = c.MergePortable(doc, opt); e != nil {
			return &httpError{status: http.StatusBadRequest, code: "bad_sections", msg: e.Error()}
		}
		if !rep.Changed {
			return &httpError{status: http.StatusConflict, code: "nothing_to_import",
				msg: "everything in this document is already configured"}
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
	rep.Notes = append(slices.Clone(extra), rep.Notes...)
	writeJSON(w, http.StatusOK, portableReply{Applied: true, Report: rep, Config: next.Public()})
}

// maxImportBody bounds a portable document (a few hundred channels are about 200 KB).
const maxImportBody = 4 << 20

// writeChannelsCSV serves the channel list as CSV (GET export?format=csv, handled by getExport).
func (h *Handler) writeChannelsCSV(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="airband-channels-`+time.Now().Format("2006-01-02")+`.csv"`)
	_, _ = w.Write(config.ExportChannelsCSV(h.o.Config.Current().Channels))
}

// postImportChannelsCSV reads a channel list from CSV (the body, text/csv or text/plain) and merges it like
// import/config does (same query: apply, mode); only the channel list is touched.
func (h *Handler) postImportChannelsCSV(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImportBody))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
		return
	}
	chs, notes, err := config.ParseChannelsCSV(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_csv", err.Error())
		return
	}
	doc := config.Portable{Format: config.PortableFormat, Version: config.PortableVersion,
		Sections: []string{config.SectionChannels}, Channels: chs}
	h.importPortable(w, r, &doc, notes)
}
