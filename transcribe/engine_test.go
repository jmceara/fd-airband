package transcribe

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeWAV writes ms milliseconds of 8 kHz mono PCM16 silence with a valid header.
func writeWAV(t *testing.T, dir, name string, ms int) string {
	t.Helper()
	n := 8 * ms
	b := make([]byte, 44+2*n)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+2*n))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 8000)
	binary.LittleEndian.PutUint32(b[28:], 16000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(2*n))
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

const verboseAnswer = `{"task":"transcribe","language":"english","duration":2.5,"text":"  Tower,  TAM3054 ready \n for departure ",
 "segments":[{"id":0,"text":" Tower, TAM3054","avg_logprob":-0.2},{"id":1,"text":" ready for departure","avg_logprob":-0.4}]}`

// The client posts the WAV and the form fields whisper-server reads, and turns verbose_json into a result whose
// confidence is exp of the length-weighted mean log-probability; a 5xx is "unavailable" (retried), a 4xx rejects
// the clip.
func TestRemoteTranscribe(t *testing.T) {
	var got map[string]string
	var fileSize int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/inference" || r.Method != http.MethodPost {
			http.Error(w, "path", http.StatusNotFound)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		got = map[string]string{}
		for k, v := range r.MultipartForm.Value {
			got[k] = v[0]
		}
		if fh := r.MultipartForm.File["file"]; len(fh) == 1 {
			fileSize = fh[0].Size
		}
		fmt.Fprint(w, verboseAnswer)
	}))
	defer srv.Close()
	wav := writeWAV(t, testtmp.Dir(t), "a.wav", 500)
	r := &Remote{URL: srv.URL, Model: "base"}
	res, err := r.Transcribe(context.Background(), Clip{Path: wav, Prompt: "SBGR TWR.", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Tower, TAM3054 ready for departure" || res.Language != "english" || res.AudioMs != 2500 ||
		res.Engine != "remote" || res.Model != "base" {
		t.Fatalf("result %+v", res)
	}
	// weights 14 and 19 characters: exp((−0.2·14 − 0.4·19)/33) ≈ 0.730
	if res.Confidence < 0.72 || res.Confidence > 0.74 {
		t.Errorf("confidence %v", res.Confidence)
	}
	if got["response_format"] != "verbose_json" || got["language"] != "en" || got["prompt"] != "SBGR TWR." ||
		got["temperature"] != "0.0" || got["audio_ctx"] != "768" || fileSize != 44+8*500*2 {
		t.Errorf("form %v, file %d bytes", got, fileSize)
	}

	for code, want := range map[int]error{500: ErrUnavailable, 503: ErrUnavailable, 400: ErrClip} {
		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "x", code) }))
		_, err := (&Remote{URL: bad.URL, Retries: -1}).Transcribe(context.Background(), Clip{Path: wav})
		bad.Close()
		if !errors.Is(err, want) {
			t.Errorf("HTTP %d: %v", code, err)
		}
	}
	if _, err := (&Remote{URL: "ftp://x"}).Transcribe(context.Background(), Clip{Path: wav}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("bad URL: %v", err)
	}
	if _, err := r.Transcribe(context.Background(), Clip{Path: filepath.Join(testtmp.Dir(t), "none.wav")}); !errors.Is(err, ErrClip) {
		t.Errorf("missing file: %v", err)
	}
	// a URL with its own path is used as given (an endpoint other than whisper-server's /inference)
	var path string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { path = r.URL.Path; fmt.Fprint(w, verboseAnswer) }))
	defer other.Close()
	if _, err := (&Remote{URL: other.URL + "/v1/whisper"}).Transcribe(context.Background(), Clip{Path: wav}); err != nil || path != "/v1/whisper" {
		t.Errorf("custom path %q: %v", path, err)
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// A fake whisper-server: this test binary run with FAKE_WHISPER=1 serves the inference route on --port.

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_WHISPER") == "1" {
		fakeWhisperServer()
		return
	}
	os.Exit(m.Run())
}

