package output

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// procWaitDelay bounds how long a closed process may take to exit before it
// is killed.
const procWaitDelay = 2 * time.Second

// lookProgram fails when name is not an executable in PATH (or a path).
func lookProgram(name, what string) error {
	if _, err := exec.LookPath(name); err != nil {
		return fmt.Errorf("%s not found (%s): %w", name, what, err)
	}
	return nil
}

// procSink writes PCM into the stdin of an external program (an encoder, a
// player, the operator's command): a small supervised-process pattern, inside
// this module — own process group on Unix so a shell's children die with it,
// stderr tail kept for the error, killed when stdin closing does not end it.
// Restarting with back-off is the Router's job: a dead process fails Write.
type procSink struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	label string
	tail  *tailBuffer

	exited chan struct{}
	once   sync.Once
	err    error // set before exited closes
}

// startProc starts name args… with extra environment variables; label is the
// Status note (never the arguments: they may carry a password).
func startProc(ctx context.Context, label, name string, args, env []string) (*procSink, error) {
	return launch(exec.CommandContext(ctx, name, args...), label, env, nil)
}

// startProcOut is startProc with the program's stdout copied to out (an
// encoder writing its stream to a connection).
func startProcOut(ctx context.Context, label, name string, args, env []string, out io.Writer) (*procSink, error) {
	return launch(exec.CommandContext(ctx, name, args...), label, env, out)
}

// startShell runs an operator's command line through the system shell.
func startShell(ctx context.Context, label, line string, env []string) (*procSink, error) {
	return launch(shellCmd(ctx, line), label, env, nil)
}

func launch(cmd *exec.Cmd, label string, env []string, out io.Writer) (*procSink, error) {
	cmd.Env = append(os.Environ(), env...)
	setProcGroup(cmd)
	cmd.WaitDelay = procWaitDelay
	tail := &tailBuffer{max: 1024}
	cmd.Stdout = io.Discard
	if out != nil {
		cmd.Stdout = out
	}
	cmd.Stderr = tail
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", label, err)
	}
	p := &procSink{cmd: cmd, stdin: stdin, label: fmt.Sprintf("%s pid %d", label, cmd.Process.Pid), tail: tail,
		exited: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		if err == nil {
			err = errors.New("exited")
		}
		if t := tail.String(); t != "" {
			err = fmt.Errorf("%s: %w: %s", label, err, t)
		} else {
			err = fmt.Errorf("%s: %w", label, err)
		}
		p.err = err
		close(p.exited)
	}()
	return p, nil
}

func (p *procSink) Write(b []byte) error {
	select {
	case <-p.exited:
		return p.err
	default:
	}
	if _, err := p.stdin.Write(b); err != nil {
		select {
		case <-p.exited:
			return p.err
		case <-time.After(200 * time.Millisecond):
			return fmt.Errorf("%s: %w", p.label, err)
		}
	}
	return nil
}

// Close ends stdin (an encoder flushes and exits), then waits; the context
// cancel and WaitDelay kill a process that does not go.
func (p *procSink) Close() error {
	p.once.Do(func() {
		p.stdin.Close()
		select {
		case <-p.exited:
		case <-time.After(procWaitDelay):
			killProc(p.cmd)
			<-p.exited
		}
	})
	return nil
}

func (p *procSink) Note() string { return p.label }

// tailBuffer keeps the last max bytes written (a process's stderr).
type tailBuffer struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.b = append(t.b, p...)
	if over := len(t.b) - t.max; over > 0 {
		t.b = append(t.b[:0], t.b[over:]...)
	}
	t.mu.Unlock()
	return len(p), nil
}

// String is the tail's last non-empty line.
func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := strings.TrimSpace(string(t.b))
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[i+1:])
	}
	return s
}
