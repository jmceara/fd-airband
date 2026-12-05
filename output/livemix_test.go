package output

import (
	"encoding/binary"
	"testing"
)

func pcmFrame(idx uint16, rate, n int, v int16) []byte {
	f := make([]byte, LiveHeaderLen)
	f[0], f[1] = LiveFrameVersion, CodecPCM16
	binary.LittleEndian.PutUint16(f[2:], idx)
	binary.LittleEndian.PutUint16(f[8:], uint16(rate/100))
	f[10] = LiveFlagOpen
	for range n {
		f = binary.LittleEndian.AppendUint16(f, uint16(v))
	}
	return f
}

func peak(s []int16) (l, r int) {
	for i := 0; i+1 < len(s); i += 2 {
		l, r = max(l, int(s[i])), max(r, int(s[i+1]))
	}
	return l, r
}

func TestLiveMixSilentUntilAudioThenPansAndGoesSilentAgain(t *testing.T) {
	m := NewLiveMix()
	m.Set(map[uint16]LiveMixInput{3: {Gain: 1, Pan: -1}}, 12)
	out := make([]int16, 3200)
	m.Mix(out)
	if l, r := peak(out); l != 0 || r != 0 {
		t.Fatalf("not silent: %d %d", l, r)
	}
	m.Push(pcmFrame(3, 8000, 2400, 10000)) // 0.3 s
	m.Push(pcmFrame(9, 8000, 2400, 10000)) // not followed: ignored
	m.Mix(out)
	if l, r := peak(out); l < 8500 || r != 0 {
		t.Fatalf("panned left: %d %d", l, r)
	}
	for range 5 {
		m.Mix(out)
	}
	if l, _ := peak(out); l != 0 {
		t.Fatalf("not silent after the queue ran dry: %d", l)
	}
}

func TestLiveMixPriorityDucksTheOthers(t *testing.T) {
	m := NewLiveMix()
	m.Set(map[uint16]LiveMixInput{1: {Gain: 1, Pan: -1}, 2: {Gain: 1, Pan: 1, Priority: true}}, 20)
	out := make([]int16, 3200)
	for range 4 {
		for range 2 {
			m.Push(pcmFrame(1, 16000, 1600, 10000))
			m.Push(pcmFrame(2, 16000, 1600, 10000))
		}
		m.Mix(out)
	}
	if l, r := peak(out); r < 8500 || l > 2000 {
		t.Fatalf("ducking: left %d right %d", l, r)
	}
}
