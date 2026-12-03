package transcribe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// LocalOptions configures a Local engine.
type LocalOptions struct {
	Binary   string // whisper-server
	Model    string // model file
	Name     string // model name for the results ("base")
	Threads  int    // whisper threads (≥ 1)
	Language string // default language of the server ("auto")
	// Ready bounds the wait for the model to load (default 2 minutes: a small model on a Pi takes ~20 s).
	Ready time.Duration
	// MinCtx is Remote.MinCtx for this server (0 = DefaultMinCtx).
	MinCtx int
	// Logf receives the server's last output lines when it fails (nil = discarded).
	Logf func(format string, args ...any)
	// command builds the process (tests); default exec.Command.
	command func(name string, args ...string) *exec.Cmd
}

// Local runs whisper-server on this machine (-nf: no temperature fallback, so a clip Whisper cannot decode costs one
// pass instead of up to six; -nlp: no language probabilities), at nice 19 and the idle I/O
// class (idle priority class on Windows), bound to 127.0.0.1 on a free port.
// The server keeps the model loaded between clips. It is started on the first
// clip and restarted (after a back-off) when it dies; Close ends it.
type Local struct {
	o LocalOptions

	mu      sync.Mutex
	cmd     *exec.Cmd
	done    chan struct{}
	url     string
	nextTry time.Time
	backoff time.Duration
	tail    *tailBuf
	starts  int
}

// NewLocal returns a Local engine; nothing runs until the first Transcribe.
func NewLocal(o LocalOptions) *Local {
	if o.Threads < 1 {
		o.Threads = 1
	}
	if o.Language == "" {
		o.Language = "auto"
	}
	if o.Ready <= 0 {
		o.Ready = 2 * time.Minute
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if o.command == nil {
		o.command = exec.Command
	}
	return &Local{o: o}
}

// Transcribe starts the server when needed and sends it the clip.
func (l *Local) Transcribe(ctx context.Context, c Clip) (Result, error) {
	u, err := l.ensure(ctx)
	if err != nil {
		return Result{}, err
	}
	r := &Remote{URL: u, Name: "local", Model: l.o.Name, Timeout: 10 * time.Minute, MinCtx: l.o.MinCtx}
	res, err := r.Transcribe(ctx, c)
	if errors.Is(err, ErrUnavailable) && !l.running() {
		err = fmt.Errorf("%w: whisper-server exited", ErrUnavailable)
	}
	return res, err
}

// Starts is how many times the server was started.
func (l *Local) Starts() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.starts
}

// Running reports whether the server process is alive.
func (l *Local) running() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done == nil {
		return false
	}
	select {
	case <-l.done:
		return false
	default:
		return true
	}
}

// ensure returns the server URL, starting it if it is not running.
func (l *Local) ensure(ctx context.Context) (string, error) {
	if l.running() {
		l.mu.Lock()
		u := l.url
		l.mu.Unlock()
		return u, nil
	}
	l.mu.Lock()
	if wait := time.Until(l.nextTry); wait > 0 {
		l.mu.Unlock()
		return "", fmt.Errorf("%w: whisper-server restarts in %s", ErrUnavailable, wait.Round(time.Second))
	}
	l.mu.Unlock()
	if l.o.Binary == "" || l.o.Model == "" {
		return "", fmt.Errorf("%w: whisper-server or model not found", ErrUnavailable)
	}
	port, err := freePort()
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	args := []string{"-m", l.o.Model, "-t", strconv.Itoa(l.o.Threads), "-l", l.o.Language,
		"--host", "127.0.0.1", "--port", strconv.Itoa(port), "-nlp", "-nf"}
	cmd := l.o.command(l.o.Binary, args...)
	lowPriority(cmd)
	tail := &tailBuf{}
	cmd.Stdout, cmd.Stderr = tail, tail
	if err := cmd.Start(); err != nil {
		l.failed()
		return "", fmt.Errorf("%w: start whisper-server: %v", ErrUnavailable, err)
	}
	afterStart(cmd.Process.Pid)
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	u := "http://127.0.0.1:" + strconv.Itoa(port)
	l.mu.Lock()
	l.cmd, l.done, l.url, l.tail = cmd, done, u, tail
	l.starts++
	l.mu.Unlock()

	if err := waitReady(ctx, u, done, l.o.Ready); err != nil {
		l.o.Logf("airband transcription: whisper-server did not start: %v; output: %s", err, tail.String())
		l.stop()
		l.failed()
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	l.mu.Lock()
	l.backoff = 0
	l.mu.Unlock()
	return u, nil
}

// failed schedules the next start: 5 s doubling to 5 minutes.
func (l *Local) failed() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.backoff == 0 {
		l.backoff = 5 * time.Second
	} else {
		l.backoff = min(2*l.backoff, 5*time.Minute)
	}
	l.nextTry = time.Now().Add(l.backoff)
}

// waitReady polls the server's root page until it answers (the model is loaded before it listens).
func waitReady(ctx context.Context, u string, done <-chan struct{}, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cl := &http.Client{Timeout: 2 * time.Second}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u+"/", nil)
		if resp, err := cl.Do(req); err == nil {
			resp.Body.Close()
			return nil
		}
		select {
		case <-done:
			return errors.New("exited while loading")
		case <-ctx.Done():
			return fmt.Errorf("not ready after %s", limit)
		case <-tick.C:
		}
	}
}

// stop ends the server and waits for it.
func (l *Local) stop() {
	l.mu.Lock()
	cmd, done := l.cmd, l.done
	l.cmd, l.done = nil, nil
	l.mu.Unlock()
	if cmd == nil {
		return
	}
	killTree(cmd)
	<-done
}

// Close ends the server.
func (l *Local) Close() error {
	l.stop()
	return nil
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// tailBuf keeps the last 4 KiB the server printed.
type tailBuf struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuf) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 4096 {
		t.b = t.b[len(t.b)-4096:]
	}
	return len(p), nil
}

func (t *tailBuf) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(bytes.TrimSpace(t.b))
}
