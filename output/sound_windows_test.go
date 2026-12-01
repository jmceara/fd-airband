//go:build windows

package output

import (
	"testing"
	"time"
)

// waveOut opens the default device, plays 300 ms of silence through more
// buffers than the ring holds (so buffers are reused) and closes. Skipped on
// a machine without an audio output (CI runners).
func TestWaveOut_PlaysSilence(t *testing.T) {
	w, err := openWaveOut(uint32(waveMapper), 8000, 1)
	if err != nil {
		t.Skipf("no waveOut device: %v", err)
	}
	chunk := make([]byte, 2*160) // 20 ms
	start := time.Now()
	for range 15 + waveBuffers {
		if err := w.Write(chunk); err != nil {
			w.Close()
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal("second Close:", err)
	}
	t.Logf("wrote %d buffers in %s", 15+waveBuffers, time.Since(start))
}
