//go:build hw

package transcribe

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"testing"
	"time"
)

// TestHW_LocalRTF runs the real whisper-server over every WAV of a directory and prints the real-time factor of each
// clip and the total. Build with -tags hw, then:
//
//	WHISPER_BIN=/path/whisper-server WHISPER_MODEL=/path/ggml-tiny-q5_1.bin CLIPS=/path/clips [WHISPER_THREADS=2]
//	[WHISPER_LANG=en] ./transcribe.test -test.run HW -test.v
//
// The server runs exactly as in production: nice 19, idle I/O class, 127.0.0.1, the model loaded once.
func TestHW_LocalRTF(t *testing.T) {
	bin, model, dir := os.Getenv("WHISPER_BIN"), os.Getenv("WHISPER_MODEL"), os.Getenv("CLIPS")
	if bin == "" || model == "" || dir == "" {
		t.Skip("WHISPER_BIN, WHISPER_MODEL and CLIPS are required")
	}
	threads, _ := strconv.Atoi(os.Getenv("WHISPER_THREADS"))
	if threads <= 0 {
		threads = max(1, runtime.NumCPU()-2)
	}
	lang := os.Getenv("WHISPER_LANG")
	clips, _ := filepath.Glob(filepath.Join(dir, "*.wav"))
	sort.Strings(clips)
	if len(clips) == 0 {
		t.Fatal("no clips")
	}
	minCtx, _ := strconv.Atoi(os.Getenv("MIN_CTX")) // 0 = default, 1500 = whole window
	l := NewLocal(LocalOptions{Binary: bin, Model: model, Name: filepath.Base(model), Threads: threads, Language: "auto",
		MinCtx: minCtx, Logf: t.Logf})
	defer l.Close()
	ctx := context.Background()
	t0 := time.Now()
	if _, err := l.Transcribe(ctx, Clip{Path: clips[0], Language: lang, Prompt: Prompt("", lang, nil)}); err != nil {
		t.Fatal(err)
	}
	t.Logf("start + first clip: %s", time.Since(t0).Round(time.Millisecond))
	var proc, audio int64
	for _, c := range clips {
		res, err := l.Transcribe(ctx, Clip{Path: c, Language: lang, Prompt: Prompt("Tower", lang, []string{"TAM3054", "GLO1234"})})
		if err != nil {
			t.Fatalf("%s: %v", c, err)
		}
		proc += res.ProcMs
		audio += res.AudioMs
		t.Logf("%-14s audio %5d ms  proc %5d ms  RTF %.2f  conf %.2f  %q", filepath.Base(c), res.AudioMs, res.ProcMs, res.RTF(), res.Confidence, res.Text)
	}
	t.Logf("TOTAL %d clips, model %s, %d threads, min ctx %d: audio %.1f s, processing %.1f s, RTF %.3f",
		len(clips), filepath.Base(model), threads, minCtx, float64(audio)/1000, float64(proc)/1000, float64(proc)/float64(audio))
}
