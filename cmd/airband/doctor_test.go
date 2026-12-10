package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctor_PrintsTheReportAndChangesNothing(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "airband.json")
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
	cfg := filepath.Join(t.TempDir(), "airband.json")
	_ = run(context.Background(), []string{"doctor", "-json", "-config", cfg}, &out, &errOut, hooks{})
	if !strings.Contains(out.String(), `"items"`) {
		t.Fatal(out.String())
	}
	if err := run(context.Background(), []string{"doctor", "extra"}, &out, &errOut, hooks{}); !errors.As(err, new(usageError)) {
		t.Fatalf("an unexpected argument is a usage error: %v", err)
	}
}

func TestWantedDriversDefaultsToTheRTLSDR(t *testing.T) {
	if got := wantedDrivers(filepath.Join(t.TempDir(), "none.json")); strings.Join(got, ",") != "rtlsdr" {
		t.Fatalf("%v", got)
	}
}
