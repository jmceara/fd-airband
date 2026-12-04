package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"git.jonis.com.br/jmaurin/fd-airband/activity"
	"git.jonis.com.br/jmaurin/fd-airband/transcribe"
)

// Transcriber is the speech-to-text queue (transcribe.Service).
type Transcriber interface {
	Request(ctx context.Context, id int64) (int, error)
	Status() transcribe.Status
}

// getTranscriptionPresets is GET transcription/presets: the ready-made vocabulary and alert words of every language,
// for the Settings pickers (static, answered from memory).
func (h *Handler) getTranscriptionPresets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"presets": transcribe.Presets()})
}

// postTranscribe queues one transmission for transcription at the operator's request (any channel, never dropped
// for age): 202 {"queued": true, "position": n}.
func (h *Handler) postTranscribe(w http.ResponseWriter, r *http.Request) {
	if h.o.Transcriber == nil {
		writeError(w, http.StatusServiceUnavailable, "no_transcription", "no transcription engine in this receiver")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_id", "the id must be a positive integer")
		return
	}
	pos, err := h.o.Transcriber.Request(r.Context(), id)
	switch {
	case errors.Is(err, transcribe.ErrOff):
		writeError(w, http.StatusConflict, "transcription_off", "transcription is off (Settings)")
	case errors.Is(err, activity.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no transmission with that id")
	case errors.Is(err, transcribe.ErrNoFile):
		writeError(w, http.StatusConflict, "no_recording", "the transmission has no recording")
	case errors.Is(err, transcribe.ErrClip):
		writeError(w, http.StatusUnprocessableEntity, "unsupported", err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	default:
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": true, "position": pos})
	}
}
