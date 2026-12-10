// Command airband is the standalone FD Airband receiver: the same
// receiver the host hosts under /airband/, with its own web server, its own
// airband.json and its own data directory.
//
//	airband -config /etc/fd/airband/airband.json -data /var/lib/fd/airband
//	airband setup                 check this computer and offer to install what is missing
//	airband setup -check          report only
//	airband doctor [-v] [-json]   why no dongle is found: library, USB driver, access rules (reads only); -check is the same
//
// The receiver is assembled by github.com/jmceara/fd-airband/app; this file only adds
// what a process needs: flags, the listener, panic boundaries and a graceful
// shutdown on SIGINT/SIGTERM. It never opens a dongle by itself: only the
// devices airband.json lists as enabled are opened.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"strings"
	"syscall"
	"time"

	"github.com/jmceara/fd-airband/app"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-airband/setup"
	"github.com/jmceara/fd-airband/version"
)

const (
	envConfig = "AIRBAND_CONFIG"
	envData   = "AIRBAND_DATA"

	defaultConfig = "airband.json"

	// shutdownGrace bounds how long in-flight requests get to finish; the
	// WebSockets are ended by the receiver's Close, not by this timer.
	shutdownGrace = 5 * time.Second
)

// hooks lets tests observe and adjust what run builds. Production passes the
// zero value.
type hooks struct {
	// OnListen receives the bound address once the server accepts connections.
	OnListen func(net.Addr)
	// Adjust edits the receiver options before the receiver is built (tests
	// replace the native drivers).
	Adjust func(*app.Options)
	// Setup edits the options of the setup command (tests simulate the computer).
	Setup func(*setup.Options)
	// Preflight runs before the receiver starts; tests leave it out.
	Preflight func(ctx context.Context, configPath string, stdout, stderr io.Writer)
}

func main() {
	os.Exit(realMain())
}

func realMain() (code int) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.SetFlags(log.LstdFlags)

	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr, hooks{Preflight: preflight})
	if err != nil && !errors.Is(err, flag.ErrHelp) && setup.OwnConsole() {
		// Started by a double click: the window would close before the error is read.
		defer pause(os.Stdin, os.Stderr)
	}
	switch {
	case err == nil:
	case errors.Is(err, errSetupIncomplete):
		return 1
	case errors.Is(err, flag.ErrHelp):
	case errors.As(err, new(usageError)):
		return 2
	default:
		log.Printf("%v", err)
		return 1
	}
	return 0
}

// usageError marks a command-line mistake (exit code 2); the flag package has
// already printed the explanation.
type usageError struct{ error }

