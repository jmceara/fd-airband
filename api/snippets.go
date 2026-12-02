package api

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"git.jonis.com.br/jmaurin/fd-airband/output"
)

// getSnippets lists the IQ snippets on disk, newest first (not polled: the
// operator asks for it). 503 when the receiver has no snippet capturer.
func (h *Handler) getSnippets(w http.ResponseWriter, _ *http.Request) {
	if h.o.Snippets == nil {
		writeError(w, http.StatusServiceUnavailable, "no_snippets", "IQ snippets are not available")
		return
	}
	items, err := h.o.Snippets.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	if items == nil {
		items = []output.IQSnippetFile{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "stats": h.o.Snippets.Stats()})
}

// getSnippetFile downloads one snippet (?path= from the list) or its JSON
// sidecar (the same path with .json). Only files inside the snippets
// directory are served.
func (h *Handler) getSnippetFile(w http.ResponseWriter, r *http.Request) {
	if h.o.Snippets == nil {
		writeError(w, http.StatusServiceUnavailable, "no_snippets", "IQ snippets are not available")
		return
	}
	path, err := h.o.Snippets.Resolve(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_path", "path must be a snippet listed by GET iq-snippets")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeError(w, http.StatusNotFound, "not_found", "no such snippet")
			return
		}
		writeError(w, http.StatusInternalServerError, "open_failed", err.Error())
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeError(w, http.StatusNotFound, "not_found", "no such snippet")
		return
	}
	ct := "application/octet-stream"
	if strings.EqualFold(filepath.Ext(path), ".json") {
		ct = "application/json"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(path)+`"`)
	http.ServeContent(w, r, filepath.Base(path), st.ModTime(), f)
}
