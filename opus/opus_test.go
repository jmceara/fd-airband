package opus

import (
	"bytes"
	"math"
	"os"
	"testing"
)

func needLib(t *testing.T) {
	t.Helper()
	if err := Available(); err != nil {
		t.Skipf("libopus not available here (%v): this test runs where it is installed (a Linux receiver, a PC with opus.dll)", err)
	}
}

// One second of a 1 kHz tone at 16 kHz becomes 50 packets of 20 ms in a
// valid Ogg Opus stream whose last granule covers the audio.
func TestStream_EncodesATone(t *testing.T) {
	needLib(t)
	var buf bytes.Buffer
	s, err := NewStream(&buf, 16000, 1, 16, 10)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]int16, 16000)
	for i := range pcm {
		pcm[i] = int16(8000 * math.Sin(2*math.Pi*1000*float64(i)/16000))
	}
	for i := 0; i < len(pcm); i += 333 { // odd chunks: frames are cut inside Write
		if err := s.Write(pcm[i:min(i+333, len(pcm))]); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	pg := parsePages(t, buf.Bytes())
	packets := 0
	for _, p := range pg[2:] {
		for _, sg := range p.segs {
			if sg < 255 {
				packets++
			}
		}
	}
	last := pg[len(pg)-1]
	if packets != 50 || last.flags != flagEOS || last.granule != PreSkip+50*960 || s.Samples() != 16000 {
		t.Fatalf("%d packets, last granule %d, samples %d", packets, last.granule, s.Samples())
	}
	// ~16 kbit/s for 1 s plus headers: a sanity bound on the bitrate setting.
	if n := buf.Len(); n < 1000 || n > 4000 {
		t.Fatalf("1 s at 16 kbit/s took %d bytes", n)
	}
	t.Logf("%s: %d bytes for 1 s", Version(), buf.Len())
	if out := os.Getenv("OPUS_TEST_OUT"); out != "" { // check by hand: ffprobe / opusinfo / a browser
		if err := os.WriteFile(out, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEncoder_RejectsUnsupportedFormat(t *testing.T) {
	needLib(t)
	if _, err := NewEncoder(22050, 1, 0); err == nil {
		t.Fatal("22050 Hz accepted")
	}
	if _, err := NewEncoder(16000, 3, 0); err == nil {
		t.Fatal("3 channels accepted")
	}
}
