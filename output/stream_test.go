package output

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/opus"
)

// TestMain lets the test binary stand in for ffmpeg/aplay/the operator's
// command: with AIRBAND_FAKE_PROC set it records its arguments and the bytes
// it reads from stdin to AIRBAND_FAKE_OUT, and exits as told.
func TestMain(m *testing.M) {
	if mode := os.Getenv("AIRBAND_FAKE_PROC"); mode != "" {
		os.Exit(fakeProc(mode))
	}
	os.Exit(m.Run())
}

func fakeProc(mode string) int {
	outPath := os.Getenv("AIRBAND_FAKE_OUT")
	_ = os.WriteFile(outPath+".args", []byte(strings.Join(os.Args[1:], "\n")), 0o600)
	if mode == "die" {
		fmt.Fprintln(os.Stderr, "Connection refused")
		return 3
	}
	f, err := os.Create(outPath)
	if err != nil {
		return 2
	}
	defer f.Close()
	buf := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 {
			f.Write(buf[:n])
			f.Sync()
			os.Stdout.Write(buf[:n]) // an encoder writing to pipe:1
		}
		if err != nil {
			return 0
		}
	}
}

// memSink is an in-memory pcmSink.
type memSink struct {
	mu     sync.Mutex
	data   []byte
	fail   error
	closed bool
}

func (s *memSink) Write(p []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	s.data = append(s.data, p...)
	return nil
}
func (s *memSink) Close() error { s.mu.Lock(); s.closed = true; s.mu.Unlock(); return nil }
func (s *memSink) Note() string { return "mem" }
func (s *memSink) samples() []int16 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]int16, len(s.data)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(s.data[2*i:]))
	}
	return out
}

type streamRig struct {
	s        *Stream
	sink     *memSink
	clk      *fakeClock
	opens    int
	rate, ch int
}

// newStreamRig builds a stream over a memSink, driven by hand (no clock goroutine).
func newStreamRig(t *testing.T, sources []string, audibleOnly bool) *streamRig {
	t.Helper()
	r := &streamRig{sink: &memSink{}, clk: newFakeClock()}
	o := StreamOptions{Latency: 100 * time.Millisecond, Now: r.clk.Now}.withDefaults()
	op := sinkOpener{open: func(_ context.Context, rate, ch int) (pcmSink, error) {
		r.opens++
		r.rate, r.ch = rate, ch
		return r.sink, nil
	}}
	r.s = newStream(config.Output{ID: "s1", Sources: sources}, o, op, audibleOnly)
	r.s.ctx, r.s.cancel = context.WithCancel(context.Background())
	t.Cleanup(r.s.cancel)
	return r
}

func frameOf(src string, ch int, open bool, v float32, n int) *Frame {
	s := make([]float32, n*ch)
	for i := range s {
		s[i] = v
	}
	return &Frame{Source: src, Rate: 8000, Channels: ch, Samples: s, Open: open}
}