func fakeWhisperServer() {
	args := os.Args
	port, threads := "", ""
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "--port":
			port = args[i+1]
		case "-t":
			threads = args[i+1]
		}
	}
	if os.Getenv("FAKE_WHISPER_FAIL") == "1" {
		fmt.Fprintln(os.Stderr, "error: failed to load model")
		os.Exit(3)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "whisper") })
	mux.HandleFunc("POST /inference", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"language":"en","duration":1.0,"text":"threads %s","segments":[{"text":"threads %s","avg_logprob":-0.1}]}`, threads, threads)
	})
	_ = http.ListenAndServe("127.0.0.1:"+port, mux)
}

func fakeCommand(fail bool) func(string, ...string) *exec.Cmd {
	return func(_ string, args ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^$"}, args...)...)
		cmd.Env = append(os.Environ(), "FAKE_WHISPER=1")
		if fail {
			cmd.Env = append(cmd.Env, "FAKE_WHISPER_FAIL=1")
		}
		return cmd
	}
}

// Local starts whisper-server on the first clip (with the model, the threads and 127.0.0.1), reuses it, and ends it
// on Close; a server that dies while loading is reported unavailable, with a back-off before the next start.
func TestLocalRunsAndStopsTheServer(t *testing.T) {
	dir := testtmp.Dir(t)
	wav := writeWAV(t, dir, "a.wav", 500)
	l := NewLocal(LocalOptions{Binary: "whisper-server", Model: "m.bin", Name: "tiny", Threads: 3, Ready: 20 * time.Second,
		command: fakeCommand(false)})
	defer l.Close()
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		res, err := l.Transcribe(ctx, Clip{Path: wav})
		if err != nil {
			t.Fatal(err)
		}
		if res.Text != "threads 3" || res.Engine != "local" || res.Model != "tiny" {
			t.Fatalf("result %+v", res)
		}
	}
	if l.Starts() != 1 {
		t.Errorf("started %d times", l.Starts())
	}
	l.mu.Lock()
	u := l.url
	l.mu.Unlock()
	if !strings.HasPrefix(u, "http://127.0.0.1:") {
		t.Errorf("url %s", u)
	}
	_ = l.Close()
	if l.running() {
		t.Error("still running after Close")
	}
	if _, err := http.Get(u + "/"); err == nil {
		t.Error("server still answers after Close")
	}

	bad := NewLocal(LocalOptions{Binary: "whisper-server", Model: "m.bin", Ready: 20 * time.Second, command: fakeCommand(true)})
	defer bad.Close()
	if _, err := bad.Transcribe(ctx, Clip{Path: wav}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("failing server: %v", err)
	}
	if _, err := bad.Transcribe(ctx, Clip{Path: wav}); !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "restarts in") {
		t.Errorf("no back-off: %v", err)
	}
	if bad.Starts() != 1 {
		t.Errorf("restarted during the back-off: %d", bad.Starts())
	}
	if _, err := NewLocal(LocalOptions{}).Transcribe(ctx, Clip{Path: wav}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("no binary: %v", err)
	}
}

func TestDetectFindsBinaryAndModel(t *testing.T) {
	data := testtmp.Dir(t)
	bin := filepath.Join(data, "whisper", binaryName())
	if err := os.MkdirAll(filepath.Join(data, "whisper", "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{bin, filepath.Join(data, "whisper", "models", "ggml-base-q5_1.bin"),
		filepath.Join(data, "whisper", "models", "ggml-base.bin")} {
		if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := Detect("", "base", data)
	if f.Binary != bin || filepath.Base(f.Model) != "ggml-base-q5_1.bin" || f.Name != "base" || f.errNotFound() != nil {
		t.Fatalf("%+v", f)
	}
	if f := Detect("", "small", data); f.Model != "" || f.errNotFound() == nil || !strings.Contains(f.errNotFound().Error(), "small") {
		t.Errorf("missing model: %+v", f)
	}
	explicit := filepath.Join(data, "whisper", "models", "ggml-base.bin")
	if f := Detect(bin, explicit, data); f.Model != explicit || f.Name != "ggml-base.bin" {
		t.Errorf("explicit model: %+v", f)
	}
	if f := Detect(filepath.Join(data, "nope"), "auto", data); f.Binary != "" || f.Name != f.AutoModel || f.Suggest == "" {
		t.Errorf("explicit missing binary / auto: %+v", f)
	}
}

// The audio context follows the clip: 50 frames a second plus a margin, at least MinCtx, at most Whisper's 1500; the
// WAV length comes from the header; MinCtx 1500 (whole window) leaves the field out.
func TestAudioContextFollowsTheClip(t *testing.T) {
	for d, want := range map[time.Duration]int{500 * time.Millisecond: 256, 5 * time.Second: 314, 20 * time.Second: 1064, time.Minute: 1500} {
		if got := audioCtx(d, 256); got != want {
			t.Errorf("audioCtx(%s) = %d, want %d", d, got, want)
		}
	}
	dir := testtmp.Dir(t)
	f, err := os.Open(writeWAV(t, dir, "a.wav", 5000))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if d, ok := wavDuration(f); !ok || d != 5*time.Second {
		t.Errorf("duration %s %v", d, ok)
	}
	bad, _ := os.Open(writeWAVRaw(t, dir, "bad.wav", []byte("not a wav file at all, really not")))
	defer bad.Close()
	if _, ok := wavDuration(bad); ok {
		t.Error("garbage has a duration")
	}
	var ctx string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		ctx = r.FormValue("audio_ctx")
		fmt.Fprint(w, verboseAnswer)
	}))
	defer srv.Close()
	if _, err := (&Remote{URL: srv.URL, MinCtx: 1500}).Transcribe(context.Background(), Clip{Path: f.Name()}); err != nil || ctx != "" {
		t.Errorf("whole window sent audio_ctx %q (%v)", ctx, err)
	}
	if _, err := (&Remote{URL: srv.URL, MinCtx: 256}).Transcribe(context.Background(), Clip{Path: f.Name()}); err != nil || ctx != "314" {
		t.Errorf("audio_ctx %q (%v)", ctx, err)
	}
	if _, err := (&Remote{URL: srv.URL}).Transcribe(context.Background(), Clip{Path: f.Name()}); err != nil || ctx != "768" {
		t.Errorf("default audio_ctx %q (%v)", ctx, err)
	}
}

func writeWAVRaw(t *testing.T, dir, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}
