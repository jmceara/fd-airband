package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctor_PrintsTheReportAndChangesNothing(t *testing.T) {
	cfg := filepath.Join(testtmp.Dir(t), "airband.json")
	var out, errOut bytes.Buffer
	err := run(context.Background(), []string{"doctor", "-config", cfg}, &out, &errOut, hooks{})
	if err != nil && !errors.Is(err, errSetupIncomplete) {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "SDR diagnostic") || !strings.Contains(out.String(), "Nothing was installed or changed") {
		t.Fatal(out.String())
	}
	if _, err := os.Stat(cfg); err == nil {
		t.Fatal("doctor must not create the configuration")
	}
}

func TestDoctor_JSONAndUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	cfg := filepath.Join(testtmp.Dir(t), "airband.json")
	_ = run(context.Background(), []string{"doctor", "-json", "-config", cfg}, &out, &errOut, hooks{})
	if !strings.Contains(out.String(), `"items"`) {
		t.Fatal(out.String())
	}
	if err := run(context.Background(), []string{"doctor", "extra"}, &out, &errOut, hooks{}); !errors.As(err, new(usageError)) {
		t.Fatalf("an unexpected argument is a usage error: %v", err)
	}
}

func TestWantedDriversDefaultsToTheRTLSDR(t *testing.T) {
	if got := wantedDrivers(filepath.Join(testtmp.Dir(t), "none.json")); strings.Join(got, ",") != "rtlsdr" {
		t.Fatalf("%v", got)
	}
}

// TestHelpListsEveryCommandAndOption: the help is the user's only manual; a command or option missing from it is a bug.
func TestHelpListsEveryCommandAndOption(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := run(context.Background(), []string{"-h"}, &out, &errOut, hooks{}); !errors.Is(err, flag.ErrHelp) {
		t.Fatal(err)
	}
	for _, want := range []string{"airband setup", "airband doctor", "-check", "-config", "-data", "-listen", "-no-setup-check", "-cpuprofile", "-version", "-dry-run", "-with"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("help lacks %q:\n%s", want, errOut.String())
		}
	}
	for _, sub := range [][]string{{"doctor", "-h"}, {"setup", "-h"}} {
		out.Reset()
		errOut.Reset()
		if err := run(context.Background(), sub, &out, &errOut, hooks{}); !errors.Is(err, flag.ErrHelp) {
			t.Fatalf("%v: %v", sub, err)
		}
		if !strings.Contains(errOut.String(), "Usage: airband "+sub[0]) {
			t.Errorf("%v: %s", sub, errOut.String())
		}
	}
	errOut.Reset()
	_ = run(context.Background(), []string{"doctor", "-h"}, &out, &errOut, hooks{})
	for _, want := range []string{"-config", "-lib", "-json", "-v"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("doctor help lacks %q", want)
		}
	}
}
