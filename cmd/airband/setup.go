package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/jmceara/fd-airband/setup"
)

// errSetupIncomplete ends the setup command with exit code 1; the report has
// already said what is missing.
var errSetupIncomplete = errors.New("something required is missing")

func setupOptions(configPath string, stdout, stderr io.Writer, h hooks) setup.Options {
	o := setup.Options{ConfigPath: configPath, In: os.Stdin, Out: stdout, Err: stderr, System: setup.Host(),
		Interactive: setup.IsTerminal(os.Stdin) && setup.IsTerminal(os.Stdout)}
	if h.Setup != nil {
		h.Setup(&o)
	}
	return o
}

// preflight offers the setup when something required is missing.
func preflight(ctx context.Context, configPath string, stdout, stderr io.Writer) {
	setup.Offer(ctx, setupOptions(configPath, stdout, stderr, hooks{}), log.Printf)
}

// pause waits for Enter.
func pause(in io.Reader, out io.Writer) {
	fmt.Fprint(out, "\nPress Enter to close this window.")
	_, _ = bufio.NewReader(in).ReadString('\n')
}

func runSetup(ctx context.Context, args []string, stdout, stderr io.Writer, h hooks) error {
	fs := flag.NewFlagSet("airband setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", firstNonEmpty(os.Getenv(envConfig), defaultConfig),
		"path of airband.json, to check only what it uses; env "+envConfig)
	check := fs.Bool("check", false, "report only; change nothing")
	dryRun := fs.Bool("dry-run", false, "show every step and change nothing")
	with := fs.String("with", "", "also check these, comma separated: rtlsdr, airspy, soapy, opus, ffmpeg")
	fs.Usage = func() {
		fmt.Fprint(stderr, "Usage: airband setup [options]\n\nChecks this computer and offers to install what is missing (libraries, USB driver).\nExit code 1 when something required is missing.\n\nOptions:\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return usageError{err}
	}
	names, err := setup.ParseWith(*with)
	if err == nil && fs.NArg() > 0 {
		err = fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return usageError{err}
	}
	o := setupOptions(*configPath, stdout, stderr, h)
	o.With, o.DryRun = names, *dryRun
	action := setup.Install
	if *check {
		action = setup.Check
	}
	complete, err := action(ctx, o)
	if err != nil {
		return err
	}
	if !complete {
		return errSetupIncomplete
	}
	return nil
}