// run parses args, starts the receiver and serves until ctx ends, then shuts
// everything down. It returns nil after a clean shutdown.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, h hooks) error {
	if len(args) > 0 && args[0] == "setup" {
		return runSetup(ctx, args[1:], stdout, stderr, h)
	}
	if len(args) > 0 && (args[0] == "doctor" || args[0] == "-check" || args[0] == "--check") {
		return runDoctor(ctx, args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("airband", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", firstNonEmpty(os.Getenv(envConfig), defaultConfig),
		"path of airband.json (created with the defaults when missing); env "+envConfig)
	dataDir := fs.String("data", os.Getenv(envData),
		"directory for activity.db and relative recording paths (default: the directory of -config); env "+envData)
	listen := fs.String("listen", "", "address to serve on, e.g. 0.0.0.0:8090 (every IPv4 address) or 127.0.0.1:8090 (default: web.listen of airband.json)")
	noSetupCheck := fs.Bool("no-setup-check", false, "do not check the computer's libraries and drivers when starting")
	showVersion := fs.Bool("version", false, "print the version and exit")
	cpuProfile := fs.String("cpuprofile", "", "write a CPU profile of the run to this file (go tool pprof), completed at shutdown")
	fs.Usage = func() { usage(stderr, fs) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return usageError{err}
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected argument %q (see airband -h)\n", fs.Arg(0))
		return usageError{errors.New("unexpected argument")}
	}
	if *showVersion {
		fmt.Fprintf(stdout, "FD Airband %s (%s %s/%s)\n", version.String(), runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return nil
	}

	if *cpuProfile != "" {
		stop, err := startCPUProfile(*cpuProfile)
		if err != nil {
			return err
		}
		defer stop()
	}

	cfgPath, err := filepath.Abs(*configPath)
	if err != nil {
		return fmt.Errorf("config path: %w", err)
	}
	data := *dataDir
	if data != "" {
		if data, err = filepath.Abs(data); err != nil {
			return fmt.Errorf("data path: %w", err)
		}
	}

	if h.Preflight != nil && !*noSetupCheck {
		h.Preflight(ctx, cfgPath, stdout, stderr)
		if ctx.Err() != nil {
			return nil
		}
	}

	prof := engine.DetectProfile()
	opts := app.Options{ConfigPath: cfgPath, DataDir: data, Standalone: true, Logf: log.Printf, Profile: prof}
	if h.Adjust != nil {
		h.Adjust(&opts)
	}
	rec, err := app.New(opts)
	if err != nil {
		return err
	}
	// The receiver owns every dongle: whatever happens below, release them.
	defer rec.Close()
	manageProcs(ctx, prof, func() float64 { return pipelineLoad(rec.Engine()) }, log.Printf)

	addr := rec.Config().Web.Listen
	if *listen != "" {
		addr = *listen
	}
	ln, err := net.Listen(listenNetwork(addr), addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	warnIfExposed(ln.Addr(), rec.Config().Web.Auth.Enabled)

	srv := &http.Server{
		Handler:           recoverPanics(rec.Handler(), log.Printf),
		ReadHeaderTimeout: 10 * time.Second,
		// No Read/WriteTimeout: the spectrum, audio and event WebSockets and the
		// recording downloads are long-lived.
		ErrorLog: log.New(os.Stderr, "airband: http: ", log.LstdFlags|log.Lmsgprefix),
	}
	serveErr := make(chan error, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				serveErr <- fmt.Errorf("server goroutine panic: %v\n%s", p, debug.Stack())
			}
		}()
		serveErr <- srv.Serve(ln)
	}()
	log.Printf("airband %s listening on %s (config %s)", version.String(), ln.Addr(), cfgPath)
	printBanner(stdout, version.String(), cfgPath, ln.Addr(), rec.Config().Web.Auth.Enabled)
	if h.OnListen != nil {
		h.OnListen(ln.Addr())
	}

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("server: %w", err)
		}
		return nil
	case <-ctx.Done():
	}

	log.Printf("airband: shutting down")
	// End the WebSockets and every dongle first: Server.Shutdown does not wait
	// for hijacked connections, and a receiver that is closing must not keep
	// streaming to clients.
	_ = rec.Close()
	sctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		_ = srv.Close()
	}
	return nil
}

// startCPUProfile starts profiling into path and returns the function that
// completes the file.
func startCPUProfile(path string) (func(), error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("cpu profile: %w", err)
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("cpu profile: %w", err)
	}
	return func() {
		pprof.StopCPUProfile()
		if err := f.Close(); err != nil {
			log.Printf("cpu profile: %v", err)
		}
	}, nil
}

// recoverPanics keeps one failing request from taking the receiver (and every
// dongle it holds) down: it logs the panic with its stack and answers 500 when
// the response has not started. http.ErrAbortHandler is passed through, as
// net/http documents it.
func recoverPanics(next http.Handler, logf func(string, ...any)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			if p == http.ErrAbortHandler {
				panic(p)
			}
			logf("panic serving %s %s: %v\n%s", r.Method, r.URL.Path, p, debug.Stack())
			http.Error(w, "internal error", http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}

// warnIfExposed logs when the API is reachable from the network without the
// admin login: anyone could then retune the receiver and listen to it.
func warnIfExposed(a net.Addr, authEnabled bool) {
	if authEnabled {
		return
	}
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return
	}
	log.Printf("WARNING: %s is open to the network and web.auth.enabled is false in %s: anyone who can reach it can control the receiver", a, defaultConfig)
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
