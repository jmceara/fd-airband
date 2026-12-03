// Package setup checks what the receiver needs on this computer (native
// libraries, USB driver or access rules, optional programs). On Windows it
// does the work itself (windows.go); on Linux it runs the scripts of the
// deploy folder, embedded in the binary (linux.go).
package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/deploy"
)

// Names are the values Options.With accepts.
var Names = []string{"rtlsdr", "airspy", "soapy", "opus", "ffmpeg"}

// maxDownload bounds a library archive (the real ones are a few MB).
const maxDownload = 64 << 20

// Command is a program to run.
type Command struct {
	Name   string
	Args   []string
	Env    []string // added to the environment of this process
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// System is everything the checks ask of the computer; tests replace it.
type System struct {
	OS       string // runtime.GOOS values
	Getenv   func(string) string
	Exists   func(path string) bool // a regular file
	LookPath func(name string) (string, error)
	Run      func(ctx context.Context, c Command) error
	Download func(ctx context.Context, url string) ([]byte, error)
}

// Host is the computer the program runs on.
func Host() System {
	return System{
		OS:     runtime.GOOS,
		Getenv: os.Getenv,
		Exists: func(p string) bool {
			st, err := os.Stat(p)
			return err == nil && !st.IsDir()
		},
		LookPath: exec.LookPath,
		Run: func(ctx context.Context, c Command) error {
			cmd := exec.CommandContext(ctx, c.Name, c.Args...)
			cmd.Env = append(os.Environ(), c.Env...)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
			return cmd.Run()
		},
		Download: download,
	}
}

func download(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download: %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxDownload+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxDownload {
		return nil, errors.New("download: the file is larger than expected")
	}
	return b, nil
}

// Options configures a check or an installation.
type Options struct {
	ConfigPath string   // airband.json; may not exist yet
	With       []string // drivers or features to check even if not configured
	ProgramDir string   // directory of the receiver binary
	DryRun     bool     // show what would be done and change nothing
	// Interactive reports a terminal on both sides. Without it nothing is
	// asked and nothing is installed.
	Interactive bool
	In          io.Reader
	Out         io.Writer
	Err         io.Writer
	System      System
}

func (o Options) wants(name string) bool { return slices.Contains(o.With, name) }

// ParseWith splits a comma separated -with value and checks the names.
func ParseWith(value string) ([]string, error) {
	var out []string
	for _, n := range strings.Split(value, ",") {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		if !slices.Contains(Names, n) {
			return nil, fmt.Errorf("unknown name %q (use %s)", n, strings.Join(Names, ", "))
		}
		out = append(out, n)
	}
	return out, nil
}

func (o Options) normalised() Options {
	if o.Err == nil {
		o.Err = o.Out
	}
	if o.ProgramDir == "" {
		if exe, err := os.Executable(); err == nil {
			o.ProgramDir = filepath.Dir(exe)
		}
	}
	return o
}

// Check reports what is present and what is missing and changes nothing.
// complete is false when something required is missing.
func Check(ctx context.Context, o Options) (complete bool, err error) {
	o = o.normalised()
	switch o.System.OS {
	case "windows":
		d, err := deploy.Load()
		if err != nil {
			return false, err
		}
		items := diagnoseWindows(ctx, o, d)
		report(o, items)
		return completeItems(items), nil
	case "linux":
		return runScripts(ctx, o, "check")
	}
	unsupported(o)
	return true, nil
}

func unsupported(o Options) {
	fmt.Fprintf(o.Out, "The built-in setup does not cover %s. See the installation document.\n", o.System.OS)
}

type status int

const (
	statusOK       status = iota
	statusMissing         // the configured hardware cannot be used
	statusWanted          // an output or feature stays unavailable
	statusOptional        // not needed by this configuration
)

type item struct {
	status  status
	text    string
	details []string
	library string // deps.json library that can be downloaded
	page    string // page that explains a manual step
	winget  string // winget package that provides it
}

func completeItems(items []item) bool {
	return !slices.ContainsFunc(items, func(i item) bool { return i.status == statusMissing })
}

func report(o Options, items []item) {
	st := NewStyle(o.Out)
	tags := map[status]string{statusOK: st.Green("[ok]      "), statusMissing: st.Red("[MISSING] "),
		statusWanted: st.Red("[MISSING] "), statusOptional: st.Yellow("[optional]")}
	fmt.Fprintf(o.Out, "%s\n", st.Bold("Dependency check ("+o.System.OS+")"))
	for _, i := range items {
		fmt.Fprintf(o.Out, "  %s %s\n", tags[i.status], i.text)
		for _, d := range i.details {
			fmt.Fprintf(o.Out, "             %s\n", st.Dim(d))
		}
	}
}
