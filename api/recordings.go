package api

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"git.jonis.com.br/jmaurin/fd-airband/activity"
)

// Recordings are addressed by the activity row that links them
// (recordings/{id} = activity id): the client never sends a path. A file is
// served or deleted only when it lies inside the directory of a configured
// file output, so a tampered database row cannot reach the rest of the disk.

// recordingOf resolves the file of activity row id, or answers and returns "".
func (h *Handler) recordingOf(w http.ResponseWriter, r *http.Request) (activity.Entry, string) {
	if h.o.Activity == nil {
		writeError(w, http.StatusServiceUnavailable, "no_activity_log", "the activity log is not available")
		return activity.Entry{}, ""
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_id", "id must be an activity row id")
		return activity.Entry{}, ""
	}
	e, err := h.o.Activity.Get(r.Context(), id)
	switch {
	case errors.Is(err, activity.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such transmission")
		return e, ""
	case err != nil:
		writeError(w, http.StatusInternalServerError, "query_failed", err.Error())
		return e, ""
	case e.File == "":
		writeError(w, http.StatusNotFound, "no_recording", "this transmission has no recording")
		return e, ""
	}
	if !h.inRecordingDir(e.File) {
		writeError(w, http.StatusForbidden, "outside_recordings", "the file is outside every recordings directory")
		return e, ""
	}
	return e, e.File
}

// inRecordingDir: path is inside a configured file output's directory.
func (h *Handler) inRecordingDir(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	for _, dir := range h.o.RecordingDirs {
		if insideDir(dir, abs) {
			return true
		}
	}
	for _, o := range h.o.Config.Current().Outputs {
		if o.Type != "file" || o.File == nil {
			continue
		}
		dir := o.File.Dir
		if !filepath.IsAbs(dir) && h.o.BaseDir != "" {
			dir = filepath.Join(h.o.BaseDir, dir)
		}
		if insideDir(dir, abs) {
			return true
		}
	}
	return false
}

// insideDir: abs lies strictly inside dir.
func insideDir(dir, abs string) bool {
	root, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, abs)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel)
}

// recordingType is the media type of a recording, from its extension.
func recordingType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ogg", ".opus":
		return "audio/ogg"
	case ".mp3":
		return "audio/mpeg"
	}
	return "audio/wav"
}

// getRecording streams the recording (Range requests supported, for seeking).
func (h *Handler) getRecording(w http.ResponseWriter, r *http.Request) {
	_, path := h.recordingOf(w, r)
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			_, _ = h.o.Activity.ClearFile(r.Context(), path)
			writeError(w, http.StatusNotFound, "no_recording", "the recording no longer exists")
			return
		}
		writeError(w, http.StatusInternalServerError, "open_failed", err.Error())
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeError(w, http.StatusInternalServerError, "open_failed", "not a file")
		return
	}
	w.Header().Set("Content-Type", recordingType(path))
	w.Header().Set("Content-Disposition", `inline; filename="`+filepath.Base(path)+`"`)
	http.ServeContent(w, r, filepath.Base(path), st.ModTime(), f)
}

// deleteRecording removes the file and unlinks it from the log (the
// transmission row stays).
func (h *Handler) deleteRecording(w http.ResponseWriter, r *http.Request) {
	_, path := h.recordingOf(w, r)
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	if _, err := h.o.Activity.ClearFile(r.Context(), path); err != nil {
		writeError(w, http.StatusInternalServerError, "unlink_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
