package output

import (
	"encoding/binary"
	"math"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/audio"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

func tone(n int, amp float64) []float32 {
	s := make([]float32, n)
	for i := range s {
		s[i] = float32(amp * math.Sin(2*math.Pi*1000*float64(i)/8000))
	}
	return s
}

func liveBlock(ch string, open, first, closed bool, s []float32) engine.AudioBlock {
	return engine.AudioBlock{Channel: ch, Samples: s, Rate: 8000, Open: open, First: first, Closed: closed}
}

func TestLiveHub_EncodesOnlyFollowedOpenChannels(t *testing.T) {
	h := NewLiveHub("adpcm", 8)
	h.Audio(liveBlock("twr", true, true, false, tone(160, 0.5)))
	if h.Stats().Frames != 0 {
		t.Fatal("encoded a channel nobody follows")
	}
	a, b := h.Listen(), h.Listen()
	defer a.Close()
	defer b.Close()
	idx := a.Set([]string{"twr", "app", "twr"})
	if len(idx) != 2 || idx["twr"] == idx["app"] {
		t.Fatalf("indexes %v", idx)
	}
	b.Set([]string{"twr"})
	h.Audio(liveBlock("gnd", true, false, false, tone(160, 0.5)))  // nobody follows gnd
	h.Audio(liveBlock("twr", false, false, false, tone(160, 0.5))) // squelch closed: not sent
	h.Audio(liveBlock("twr", true, true, false, tone(160, 0.5)))
	if got := h.Stats(); got.Frames != 1 || got.Listeners != 2 || len(got.Channels) != 2 {
		t.Fatalf("stats %+v", got)
	}
	fa, fb := <-a.C(), <-b.C()
	if &fa[0] != &fb[0] {
		t.Error("the frame was encoded twice instead of shared")
	}
	if fa[0] != LiveFrameVersion || fa[1] != CodecADPCM || binary.LittleEndian.Uint16(fa[2:]) != idx["twr"] ||
		binary.LittleEndian.Uint16(fa[8:]) != 80 || fa[10] != LiveFlagOpen|LiveFlagFirst || len(fa) != LiveHeaderLen+80 {
		t.Fatalf("header % x (len %d)", fa[:LiveHeaderLen], len(fa))
	}
	b.Close()
	a.Set([]string{"app"})
	h.Audio(liveBlock("twr", true, false, false, tone(160, 0.5)))
	if got := h.Stats(); got.Frames != 1 || got.Listeners != 1 || len(got.Channels) != 1 || got.Channels[0] != "app" {
		t.Fatalf("after unsubscribe %+v", got)
	}
}

// Every frame decodes on its own from the state in its header, so a
// listener joining mid-stream (or after drops) plays at once; an odd block
// keeps its last sample for the next frame (two samples per byte).
func TestLiveHub_FramesDecodeIndependently(t *testing.T) {
	h := NewLiveHub("adpcm", 16)
	l := h.Listen()
	defer l.Close()
	l.Set([]string{"twr"})
	src := tone(8000, 0.4)
	for off := 0; off < len(src); off += 161 {
		h.Audio(liveBlock("twr", true, off == 0, false, src[off:min(off+161, len(src))]))
	}
	var frames [][]byte
	for len(l.C()) > 0 {
		frames = append(frames, <-l.C())
	}
	if l.Dropped() == 0 || len(frames) != 16 {
		t.Fatalf("frames %d dropped %d: want the newest 16 kept", len(frames), l.Dropped())
	}
	ref := audio.ToPCM16(nil, src)
	var sig, noise float64
	pos := 0
	for i, f := range frames {
		seq := int(binary.LittleEndian.Uint32(f[4:]))
		if i > 0 && seq != int(binary.LittleEndian.Uint32(frames[i-1][4:]))+1 {
			t.Fatal("frames out of order")
		}
		var d audio.ADPCMDecoder
		d.SetState(audio.ADPCMState{Predictor: int16(binary.LittleEndian.Uint16(f[12:])), Index: f[14]})
		pcm := d.Decode(nil, f[LiveHeaderLen:], 2*(len(f)-LiveHeaderLen))
		// 161-sample blocks: frame k starts at 161k minus the sample an odd
		// frame index inherited from the previous block.
		pos = seq*161 - (seq & 1)
		for j, v := range pcm {
			if pos+j < len(ref) {
				e := float64(v) - float64(ref[pos+j])
				sig += float64(ref[pos+j]) * float64(ref[pos+j])
				noise += e * e
			}
		}
		if len(pcm)%2 != 0 {
			t.Fatal("odd frame")
		}
	}
	if snr := 10 * math.Log10(sig/noise); snr < 20 {
		t.Errorf("SNR of independently decoded frames %.1f dB", snr)
	}
}

func TestLiveHub_PCM16AndTee(t *testing.T) {
	h := NewLiveHub("pcm16", 4)
	l := h.Listen()
	defer l.Close()
	l.Set([]string{"twr"})
	var other countSink
	Tee{&other, h}.Audio(liveBlock("twr", false, false, true, tone(80, 0.5))) // closing block is sent
	f := <-l.C()
	if f[1] != CodecPCM16 || len(f) != LiveHeaderLen+160 || f[10] != 0 || other.n != 1 {
		t.Fatalf("pcm16 frame % x len %d, tee %d", f[:LiveHeaderLen], len(f), other.n)
	}
	if h.Codec() != "pcm16" {
		t.Error(h.Codec())
	}
}

type countSink struct{ n int }

func (c *countSink) Audio(engine.AudioBlock) { c.n++ }
