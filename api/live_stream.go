package api

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"regexp"
	"time"

	"github.com/jmceara/fd-airband/opus"
	"github.com/jmceara/fd-airband/output"
)

// Live listening as one endless audio file: the server mixes the followed
// channels, silence included, so a plain <audio> element can play it. A phone
// then treats the page as a media player and keeps the sound with the screen
// off or the browser in the background, with no script running.

const (
	maxLiveStreams  = 16
	liveStreamChunk = 100 * time.Millisecond
	liveOpusKbps    = 48
)

var liveStreamID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// liveSpec is what a stream plays: the "s" parameter of GET live/stream and
// the body of POST live/stream/{sid}.
type liveSpec struct {
	Sub []struct {
		ID   string  `json:"id"`
		Gain float64 `json:"gain"`
		Pan  float64 `json:"pan"`
		Prio bool    `json:"prio"`
	} `json:"sub"`
	Duck float64 `json:"duck"`
}

type liveStream struct {
	cancel context.CancelFunc
	update chan liveSpec // holds the latest spec only
}

// offer replaces the pending spec; the caller holds h.wsMu (one writer).
func (s *liveStream) offer(spec liveSpec) {
	select {
	case <-s.update:
	default:
	}
	s.update <- spec
}

// postLiveStream changes what a running stream plays.
func (h *Handler) postLiveStream(w http.ResponseWriter, r *http.Request) {
	var spec liveSpec
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, wsReadLimit)).Decode(&spec) != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON")
		return
	}
	h.wsMu.Lock()
	s := h.streams[r.PathValue("sid")]
	if s != nil {
		s.offer(spec)
	}
	h.wsMu.Unlock()
	if s == nil {
		writeError(w, http.StatusNotFound, "no_stream", "no such stream")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// addStream registers a stream under sid, ending an older one of that name.
func (h *Handler) addStream(sid string, s *liveStream) bool {
	h.wsMu.Lock()
	defer h.wsMu.Unlock()
	old := h.streams[sid]
	if h.wsClosed || (old == nil && len(h.streams) >= maxLiveStreams) {
		return false
	}
	if old != nil {
		old.cancel()
	}
	if h.streams == nil {
		h.streams = map[string]*liveStream{}
	}
	h.streams[sid] = s
	h.wg.Add(1)
	return true
}

func (h *Handler) removeStream(sid string, s *liveStream) {
	h.wsMu.Lock()
	if h.streams[sid] == s {
		delete(h.streams, sid)
	}
	h.wsMu.Unlock()
	h.wg.Done()
}

// getLiveStream answers with audio until the client goes away: Ogg Opus when
// asked for (fmt=ogg) and libopus is there, else 16-bit WAV.
func (h *Handler) getLiveStream(w http.ResponseWriter, r *http.Request) {
	if h.o.Live == nil {
		writeError(w, http.StatusServiceUnavailable, "no_live_audio", "live audio is not available")
		return
	}
	q := r.URL.Query()
	sid := q.Get("sid")
	var spec liveSpec
	if !liveStreamID.MatchString(sid) || len(q.Get("s")) > wsReadLimit || json.Unmarshal([]byte(q.Get("s")), &spec) != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "sid and s are required")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s := &liveStream{cancel: cancel, update: make(chan liveSpec, 1)}
	if !h.addStream(sid, s) {
		writeError(w, http.StatusServiceUnavailable, "busy", "no more live streams")
		return
	}
	defer h.removeStream(sid, s)

	l := h.o.Live.Listen()
	defer l.Close()
	mix := output.NewLiveMix()
	apply := func(spec liveSpec) {
		cur := h.o.Config.Current()
		var ids []string
		for _, c := range spec.Sub {
			if liveSource(cur, c.ID) {
				ids = append(ids, c.ID)
			}
		}
		idx := l.Set(ids)
		in := map[uint16]output.LiveMixInput{}
		for _, c := range spec.Sub {
			if i, ok := idx[c.ID]; ok {
				in[i] = output.LiveMixInput{Gain: max(0, min(1, c.Gain)), Pan: c.Pan, Priority: c.Prio}
			}
		}
		mix.Set(in, spec.Duck)
	}
	apply(spec)

	rc := http.NewResponseController(w)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	var ogg *opus.Stream
	if q.Get("fmt") == "ogg" {
		// the headers go out with the first page; without libopus the answer is WAV, which every browser plays
		w.Header().Set("Content-Type", "audio/ogg")
		if enc, err := opus.NewStream(w, output.LiveMixRate, 2, liveOpusKbps, 5); err == nil {
			ogg = enc
			defer ogg.Close()
		}
	}
	if ogg == nil {
		w.Header().Set("Content-Type", "audio/wav")
		_ = rc.SetWriteDeadline(time.Now().Add(wsWriteWait))
		if _, err := w.Write(endlessWAVHeader(output.LiveMixRate, 2)); err != nil {
			return
		}
	}

	tick := time.NewTicker(liveStreamChunk)
	defer tick.Stop()
	start, sent := time.Now(), 0
	var pcm []int16
	var raw []byte
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.ctx.Done():
			return
		case spec := <-s.update:
			apply(spec)
		case f := <-l.C():
			mix.Push(f)
		case <-tick.C:
			due := int(time.Since(start).Seconds()*output.LiveMixRate) - sent
			if due > output.LiveMixRate { // the client stalled: do not send a backlog
				start, sent, due = time.Now(), 0, output.LiveMixRate/10
			}
			if due <= 0 {
				continue
			}
			sent += due
			if cap(pcm) < 2*due {
				pcm = make([]int16, 2*due)
			}
			pcm = pcm[:2*due]
			mix.Mix(pcm)
			_ = rc.SetWriteDeadline(time.Now().Add(wsWriteWait))
			var err error
			if ogg != nil {
				if err = ogg.Write(pcm); err == nil {
					err = ogg.Flush()
				}
			} else {
				raw = raw[:0]
				for _, v := range pcm {
					raw = binary.LittleEndian.AppendUint16(raw, uint16(v))
				}
				_, err = w.Write(raw)
			}
			if err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}

// endlessWAVHeader is a PCM16 WAV header declaring the largest possible data
// chunk: players read it until the connection ends.
func endlessWAVHeader(rate, channels int) []byte {
	le := binary.LittleEndian
	b := append([]byte("RIFF"), 0xff, 0xff, 0xff, 0xff)
	b = append(b, "WAVEfmt "...)
	b = le.AppendUint32(b, 16)
	b = le.AppendUint16(b, 1) // PCM
	b = le.AppendUint16(b, uint16(channels))
	b = le.AppendUint32(b, uint32(rate))
	b = le.AppendUint32(b, uint32(rate*channels*2))
	b = le.AppendUint16(b, uint16(channels*2))
	b = le.AppendUint16(b, 16)
	b = append(b, "data"...)
	return le.AppendUint32(b, 0xffffffff-36)
}
