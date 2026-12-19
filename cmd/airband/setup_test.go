package main

import (
	"context"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"io"
	"testing"
)

func TestRun_PreflightAndTheFlagThatSkipsIt(t *testing.T) {
	for _, skip := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		called := false
		args := []string{"-config", testtmp.Dir(t) + "/airband.json"}
		if skip {
			args = append(args, "-no-setup-check")
		}
		// Cancelling inside the preflight ends run before it opens anything.
		h := hooks{Adjust: fakeDrivers, Preflight: func(context.Context, string, io.Writer, io.Writer) {
			called = true
			cancel()
		}}
		if skip {
			h.OnListen = nil
			cancel()
		}
		if err := run(ctx, args, io.Discard, io.Discard, h); err != nil && !skip {
			t.Fatal(err)
		}
		cancel()
		if called == skip {
			t.Errorf("skip=%v called=%v", skip, called)
		}
	}
}
