package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-sdr/diag"
)

// runDoctor explains why no dongle is found: the library, its architecture, the USB driver (WinUSB on Windows, the
// television driver and access rule on Linux) and what each driver lists. It only reads: nothing is installed or
// changed (`setup` does that).
func runDoctor(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("airband doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", firstNonEmpty(os.Getenv(envConfig), defaultConfig),
		"path of airband.json: the drivers of its receivers are the ones checked; env "+envConfig)
	lib := fs.String("lib", "", "native library file or folder to use instead of the usual places")
	verbose := fs.Bool("v", false, "every place searched for a library, and the environment")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	fs.Usage = func() {
		fmt.Fprint(stderr, "Usage: airband doctor [options]\n\nExplains why no dongle is found. It reads only: nothing is installed or changed (setup does that).\nExit code 1 when something stops a wanted dongle from working.\n\nOptions:\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return usageError{err}
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected argument %q\n", fs.Arg(0))
		return usageError{errors.New("unexpected argument")}
	}
	rep := diag.Run(ctx, diag.Options{Lib: *lib, Verbose: *verbose, Want: wantedDrivers(*configPath)})
	if *asJSON {
		if err := rep.WriteJSON(stdout); err != nil {
			return err
		}
	} else {
		rep.WriteText(stdout)
	}
	if rep.Failed() {
		return errSetupIncomplete // exit code 1; the report has said what is wrong
	}
	return nil
}

// wantedDrivers are the drivers the receivers of the configuration use (an RTL-SDR when there is none).
func wantedDrivers(path string) []string {
	want := map[string]bool{}
	if c, err := config.Load(path); err == nil {
		for _, d := range c.Devices {
			if d.Enabled {
				want[d.Driver] = true
			}
		}
	}
	if len(want) == 0 {
		want["rtlsdr"] = true
	}
	var out []string
	for _, n := range []string{"rtlsdr", "airspy", "airspyhf", "soapy"} {
		if want[n] {
			out = append(out, n)
		}
	}
	return out
}
