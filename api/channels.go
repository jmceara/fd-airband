package api

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// channelItem is one channel of GET channels: its configuration and, when
// the plan covers it, its live state.
type channelItem struct {
	config.Channel
	Live *engine.ChannelMetrics `json:"live,omitempty"`
	// Emergency: an emergency watch channel with the watch on (its openings alert and are always recorded).
	Emergency bool `json:"emergency,omitempty"`
}

// getChannels is polled: config (memory) joined with engine metrics.
func (h *Handler) getChannels(w http.ResponseWriter, _ *http.Request) {
	cfg := h.o.Config.Current()
	m := h.o.Engine.Metrics()
	byID := make(map[string]*engine.ChannelMetrics, len(m.Channels))
	for i := range m.Channels {
		byID[m.Channels[i].ID] = &m.Channels[i]
	}
	items := make([]channelItem, 0, len(cfg.Channels))
	for _, c := range sortedChannels(cfg.Channels) {
		items = append(items, channelItem{Channel: c, Live: byID[c.ID], Emergency: c.WatchOn() && cfg.Watch.EmergencyOn()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// sortedChannels returns chs ordered by frequency, then name (the label, else the id; case ignored), then id. The
// file keeps the order of creation; every list shown to a person is in this order.
func sortedChannels(chs []config.Channel) []config.Channel {
	out := slices.Clone(chs)
	name := func(c config.Channel) string { return strings.ToLower(cmp.Or(c.Label, c.ID)) }
	slices.SortStableFunc(out, func(a, b config.Channel) int {
		return cmp.Or(cmp.Compare(a.FreqHz, b.FreqHz), strings.Compare(name(a), name(b)), strings.Compare(a.ID, b.ID))
	})
	return out
}

func (h *Handler) postChannel(w http.ResponseWriter, r *http.Request) {
	var in config.Channel
	if !readJSON(w, r, &in) {
		return
	}
	h.updateAndAnswer(w, http.StatusCreated, func(c *config.Config) error {
		if slices.ContainsFunc(c.Channels, func(x config.Channel) bool { return x.ID == in.ID }) {
			return &httpError{status: http.StatusConflict, code: "exists", msg: "channel " + in.ID + " already exists"}
		}
		c.Channels = append(c.Channels, in)
		return nil
	}, func(c *config.Config) any { return findChannel(c, in.ID) })
}

func (h *Handler) putChannel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in config.Channel
	if !readJSON(w, r, &in) {
		return
	}
	if in.ID == "" {
		in.ID = id
	}
	if in.ID != id {
		writeError(w, http.StatusBadRequest, "id_mismatch", "the body id must match the path (ids are not renamed)")
		return
	}
	h.updateAndAnswer(w, http.StatusOK, func(c *config.Config) error {
		i := slices.IndexFunc(c.Channels, func(x config.Channel) bool { return x.ID == id })
		if i < 0 {
			return errNotFound("channel " + id)
		}
		c.Channels[i] = in
		return nil
	}, func(c *config.Config) any { return findChannel(c, id) })
}

// deleteChannel removes the channel and every reference to it (output
// sources, mixer inputs, transcription), so the result stays valid.
func (h *Handler) deleteChannel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.updateAndAnswer(w, http.StatusNoContent, func(c *config.Config) error {
		i := slices.IndexFunc(c.Channels, func(x config.Channel) bool { return x.ID == id })
		if i < 0 {
			return errNotFound("channel " + id)
		}
		c.Channels = slices.Delete(c.Channels, i, i+1)
		for k := range c.Outputs {
			c.Outputs[k].Sources = slices.DeleteFunc(c.Outputs[k].Sources, func(s string) bool { return s == id })
		}
		for k := range c.Mixers {
			c.Mixers[k].Inputs = slices.DeleteFunc(c.Mixers[k].Inputs, func(in config.MixerInput) bool { return in.Ch == id })
		}
		// A mixer left without inputs goes too, with the routes to it.
		var gone []string
		c.Mixers = slices.DeleteFunc(c.Mixers, func(m config.Mixer) bool {
			if len(m.Inputs) == 0 {
				gone = append(gone, "mix:"+m.ID)
				return true
			}
			return false
		})
		for k := range c.Outputs {
			c.Outputs[k].Sources = slices.DeleteFunc(c.Outputs[k].Sources, func(s string) bool {
				return strings.HasPrefix(s, "mix:") && slices.Contains(gone, s)
			})
		}
		c.Transcription.Channels = slices.DeleteFunc(c.Transcription.Channels, func(s string) bool { return s == id })
		return nil
	}, nil)
}

func findChannel(c *config.Config, id string) any {
	for _, x := range c.Channels {
		if x.ID == id {
			return x
		}
	}
	return nil
}

// updateAndAnswer runs a config change and answers with status and body(new)
// (body nil: no content). An apply failure after the save is logged, not
// reported as a failed request: the change is in force in the file.
func (h *Handler) updateAndAnswer(w http.ResponseWriter, status int, fn func(*config.Config) error, body func(*config.Config) any) {
	next, err := h.o.Config.Update(fn)
	if next == nil {
		writeUpdateError(w, err)
		return
	}
	if err != nil {
		h.o.Logf("airband: config saved, apply failed: %v", err)
	}
	if body == nil || status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	writeJSON(w, status, body(next))
}
