package api

import (
	"io"
	"net/http"
	"strings"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// configBody is GET/PUT config: the document with every secret blanked, and
// which secrets are set. Secrets are write-only: a PUT that leaves one empty
// keeps the stored value; the admin password hash is changed only through
// the auth routes.
type configBody struct {
	Config     *config.Config `json:"config"`
	SecretsSet []string       `json:"secrets_set"` // e.g. "outputs.ice.icecast.password"
}

func publicConfig(c *config.Config) configBody {
	b := configBody{Config: c.Public(), SecretsSet: []string{}}
	for _, o := range c.Outputs {
		if o.Icecast != nil && o.Icecast.Password != "" {
			b.SecretsSet = append(b.SecretsSet, "outputs."+o.ID+".icecast.password")
		}
	}
	if c.Web.Auth.PasswordHash != "" {
		b.SecretsSet = append(b.SecretsSet, "web.auth.password")
	}
	return b
}

// getConfig is served from memory.
func (h *Handler) getConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, publicConfig(h.o.Config.Current()))
}

// putConfig replaces the whole document (strict decode, migration, defaults
// and validation as for the file).
func (h *Handler) putConfig(w http.ResponseWriter, r *http.Request) {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_body", err.Error())
		return
	}
	in, err := config.Decode(data)
	if err != nil {
		if _, ok := err.(*config.ValidationError); ok {
			writeUpdateError(w, err)
			return
		}
		writeError(w, http.StatusBadRequest, "bad_json", err.Error())
		return
	}
	next, err := h.o.Config.Update(func(c *config.Config) error {
		keepSecrets(in, c)
		*c = *in
		return nil
	})
	if next == nil {
		writeUpdateError(w, err)
		return
	}
	if err != nil {
		h.o.Logf("airband: config saved, apply failed: %v", err)
	}
	writeJSON(w, http.StatusOK, publicConfig(next))
}

// keepSecrets copies into in the secrets it leaves empty from cur (same
// output id and type), and always the admin password hash.
func keepSecrets(in, cur *config.Config) {
	in.Web.Auth.PasswordHash = cur.Web.Auth.PasswordHash
	for i := range in.Outputs {
		keepOutputSecret(&in.Outputs[i], cur)
	}
}

func keepOutputSecret(o *config.Output, cur *config.Config) {
	if o.Icecast == nil || o.Icecast.Password != "" {
		return
	}
	for _, c := range cur.Outputs {
		if c.ID == o.ID && c.Icecast != nil {
			o.Icecast.Password = c.Icecast.Password
			return
		}
	}
}
