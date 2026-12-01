package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/gorilla/websocket"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/output"
)

// subRequest is the client's subscription: {"sub":["twr","app"]};
// a mixer is followed as "mix:<id>".
// An empty list stops the audio and keeps the socket.
type subRequest struct {
	Sub []string `json:"sub"`
}

// subReply confirms a subscription: the chIdx every followed channel carries
// in its frames, ids that are not configured channels, and the codec.
type subReply struct {
	T       string            `json:"t"` // "sub"
	Ch      map[string]uint16 `json:"ch"`
	Unknown []string          `json:"unknown,omitempty"`
	Codec   string            `json:"codec"`
	Max     int               `json:"max"`
}

// liveSource reports whether id is a configured channel or "mix:<mixer id>"
// (a mixer is heard live as its mono downmix).
func liveSource(c *config.Config, id string) bool {
	if m, ok := strings.CutPrefix(id, config.MixerSourcePrefix); ok {
		return slices.ContainsFunc(c.Mixers, func(x config.Mixer) bool { return x.ID == m })
	}
	return slices.ContainsFunc(c.Channels, func(x config.Channel) bool { return x.ID == id })
}

// wsAudio is live listening: each browser follows one or
// several channels at once; frames are binary, the channel is encoded
// only while someone follows it, and a listener that falls behind loses the
// oldest frames (latency over completeness).
func (h *Handler) wsAudio(w http.ResponseWriter, r *http.Request) {
	if h.o.Live == nil {
		writeError(w, http.StatusServiceUnavailable, "no_live_audio", "live audio is not available")
		return
	}
	h.serveWS(w, r, func(ws *wsConn) error {
		l := h.o.Live.Listen()
		defer l.Close()
		for {
			select {
			case <-ws.ctx.Done():
				return nil
			case <-ws.ping.C:
				if err := ws.sendPing(); err != nil {
					return err
				}
			case msg := <-ws.in:
				var req subRequest
				if json.Unmarshal(msg, &req) != nil {
					continue
				}
				var known, unknown []string
				cur := h.o.Config.Current()
				for _, id := range req.Sub {
					if liveSource(cur, id) {
						known = append(known, id)
					} else {
						unknown = append(unknown, id)
					}
				}
				idx := l.Set(known)
				if err := ws.writeJSON(subReply{T: "sub", Ch: idx, Unknown: unknown, Codec: h.o.Live.Codec(),
					Max: output.MaxLiveChannels}); err != nil {
					return err
				}
			case f := <-l.C():
				if err := ws.write(websocket.BinaryMessage, f); err != nil {
					return err
				}
			}
		}
	})
}