// The stream sends on a clock the channel on air (the others and the squelched
// ones are silent), opens the sink on the first audio with that rate, and fills
// gaps with silence.
func TestStream_SendsSteadily(t *testing.T) {
	r := newStreamRig(t, []string{"twr", "gnd"}, false)
	if err := r.s.pump(r.clk.Now()); err != nil || r.opens != 0 {
		t.Fatalf("pump before audio: err %v, opens %d", err, r.opens)
	}
	r.s.Write(frameOf("twr", 1, true, 0.25, 400))
	r.s.Write(frameOf("gnd", 1, true, 0.25, 400))
	r.s.Write(frameOf("app", 1, false, 0.9, 400)) // squelched: silence
	if err := r.s.pump(r.clk.Add(200 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	got := r.sink.samples()
	if r.opens != 1 || r.rate != 8000 || r.ch != 1 || len(got) != 800 {
		t.Fatalf("opens %d rate %d ch %d samples %d", r.opens, r.rate, r.ch, len(got))
	}
	if !near(got[0], lvlQuarter) || got[799] != 0 {
		t.Fatalf("level = %d (want the first channel alone), tail = %d (want silence)", got[0], got[799])
	}
	if d := r.s.Status(); d.Bytes != 1600 || d.Note != "mem" {
		t.Fatalf("status %+v", d)
	}
}

// Any mixer among the sources makes the stream stereo; a mono channel is
// centred in it.
func TestStream_StereoWhenAMixerIsASource(t *testing.T) {
	r := newStreamRig(t, []string{"mix:m", "twr"}, false)
	r.s.Write(frameOf("mix:m", 2, true, 0.25, 400))
	r.s.Write(frameOf("twr", 1, true, 0.25, 400))
	if err := r.s.pump(r.clk.Add(150 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	got := r.sink.samples()
	if r.ch != 2 || len(got) != 800 || got[0] != got[1] || got[0] < 16000 {
		t.Fatalf("ch %d samples %d frame0 (%d,%d)", r.ch, len(got), got[0], got[1])
	}
}

// UDP-style streams send only windows with sound.
func TestStream_AudibleOnly(t *testing.T) {
	r := newStreamRig(t, []string{"twr"}, true)
	r.s.Write(frameOf("twr", 1, false, 0.5, 800))
	r.s.pump(r.clk.Add(200 * time.Millisecond))
	if r.opens != 0 || len(r.sink.samples()) != 0 {
		t.Fatal("a silent window was sent")
	}
	r.s.Write(frameOf("twr", 1, true, 0.5, 800))
	r.s.pump(r.clk.Add(100 * time.Millisecond))
	if len(r.sink.samples()) != 800 {
		t.Fatalf("sent %d samples, want 800", len(r.sink.samples()))
	}
}

// A sink failure fails the next Write (the router then restarts the output);
// a rate change fails Write too.
func TestStream_SinkFailureAndRateChange(t *testing.T) {
	r := newStreamRig(t, []string{"twr"}, false)
	r.s.Write(frameOf("twr", 1, true, 0.5, 800))
	r.s.pump(r.clk.Add(200 * time.Millisecond))
	f := frameOf("twr", 1, true, 0.5, 80)
	f.Rate = 16000
	if err := r.s.Write(f); err == nil {
		t.Fatal("rate change accepted")
	}
	r.sink.mu.Lock()
	r.sink.fail = errors.New("broken pipe")
	r.sink.mu.Unlock()
	r.s.Write(frameOf("twr", 1, true, 0.5, 800))
	if err := r.s.pump(r.clk.Add(100 * time.Millisecond)); err == nil {
		t.Fatal("sink error not reported by pump")
	}
}

func fakeProgram(t *testing.T, mode string) (exe, out string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out = filepath.Join(testtmp.Dir(t), "fake.pcm")
	t.Setenv("AIRBAND_FAKE_PROC", mode)
	t.Setenv("AIRBAND_FAKE_OUT", out)
	return exe, out
}

func icecastOut(id, url, format string) config.Output {
	return config.Output{ID: id, Type: "icecast", Enabled: true, Sources: []string{"twr"},
		Icecast: &config.IcecastOut{URL: url, User: "src", Password: "s3cret", BitrateKbps: 24, Format: format}}
}

// fakeIcecast is a source endpoint: it records the request head and the body.
type fakeIcecast struct {
	ln     net.Listener
	answer string
	mu     sync.Mutex
	heads  []string
	body   []byte
}

func newFakeIcecast(t *testing.T, answer string) *fakeIcecast {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIcecast{ln: ln, answer: answer}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeIcecast) url() string { return "http://" + f.ln.Addr().String() + "/live" }

func (f *fakeIcecast) serve(c net.Conn) {
	defer c.Close()
	var head []byte
	b := make([]byte, 1)
	for !strings.HasSuffix(string(head), "\r\n\r\n") {
		if _, err := c.Read(b); err != nil {
			return
		}
		head = append(head, b[0])
	}
	f.mu.Lock()
	f.heads = append(f.heads, string(head))
	f.mu.Unlock()
	c.Write([]byte(f.answer))
	if !strings.Contains(f.answer, " 100 ") && !strings.Contains(f.answer, " 200 ") {
		return
	}
	buf := make([]byte, 4096)
	for {
		n, err := c.Read(buf)
		f.mu.Lock()
		f.body = append(f.body, buf[:n]...)
		f.mu.Unlock()
		if err != nil {
			return
		}
	}
}

func (f *fakeIcecast) got() (heads []string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.heads...), append([]byte(nil), f.body...)
}

// MP3 through the router with a stand-in ffmpeg: the encoder gets the PCM on
// its stdin, its stdout goes to the native source connection (PUT, Basic
// auth); the password is in no argument and not in the status.
func TestIcecast_MP3ThroughNativeConnection(t *testing.T) {
	exe, outPath := fakeProgram(t, "ok")
	ice := newFakeIcecast(t, "HTTP/1.1 100 Continue\r\n\r\n")
	r := NewRouter(RouterOptions{Factories: StreamFactories(StreamOptions{FFmpeg: exe, Latency: 50 * time.Millisecond}),
		StopTimeout: 3 * time.Second})
	t.Cleanup(func() { r.Close() })
	r.Apply([]config.Output{icecastOut("ice", ice.url(), "mp3")})
	waitUntil(t, "bytes at the server", func() bool {
		r.Audio(block("twr", 160))
		time.Sleep(10 * time.Millisecond)
		_, body := ice.got()
		return len(body) >= 3200
	})
	st := statusOf(r, "ice")
	if st.State != StateRunning || st.Detail.Bytes == 0 || !strings.Contains(st.Detail.Note, "/live") ||
		strings.Contains(st.Detail.Note, "s3cret") {
		t.Fatalf("status %+v", st)
	}
	r.Close()
	heads, _ := ice.got()
	if len(heads) == 0 || !strings.HasPrefix(heads[0], "PUT /live HTTP/1.1") ||
		!strings.Contains(heads[0], "Authorization: Basic c3JjOnMzY3JldA==") || !strings.Contains(heads[0], "Content-Type: audio/mpeg") {
		t.Fatalf("request head %q", heads)
	}
	args, _ := os.ReadFile(outPath + ".args")
	if strings.Contains(string(args), "s3cret") {
		t.Fatalf("password in the encoder arguments:\n%s", args)
	}
	for _, want := range []string{"libmp3lame", "24k", "s16le", "pipe:1"} {
		if !strings.Contains(string(args), want) {
			t.Fatalf("encoder args lack %q:\n%s", want, args)
		}
	}
}

// Opus is encoded in process (no ffmpeg at all): the server gets an Ogg
// stream that starts with OpusHead.
func TestIcecast_OpusNative(t *testing.T) {
	if err := opus.Available(); err != nil {
		t.Skipf("libopus not available here: %v", err)
	}
	ice := newFakeIcecast(t, "HTTP/1.0 200 OK\r\n\r\n")
	r := NewRouter(RouterOptions{Factories: StreamFactories(StreamOptions{FFmpeg: filepath.Join(testtmp.Dir(t), "none"),
		Latency: 50 * time.Millisecond}), StopTimeout: 3 * time.Second})
	t.Cleanup(func() { r.Close() })
	r.Apply([]config.Output{icecastOut("ice", ice.url(), "")})
	waitUntil(t, "an Ogg page past the headers", func() bool {
		r.Audio(block("twr", 160))
		time.Sleep(10 * time.Millisecond)
		_, body := ice.got()
		return strings.Count(string(body), "OggS") >= 3
	})
	heads, body := ice.got()
	if !strings.Contains(heads[0], "Content-Type: audio/ogg") || !strings.Contains(string(body[:64]), "OpusHead") {
		t.Fatalf("head %q body %q", heads[0], body[:64])
	}
}

// A refused source (wrong password) fails the output with the server's answer
// and the router retries; without libopus/ffmpeg the output fails at Start.
func TestIcecast_RefusedOrMissingEncoder(t *testing.T) {
	ice := newFakeIcecast(t, "HTTP/1.0 401 Unauthorized\r\n\r\n")
	exe, _ := fakeProgram(t, "ok")
	r := NewRouter(RouterOptions{Factories: StreamFactories(StreamOptions{FFmpeg: exe, Latency: 20 * time.Millisecond}),
		RetryMin: 20 * time.Millisecond, RetryMax: 40 * time.Millisecond, StopTimeout: 3 * time.Second})
	t.Cleanup(func() { r.Close() })
	r.Apply([]config.Output{icecastOut("ice", ice.url(), "mp3")})
	waitUntil(t, "refusal reported and retried", func() bool {
		r.Audio(block("twr", 160))
		time.Sleep(10 * time.Millisecond)
		st := statusOf(r, "ice")
		return st.Restarts >= 1 && strings.Contains(st.LastErr, "wrong user or password")
	})

	r2 := NewRouter(RouterOptions{Factories: StreamFactories(StreamOptions{FFmpeg: filepath.Join(testtmp.Dir(t), "no-ffmpeg")}),
		RetryMin: time.Hour})
	t.Cleanup(func() { r2.Close() })
	r2.Apply([]config.Output{icecastOut("missing", ice.url(), "mp3")})
	waitUntil(t, "missing encoder reported", func() bool {
		st := statusOf(r2, "missing")
		return st.State == StateBackoff && strings.Contains(st.LastErr, "not found")
	})
}

// The pipe output runs the operator's command through the shell with the
// format in its environment.
func TestPipe_CommandGetsPCM(t *testing.T) {
	exe, outPath := fakeProgram(t, "ok")
	line := `"` + exe + `" pipe-arg`
	r := NewRouter(RouterOptions{Factories: StreamFactories(StreamOptions{Latency: 20 * time.Millisecond}), StopTimeout: 3 * time.Second})
	t.Cleanup(func() { r.Close() })
	r.Apply([]config.Output{{ID: "p", Type: "pipe", Enabled: true, Sources: []string{"twr"}, Pipe: &config.PipeOut{Command: line}}})
	deadline := time.Now().Add(5 * time.Second)
	for {
		r.Audio(block("twr", 160))
		if fi, err := os.Stat(outPath); err == nil && fi.Size() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("command got no audio; status %+v", statusOf(r, "p"))
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.Close()
	if args, _ := os.ReadFile(outPath + ".args"); !strings.Contains(string(args), "pipe-arg") {
		t.Fatalf("args %q", args)
	}
}

// The UDP output sends PCM16 datagrams to host:port while a source is heard.
func TestUDP_SendsDatagrams(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	r := NewRouter(RouterOptions{Factories: StreamFactories(StreamOptions{Latency: 20 * time.Millisecond})})
	t.Cleanup(func() { r.Close() })
	r.Apply([]config.Output{{ID: "u", Type: "udp", Enabled: true, Sources: []string{"twr"},
		UDP: &config.UDPOut{Addr: pc.LocalAddr().String()}}})
	got := make(chan int, 1)
	go func() {
		buf := make([]byte, 2048)
		pc.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, _, err := pc.ReadFrom(buf)
		if err != nil {
			n = -1
		}
		got <- n
	}()
	stop := time.After(5 * time.Second)
	for {
		b := block("twr", 160)
		for i := range b.Samples {
			b.Samples[i] = 0.3
		}
		r.Audio(b)
		select {
		case n := <-got:
			if n <= 0 || n > udpDatagram || n%2 != 0 {
				t.Fatalf("datagram of %d bytes", n)
			}
			return
		case <-stop:
			t.Fatalf("no datagram; status %+v", statusOf(r, "u"))
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestParseIcecast(t *testing.T) {
	e, err := parseIcecast(config.IcecastOut{URL: "https://ice.example/m.ogg", Password: "p@ss"})
	if err != nil || !e.tls || e.where() != "ice.example:443/m.ogg" || e.user != "source" || e.pass != "p@ss" {
		t.Fatalf("endpoint %+v err %v", e, err)
	}
	for _, bad := range []string{"ftp://x/m", "http://host", "http:///m"} {
		if _, err := parseIcecast(config.IcecastOut{URL: bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

var _ io.Writer = (*tailBuffer)(nil)

func TestTailBuffer_LastLine(t *testing.T) {
	tb := &tailBuffer{max: 16}
	tb.Write([]byte("first line\nsecond line is long\n"))
	if s := tb.String(); s != "line is long" && s != "second line is long" && !strings.HasSuffix(s, "is long") {
		t.Fatalf("tail %q", s)
	}
}
