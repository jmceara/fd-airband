package output

import (
	"encoding/binary"
	"slices"
	"sync"
	"sync/atomic"

	"git.jonis.com.br/jmaurin/fd-airband/audio"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// Live-audio frame constants.
const (
	LiveFrameVersion = 1
	LiveHeaderLen    = 16
	CodecADPCM       = 1
	CodecPCM16       = 2

	LiveFlagOpen  = 1 << 0 // squelch open at the end of the block
	LiveFlagFirst = 1 << 1 // first block of a transmission

	// DefaultLiveQueue is the frames waiting for one listener; when full the
	// oldest is dropped (latency beats completeness for live audio).
	DefaultLiveQueue = 32
	// MaxLiveChannels bounds the channels one listener may follow at once.
	MaxLiveChannels = 16
)

// LiveHub is live listening in the browser: not an output,
// always available, no recording and no Icecast. Each Listener follows one or
// several channels; a channel is encoded only while at least one listener
// follows it, once per block, and the same frame is handed to every listener
// of that channel. Only blocks with the squelch open (plus the block that
// closes a transmission) are sent, so an idle channel costs no bandwidth.
//
// LiveHub is an engine.AudioSink; combine it with the Router through Tee.
type LiveHub struct {
	codec  atomic.Uint32
	queue  int
	table  atomic.Pointer[map[string]*liveChan] // channels with listeners
	frames atomic.Uint64                        // frames encoded

	mu        sync.Mutex
	chans     map[string]*liveChan
	idx       map[string]uint16 // stable index per channel id (frame chIdx)
	listeners map[*Listener]struct{}
}

type liveChan struct {
	id  string
	idx uint16
	ls  atomic.Pointer[[]*Listener]

	mu   sync.Mutex // encoder state (Audio is in order per channel; this guards a re-subscribe race)
	enc  audio.ADPCMEncoder
	seq  uint32
	pcm  []int16
	mono []float32 // downmix of a stereo (mixer) block
	// odd: an ADPCM frame carries an even sample count (two per byte), so an
	// odd block's last sample waits for the next block.
	odd    int16
	hasOdd bool
}

var _ engine.AudioSink = (*LiveHub)(nil)

// NewLiveHub returns a hub encoding codec ("adpcm", the default, or "pcm16");
// queue bounds each listener's backlog (default DefaultLiveQueue).
func NewLiveHub(codec string, queue int) *LiveHub {
	if queue <= 0 {
		queue = DefaultLiveQueue
	}
	h := &LiveHub{queue: queue, chans: map[string]*liveChan{}, idx: map[string]uint16{},
		listeners: map[*Listener]struct{}{}}
	h.SetCodec(codec)
	empty := map[string]*liveChan{}
	h.table.Store(&empty)
	return h
}

// SetCodec switches the codec of the next frames (config audio.stream_codec).
func (h *LiveHub) SetCodec(codec string) {
	if codec == "pcm16" {
		h.codec.Store(CodecPCM16)
	} else {
		h.codec.Store(CodecADPCM)
	}
}

// Codec returns the codec name in use.
func (h *LiveHub) Codec() string {
	if h.codec.Load() == CodecPCM16 {
		return "pcm16"
	}
	return "adpcm"
}

// LiveStats is the hub's state for GET status.
type LiveStats struct {
	Codec     string   `json:"codec"`
	Listeners int      `json:"listeners"`
	Channels  []string `json:"channels"` // being encoded now
	Frames    uint64   `json:"frames"`
}

// Stats returns a snapshot (in memory).
func (h *LiveHub) Stats() LiveStats {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := LiveStats{Codec: h.Codec(), Listeners: len(h.listeners), Channels: []string{}, Frames: h.frames.Load()}
	for id := range h.chans {
		s.Channels = append(s.Channels, id)
	}
	slices.Sort(s.Channels)
	return s
}

// Listener is one browser's subscription.
type Listener struct {
	h       *LiveHub
	c       chan []byte
	dropped atomic.Uint64
	subs    []string // under h.mu
	closed  bool     // under h.mu
}

// Listen returns a listener following nothing yet; call Set.
func (h *LiveHub) Listen() *Listener {
	l := &Listener{h: h, c: make(chan []byte, h.queue)}
	h.mu.Lock()
	h.listeners[l] = struct{}{}
	h.mu.Unlock()
	return l
}

// C delivers encoded frames. Frames are shared between
// listeners: read-only. C is never closed.
func (l *Listener) C() <-chan []byte { return l.c }

// Dropped counts frames lost because the listener fell behind.
func (l *Listener) Dropped() uint64 { return l.dropped.Load() }

// Set replaces the followed channels (at most MaxLiveChannels, duplicates
// ignored) and returns the chIdx each one carries in its frames.
func (l *Listener) Set(ids []string) map[string]uint16 {
	want := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" && !slices.Contains(want, id) && len(want) < MaxLiveChannels {
			want = append(want, id)
		}
	}
	h := l.h
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]uint16, len(want))
	if l.closed {
		return out
	}
	for _, id := range l.subs {
		if !slices.Contains(want, id) {
			h.removeLocked(id, l)
		}
	}
	for _, id := range want {
		if !slices.Contains(l.subs, id) {
			h.addLocked(id, l)
		}
		out[id] = h.idx[id]
	}
	l.subs = want
	h.publishLocked()
	return out
}

