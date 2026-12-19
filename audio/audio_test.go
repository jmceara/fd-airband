package audio

import (
	"github.com/jmceara/fd-airband/internal/testtmp"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// voiceLike is a deterministic voice-band test signal: the harmonics of a
// 140 Hz fundamental up to 3.4 kHz, shaped like the
// long-term average speech spectrum — flat to 500 Hz, then −8 dB per octave —
// under a 3 Hz syllable envelope; peak ≈ 0.7 FS. A flat-spectrum or high tone
// is not what ADPCM is fed: at 8 kHz IMA reaches ~34 dB on a 300 Hz tone but
// only ~17 dB on a 2 kHz one (prediction gain falls with frequency).
func voiceLike(n, rate int) []int16 {
	type partial struct{ f, a, ph float64 }
	var ps []partial
	var sum float64
	for k := 1; 140*float64(k) <= 3400; k++ {
		f := 140 * float64(k)
		a := 1.0
		if f > 500 {
			a = math.Pow(10, -8*math.Log2(f/500)/20)
		}
		ps = append(ps, partial{f, a, float64(k*k) * 2.399})
		sum += a
	}
	out := make([]int16, n)
	for i := range out {
		t := float64(i) / float64(rate)
		env := 0.55 + 0.45*math.Sin(2*math.Pi*3*t)
		var v float64
		for _, p := range ps {
			v += p.a * math.Sin(2*math.Pi*p.f*t+p.ph)
		}
		out[i] = int16(0.7 * env * v / sum * 32767)
	}
	return out
}

func snrDB(ref, got []int16) float64 {
	var sig, noise float64
	for i := range ref {
		d := float64(ref[i]) - float64(got[i])
		sig += float64(ref[i]) * float64(ref[i])
		noise += d * d
	}
	return 10 * math.Log10(sig/noise)
}

func TestADPCMRoundTripSNR(t *testing.T) {
	for _, rate := range []int{8000, 16000} {
		pcm := voiceLike(rate*2, rate)
		var enc ADPCMEncoder
		var dec ADPCMDecoder
		var got []int16
		// 20 ms blocks, each decoded from the state its header would carry.
		blk := rate / 50
		for off := 0; off < len(pcm); off += blk {
			st := enc.State()
			b := enc.Encode(nil, pcm[off:off+blk])
			if len(b) != ADPCMEncodedLen(blk) {
				t.Fatalf("block len %d, want %d", len(b), ADPCMEncodedLen(blk))
			}
			dec.SetState(st)
			got = dec.Decode(got, b, blk)
			if dec.State() != enc.State() {
				t.Fatalf("decoder state %+v diverged from encoder %+v", dec.State(), enc.State())
			}
		}
		// Skip the first 10 ms: the step index starts at 0 and needs a few
		// samples to adapt (the IMA codec's attack).
		skip := rate / 100
		if snr := snrDB(pcm[skip:], got[skip:]); snr < 25 {
			t.Errorf("rate %d: SNR %.1f dB < 25 dB", rate, snr)
		} else {
			t.Logf("rate %d: SNR %.1f dB", rate, snr)
		}
	}
}

// A listener joining mid-stream decodes from the frame's header state alone.
func TestADPCMJoinMidStream(t *testing.T) {
	pcm := voiceLike(8000, 8000)
	var enc ADPCMEncoder
	full := enc.Encode(nil, pcm[:4000])
	st := enc.State()
	tail := enc.Encode(nil, pcm[4000:])
	var a, b ADPCMDecoder
	all := a.Decode(nil, append(full, tail...), len(pcm))
	b.SetState(st)
	part := b.Decode(nil, tail, 4000)
	for i := range part {
		if part[i] != all[4000+i] {
			t.Fatalf("sample %d: joined %d, continuous %d", i, part[i], all[4000+i])
		}
	}
}

func TestADPCMOddCountAndClip(t *testing.T) {
	var enc ADPCMEncoder
	b := enc.Encode(nil, []int16{32767, -32768, 32767})
	if len(b) != 2 || b[1]&0xf0 != 0 {
		t.Fatalf("odd count: %x", b)
	}
	var dec ADPCMDecoder
	if got := dec.Decode(nil, b, 10); len(got) != 4 {
		t.Fatalf("decode clipped to %d, want 4", len(got))
	}
	// Full-scale square wave: the predictor must clamp, never wrap.
	sq := make([]int16, 400)
	for i := range sq {
		sq[i] = 32767
		if i/20%2 == 1 {
			sq[i] = -32768
		}
	}
	enc.Reset()
	dec.SetState(ADPCMState{})
	out := dec.Decode(nil, enc.Encode(nil, sq), len(sq))
	for i := 100; i < len(out); i++ {
		if i%20 > 10 && (sq[i] > 0) != (out[i] > 0) {
			t.Fatalf("sample %d: %d for input %d (wrapped?)", i, out[i], sq[i])
		}
	}
}

func TestWAVWriteRead(t *testing.T) {
	p := filepath.Join(testtmp.Dir(t), "a.wav")
	w, err := CreateWAV(p, 8000)
	if err != nil {
		t.Fatal(err)
	}
	in := []float32{0, 0.5, -0.5, 1.2, -1.2}
	if err := w.WriteFloat(in); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteFloat(in[:2]); err != nil {
		t.Fatal(err)
	}
	if w.Samples() != 7 {
		t.Fatalf("samples %d", w.Samples())
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateWAV(p, 8000); err == nil {
		t.Fatal("CreateWAV overwrote an existing file")
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rate, pcm, err := ReadWAV(f)
	if err != nil {
		t.Fatal(err)
	}
	want := []int16{0, 16384, -16384, 32767, -32768, 0, 16384}
	if rate != 8000 || len(pcm) != len(want) {
		t.Fatalf("rate %d len %d", rate, len(pcm))
	}
	for i := range want {
		if pcm[i] != want[i] {
			t.Fatalf("sample %d: %d want %d", i, pcm[i], want[i])
		}
	}
	if st, _ := os.Stat(p); st.Size() != WAVHeaderLen+14 {
		t.Fatalf("size %d", st.Size())
	}
}

func TestToPCM16(t *testing.T) {
	got := ToPCM16(nil, []float32{0, 1, -1, 2, -2, 0.5})
	want := []int16{0, 32767, -32767, 32767, -32768, 16384}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%d: %d want %d", i, got[i], want[i])
		}
	}
}

func BenchmarkADPCMEncode(b *testing.B) {
	pcm := voiceLike(160, 8000)
	var enc ADPCMEncoder
	dst := make([]byte, 0, 80)
	b.SetBytes(int64(2 * len(pcm)))
	for b.Loop() {
		dst = enc.Encode(dst[:0], pcm)
	}
}

// pulseTrain is the voiceLike spectrum with every harmonic in phase: a raw
// glottal pulse train, the worst transient case for IMA's step adaptation.
func pulseTrain(n, rate int) []int16 {
	out := make([]int16, n)
	var sum float64
	for k := 1; 140*k <= 3400; k++ {
		sum += harmonicGain(140 * float64(k))
	}
	for i := range out {
		t := float64(i) / float64(rate)
		var v float64
		for k := 1; 140*k <= 3400; k++ {
			f := 140 * float64(k)
			v += harmonicGain(f) * math.Cos(2*math.Pi*f*t)
		}
		out[i] = int16(0.7 * v / sum * 32767)
	}
	return out
}

func harmonicGain(f float64) float64 {
	if f <= 500 {
		return 1
	}
	return math.Pow(10, -8*math.Log2(f/500)/20)
}

// The lookahead code choice must beat the reference IMA encoder clearly on
// transients (regression guard for bestCode).
func TestADPCMLookaheadBeatsReferenceOnTransients(t *testing.T) {
	pcm := pulseTrain(16000, 8000)
	var pred int32
	var idx int
	ref := make([]byte, (len(pcm)+1)/2)
	for i, s := range pcm {
		c := encodeSample(int32(s), &pred, &idx)
		if i&1 == 0 {
			ref[i/2] = c
		} else {
			ref[i/2] |= c << 4
		}
	}
	var d1, d2 ADPCMDecoder
	refOut := d1.Decode(nil, ref, len(pcm))
	var enc ADPCMEncoder
	laOut := d2.Decode(nil, enc.Encode(nil, pcm), len(pcm))
	r, l := snrDB(pcm[80:], refOut[80:]), snrDB(pcm[80:], laOut[80:])
	t.Logf("pulse train 8 kHz: reference %.1f dB, lookahead %.1f dB", r, l)
	if l < 15 || l < r+2 {
		t.Errorf("lookahead %.1f dB, reference %.1f dB: want ≥ 15 and ≥ reference + 2", l, r)
	}
}
