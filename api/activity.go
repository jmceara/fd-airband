package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jmceara/fd-airband/activity"
)

// getActivity pages, sorts and filters the transmission log in the database.
// Not polled: the Activity screen loads a page on entry and on
// an operator action; new transmissions arrive through ws/events.
//
// Query: channel=twr,app · from, to (RFC 3339 or Unix ms; start in [from,to))
// · min_ms · with_file=1 · has_text=1 · q=<text in the transcript> · aircraft=<hex or callsign prefix> · sort=start|duration|channel|level|snr ·
// order=asc|desc (default desc) · limit (≤ activity.MaxLimit) · offset.
func (h *Handler) getActivity(w http.ResponseWriter, r *http.Request) {
	if h.o.Activity == nil {
		writeError(w, http.StatusServiceUnavailable, "no_activity_log", "the activity log is not available")
		return
	}
	q, msg := parseActivityQuery(r)
	if msg != "" {
		writeError(w, http.StatusBadRequest, "bad_query", msg)
		return
	}
	page, err := h.o.Activity.List(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "query_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": page.Total, "items": page.Items, "limit": q.Limit, "offset": q.Offset})
}

var sortKeys = map[string]bool{"": true, activity.SortStart: true, activity.SortDuration: true,
	activity.SortChannel: true, activity.SortLevel: true, activity.SortSNR: true}

func parseActivityQuery(r *http.Request) (activity.Query, string) {
	v := r.URL.Query()
	q := activity.Query{Sort: v.Get("sort"), Limit: activity.DefaultLimit}
	if !sortKeys[q.Sort] {
		return q, "sort must be start, duration, channel, level or snr"
	}
	switch v.Get("order") {
	case "", "desc":
	case "asc":
		q.Asc = true
	default:
		return q, "order must be asc or desc"
	}
	for _, s := range v["channel"] {
		for _, c := range strings.Split(s, ",") {
			if c = strings.TrimSpace(c); c != "" {
				q.Channels = append(q.Channels, c)
			}
		}
	}
	var ok bool
	if q.From, ok = parseTime(v.Get("from")); !ok {
		return q, "from must be RFC 3339 or Unix milliseconds"
	}
	if q.To, ok = parseTime(v.Get("to")); !ok {
		return q, "to must be RFC 3339 or Unix milliseconds"
	}
	ints := []struct {
		key string
		dst *int
		max int
	}{{"limit", &q.Limit, activity.MaxLimit}, {"offset", &q.Offset, 1 << 30}}
	for _, it := range ints {
		if s := v.Get(it.key); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 {
				return q, it.key + " must be a non-negative integer"
			}
			*it.dst = min(n, it.max)
		}
	}
	if q.Limit == 0 {
		q.Limit = activity.DefaultLimit
	}
	if s := v.Get("min_ms"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return q, "min_ms must be a non-negative integer"
		}
		q.MinDuration = time.Duration(n) * time.Millisecond
	}
	if q.Aircraft = strings.TrimSpace(v.Get("aircraft")); len(q.Aircraft) > 16 {
		return q, "aircraft must be at most 16 characters"
	}
	switch s := v.Get("side"); s {
	case "", "ground", "aircraft", "uncertain":
		q.Side = s
	default:
		return q, "side must be ground, aircraft or uncertain"
	}
	if q.Text = strings.TrimSpace(v.Get("q")); len(q.Text) > 100 {
		return q, "q must be at most 100 characters"
	}
	switch v.Get("has_text") {
	case "", "0", "false":
	case "1", "true":
		q.HasText = true
	default:
		return q, "has_text must be 1 or 0"
	}
	switch v.Get("with_file") {
	case "", "0", "false":
	case "1", "true":
		q.WithFile = true
	default:
		return q, "with_file must be 1 or 0"
	}
	return q, ""
}

func parseTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, true
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.UnixMilli(ms), true
	}
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

// getActivitySummary answers the Activity screen's counters and busy-hours map: totals plus, per channel, the
// transmissions of each hour of the day. Query: channel, from, to (as GET activity) and tz = minutes east of UTC
// of the viewer (default 0, -840..840).
func (h *Handler) getActivitySummary(w http.ResponseWriter, r *http.Request) {
	if h.o.Activity == nil {
		writeError(w, http.StatusServiceUnavailable, "no_activity_log", "the activity log is not available")
		return
	}
	v := r.URL.Query()
	from, ok := parseTime(v.Get("from"))
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_query", "from must be RFC 3339 or Unix milliseconds")
		return
	}
	to, ok := parseTime(v.Get("to"))
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_query", "to must be RFC 3339 or Unix milliseconds")
		return
	}
	tz := 0
	if s := v.Get("tz"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < -840 || n > 840 {
			writeError(w, http.StatusBadRequest, "bad_query", "tz must be minutes east of UTC within -840..840")
			return
		}
		tz = n
	}
	var channels []string
	for _, s := range v["channel"] {
		for _, c := range strings.Split(s, ",") {
			if c = strings.TrimSpace(c); c != "" {
				channels = append(channels, c)
			}
		}
	}
	sum, err := h.o.Activity.Summarize(r.Context(), channels, from, to, tz)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "query_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sum)
}
