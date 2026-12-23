package api

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jmceara/fd-airband/audio"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-airband/output"
)

func (r *rig) dial(path string) *websocket.Conn {
	r.t.Helper()
	url := "ws" + strings.TrimPrefix(r.srv.URL, "http") + Prefix + path
	c, res, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		code := 0
		if res != nil {
			code = res.StatusCode
		}
		r.t.Fatalf("dial %s: %v (%d)", path, err, code)
	}
	r.t.Cleanup(func() { c.Close() })
	return c
}

// The end-to-end path: a replayed IQ file through the whole
// receiver (engine → live hub) to a WebSocket client that decodes IMA-ADPCM
// frames back to the 1 kHz tone, while ws/events reports the transmission
// and ws/spectrum shows the dongle.
func TestWS_EndToEnd_IQFileToADPCMOverWebSocket(t *testing.T) {
	r := newRig(t, rigOpts{iq: writeIQ(t)})

	ev := r.dial("ws/events")
	sp := r.dial("ws/spectrum?device=file&width=256&fps=20")
	au := r.dial("ws/audio")
	if err := au.WriteJSON(subRequest{Sub: []string{"twr", "nope"}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for _, c := range []*websocket.Conn{ev, sp, au} {
		_ = c.SetReadDeadline(deadline)
	}

	// Audio: the subscription reply, then frames of twr only.
	var reply subReply
	if typ, msg, err := au.ReadMessage(); err != nil || typ != websocket.TextMessage || json.Unmarshal(msg, &reply) != nil {
		t.Fatalf("sub reply: %v %s", err, msg)
	}
	if _, ok := reply.Ch["twr"]; !ok || len(reply.Unknown) != 1 || reply.Codec != "adpcm" {
		t.Fatalf("reply %+v", reply)
	}
	// Frames are judged one by one (a listener that falls behind loses the
	// oldest frames, so the concatenation is not continuous). The loud ones
	// are the transmission and must carry the tone; quiet ones are the
	// squelch hang and the noise the squelch learns on at start.
	// The lossless replay runs as fast as the CPU allows, so the subscription
	// may land in the middle of a transmission: read on until a later one
	// shows its first frame.
	var share float64
	frames, loud := 0, 0
	sawFirst := false
	for loud < 5 || !sawFirst {
		typ, f, err := au.ReadMessage()
		if err != nil {
			t.Fatalf("audio after %d frames (first-of-transmission seen: %v): %v (engine %+v)", frames, sawFirst, err, r.eng.Metrics().Devices)
		}
		if typ != websocket.BinaryMessage || f[0] != output.LiveFrameVersion || f[1] != output.CodecADPCM ||
			binary.LittleEndian.Uint16(f[2:]) != reply.Ch["twr"] || binary.LittleEndian.Uint16(f[8:]) != 80 {
			t.Fatalf("frame header % x", f[:min(len(f), output.LiveHeaderLen)])
		}
		sawFirst = sawFirst || f[10]&output.LiveFlagFirst != 0
		if f[10]&output.LiveFlagOpen == 0 {
			continue // the closing block
		}
		var d audio.ADPCMDecoder
		d.SetState(audio.ADPCMState{Predictor: int16(binary.LittleEndian.Uint16(f[12:])), Index: f[14]})
		pcm := d.Decode(nil, f[output.LiveHeaderLen:], 2*(len(f)-output.LiveHeaderLen))
		if frames++; loud < 5 && rms(pcm) > 1000 {
			loud++
			share += tonePower(pcm, 1000, 8000) / 5
		}
	}
	if share < 0.9 {
		t.Errorf("decoded audio carries %.0f%% of its power at 1 kHz; want the tone", 100*share)
	}
	if s := r.live.Stats(); len(s.Channels) != 1 || s.Channels[0] != "twr" {
		t.Errorf("live hub encodes %v; want only the followed channel", s.Channels)
	}

	// Events: plan on connect, then a squelch open on twr and level frames.
	var gotPlan, gotOpen, gotLvl bool
	for !(gotPlan && gotOpen && gotLvl) {
		var f map[string]any
		if err := ev.ReadJSON(&f); err != nil {
			t.Fatalf("events: plan %v open %v lvl %v: %v", gotPlan, gotOpen, gotLvl, err)
		}
		switch f["t"] {
		case "plan":
			gotPlan = true
		case "sq":
			gotOpen = gotOpen || (f["ch"] == "twr" && f["open"] == true)
		case "lvl":
			ch, _ := f["ch"].(map[string]any)
			_, ok := ch["twr"]
			gotLvl = gotLvl || (f["dev"] == "file" && ok)
		}
	}

	// Spectrum: binary frame, pooled to the requested width.
	typ, f, err := sp.ReadMessage()
	if err != nil || typ != websocket.BinaryMessage {
		t.Fatalf("spectrum: %v", err)
	}
	bins := int(binary.LittleEndian.Uint32(f[24:]))
	if f[0] != SpectrumVersion || f[1] != SpectrumKind || binary.LittleEndian.Uint16(f[2:]) != 0 ||
		math.Float64frombits(binary.LittleEndian.Uint64(f[8:])) != iqCentre || bins != 256 ||
		len(f) != SpectrumHeaderLen+bins || math.Float32frombits(binary.LittleEndian.Uint32(f[28:])) != -120 {
		t.Fatalf("spectrum header % x (len %d)", f[:SpectrumHeaderLen], len(f))
	}

	// Unsubscribing stops the encoding.
	if err := au.WriteJSON(subRequest{Sub: []string{}}); err != nil {
		t.Fatal(err)
	}
	for time.Now().Before(deadline) {
		if s := r.live.Stats(); len(s.Channels) == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("the channel is still encoded after the last listener left")
}

// tonePower is the share of x's power at freq (single-bin DFT).
func tonePower(x []int16, freq, rate float64) float64 {
	var re, im, total float64
	for i, v := range x {
		a := 2 * math.Pi * freq * float64(i) / rate
		re += float64(v) * math.Cos(a)
		im += float64(v) * math.Sin(a)
		total += float64(v) * float64(v)
	}
	if total == 0 {
		return 0
	}
	return 2 * (re*re + im*im) / (float64(len(x)) * total)
}

func TestWS_SpectrumUnknownDeviceAndAuth(t *testing.T) {
	r := newRig(t, rigOpts{standalone: true})
	url := "ws" + strings.TrimPrefix(r.srv.URL, "http") + Prefix
	if _, res, err := websocket.DefaultDialer.Dial(url+"ws/events", nil); err == nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("events without a session: %v", err)
	}
	r.expect("POST", "auth/setup", passwordBody{Password: "correct horse"}, 200)
	sess := sessionOf(t, r.expect("POST", "auth/login", passwordBody{Password: "correct horse"}, 200))
	hdr := http.Header{"Cookie": {sess.String()}}
	if _, res, err := websocket.DefaultDialer.Dial(url+"ws/spectrum?device=none", hdr); err == nil || res.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown device: %v", err)
	}
	// A cross-site page cannot open the socket with the operator's cookie.
	hdr.Set("Origin", "http://evil.example")
	if _, res, err := websocket.DefaultDialer.Dial(url+"ws/events", hdr); err == nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin: %v", err)
	}
	hdr.Del("Origin")
	c, _, err := websocket.DefaultDialer.Dial(url+"ws/events", hdr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var f map[string]any
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := c.ReadJSON(&f); err != nil || f["t"] != "plan" {
		t.Fatalf("first event %v %v", f, err)
	}
	// Close ends every socket.
	r.h.Close()
	if _, _, err := c.ReadMessage(); err == nil {
		t.Fatal("socket open after Close")
	}
}

func TestEncodeSpectrum_MaxPool(t *testing.T) {
	f := engine.SpectrumFrame{Seq: 7, CentreHz: 1e8, SpanHz: 2e6, Bins: make([]uint8, 1000), NoiseDB: -90}
	f.Bins[333] = 200 // a narrow carrier
	out := encodeSpectrum(nil, &f, 3, 100)
	if len(out) != SpectrumHeaderLen+100 || binary.LittleEndian.Uint16(out[2:]) != 3 || binary.LittleEndian.Uint32(out[4:]) != 7 {
		t.Fatalf("header % x", out[:SpectrumHeaderLen])
	}
	if out[SpectrumHeaderLen+33] != 200 {
		t.Error("the carrier vanished when pooling")
	}
	if full := encodeSpectrum(nil, &f, 0, 4096); len(full) != SpectrumHeaderLen+1000 {
		t.Errorf("never upsampled: %d", len(full))
	}
}

func rms(x []int16) float64 {
	var s float64
	for _, v := range x {
		s += float64(v) * float64(v)
	}
	return math.Sqrt(s / float64(max(len(x), 1)))
}