// Close ends the subscription (idempotent).
func (l *Listener) Close() {
	h := l.h
	h.mu.Lock()
	defer h.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	for _, id := range l.subs {
		h.removeLocked(id, l)
	}
	l.subs = nil
	delete(h.listeners, l)
	h.publishLocked()
}

func (h *LiveHub) addLocked(id string, l *Listener) {
	lc := h.chans[id]
	if lc == nil {
		ix, ok := h.idx[id]
		if !ok {
			ix = uint16(len(h.idx))
			h.idx[id] = ix
		}
		lc = &liveChan{id: id, idx: ix}
		empty := []*Listener{}
		lc.ls.Store(&empty)
		h.chans[id] = lc
	}
	ls := append(slices.Clone(*lc.ls.Load()), l)
	lc.ls.Store(&ls)
}

func (h *LiveHub) removeLocked(id string, l *Listener) {
	lc := h.chans[id]
	if lc == nil {
		return
	}
	ls := slices.DeleteFunc(slices.Clone(*lc.ls.Load()), func(x *Listener) bool { return x == l })
	lc.ls.Store(&ls)
	if len(ls) == 0 {
		delete(h.chans, id)
	}
}

func (h *LiveHub) publishLocked() {
	t := make(map[string]*liveChan, len(h.chans))
	for k, v := range h.chans {
		t[k] = v
	}
	h.table.Store(&t)
}

// Wants reports whether a listener follows source (Demand).
func (h *LiveHub) Wants(source string) bool {
	lc := (*h.table.Load())[source]
	return lc != nil && len(*lc.ls.Load()) > 0
}

// Audio encodes a block of a followed channel (or mixer, "mix:<id>", sent
// as its mono downmix: the browser pans on its own) and hands it to its
// listeners. A channel nobody follows costs one map lookup.
func (h *LiveHub) Audio(a engine.AudioBlock) {
	lc := (*h.table.Load())[a.Channel]
	if lc == nil || (!a.Open && !a.Closed) {
		return
	}
	ls := *lc.ls.Load()
	if len(ls) == 0 {
		return
	}
	codec := h.codec.Load()
	lc.mu.Lock()
	samples := a.Samples
	if a.Channels == 2 {
		lc.mono = audio.Downmix(lc.mono, a.Samples)
		samples = lc.mono
	}
	lc.pcm = lc.pcm[:0]
	if lc.hasOdd {
		lc.pcm, lc.hasOdd = append(lc.pcm, lc.odd), false
	}
	lc.pcm = audio.ToPCM16(lc.pcm, samples)
	if codec == CodecADPCM && len(lc.pcm)&1 == 1 {
		lc.odd, lc.hasOdd = lc.pcm[len(lc.pcm)-1], true
		lc.pcm = lc.pcm[:len(lc.pcm)-1]
	}
	n := len(lc.pcm)
	size := LiveHeaderLen + 2*n
	if codec == CodecADPCM {
		size = LiveHeaderLen + audio.ADPCMEncodedLen(n)
	}
	f := make([]byte, LiveHeaderLen, size)
	f[0], f[1] = LiveFrameVersion, byte(codec)
	binary.LittleEndian.PutUint16(f[2:], lc.idx)
	binary.LittleEndian.PutUint32(f[4:], lc.seq)
	binary.LittleEndian.PutUint16(f[8:], uint16(a.Rate/100))
	var flags byte
	if a.Open {
		flags |= LiveFlagOpen
	}
	if a.First {
		flags |= LiveFlagFirst
	}
	f[10] = flags
	if codec == CodecADPCM {
		st := lc.enc.State()
		binary.LittleEndian.PutUint16(f[12:], uint16(st.Predictor))
		f[14] = byte(st.Index)
		f = lc.enc.Encode(f, lc.pcm)
	} else {
		for _, s := range lc.pcm {
			f = binary.LittleEndian.AppendUint16(f, uint16(s))
		}
	}
	lc.seq++
	lc.mu.Unlock()
	h.frames.Add(1)
	for _, l := range ls {
		l.offer(f)
	}
}

// offer queues f without blocking, dropping the oldest frame when full.
func (l *Listener) offer(f []byte) {
	select {
	case l.c <- f:
		return
	default:
	}
	select {
	case <-l.c:
		l.dropped.Add(1)
	default:
	}
	select {
	case l.c <- f:
	default:
		l.dropped.Add(1)
	}
}

// Tee hands every block to each sink in order (Router, LiveHub, …).
type Tee []engine.AudioSink

// Audio calls every sink.
func (t Tee) Audio(a engine.AudioBlock) {
	for _, s := range t {
		s.Audio(a)
	}
}
