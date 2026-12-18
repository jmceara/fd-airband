package api

import (
	"net/http"
	"time"

	"github.com/jmceara/fd-airband/atis"
)

// ATISFeed is the voted ATIS bulletins (atis.Hub).
type ATISFeed interface {
	Snapshot(now time.Time) []atis.Bulletin
}

// getATIS is polled: the bulletins voted from the transcripts of the channels marked `atis`, from memory.
func (h *Handler) getATIS(w http.ResponseWriter, _ *http.Request) {
	items := []atis.Bulletin{}
	if h.o.ATIS != nil {
		items = h.o.ATIS.Snapshot(time.Now())
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
