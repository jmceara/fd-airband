package api

import (
	"net/http"
	"slices"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/output"
)

// outputItem is one output of GET outputs: configuration (password blanked),
// whether its password is set, and its live status from the router.
type outputItem struct {
	config.Output
	PasswordSet bool           `json:"password_set,omitempty"`
	Status      *output.Status `json:"status,omitempty"`
}

func publicOutput(o config.Output, st *output.Status) outputItem {
	it := outputItem{Output: o, Status: st}
	if o.Icecast != nil {
		ic := *o.Icecast
		it.PasswordSet = ic.Password != ""
		ic.Password = ""
		it.Icecast = &ic
	}
	return it
}

// getOutputs is polled: config (memory) joined with Router.Status (memory).
func (h *Handler) getOutputs(w http.ResponseWriter, _ *http.Request) {
	cfg := h.o.Config.Current()
	st := h.outputStatus()
	items := make([]outputItem, 0, len(cfg.Outputs))
	for _, o := range cfg.Outputs {
		var s *output.Status
		if i := slices.IndexFunc(st, func(x output.Status) bool { return x.ID == o.ID }); i >= 0 {
			s = &st[i]
		}
		items = append(items, publicOutput(o, s))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) answerOutput(c *config.Config, id string) any {
	for _, o := range c.Outputs {
		if o.ID == id {
			return publicOutput(o, nil)
		}
	}
	return nil
}

func (h *Handler) postOutput(w http.ResponseWriter, r *http.Request) {
	var in config.Output
	if !readJSON(w, r, &in) {
		return
	}
	h.updateAndAnswer(w, http.StatusCreated, func(c *config.Config) error {
		if slices.ContainsFunc(c.Outputs, func(x config.Output) bool { return x.ID == in.ID }) {
			return &httpError{status: http.StatusConflict, code: "exists", msg: "output " + in.ID + " already exists"}
		}
		c.Outputs = append(c.Outputs, in)
		return nil
	}, func(c *config.Config) any { return h.answerOutput(c, in.ID) })
}

// putOutput replaces an output; an empty password keeps the stored one
// (write-only secret).
func (h *Handler) putOutput(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in config.Output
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
		i := slices.IndexFunc(c.Outputs, func(x config.Output) bool { return x.ID == id })
		if i < 0 {
			return errNotFound("output " + id)
		}
		keepOutputSecret(&in, c)
		c.Outputs[i] = in
		return nil
	}, func(c *config.Config) any { return h.answerOutput(c, id) })
}

func (h *Handler) deleteOutput(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.updateAndAnswer(w, http.StatusNoContent, func(c *config.Config) error {
		i := slices.IndexFunc(c.Outputs, func(x config.Output) bool { return x.ID == id })
		if i < 0 {
			return errNotFound("output " + id)
		}
		c.Outputs = slices.Delete(c.Outputs, i, i+1)
		return nil
	}, nil)
}
