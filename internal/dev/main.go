// Command dev builds and tests this module, advancing the build number first:
// every development build and every test run counts. It behaves the same on
// Windows, Linux and macOS. Run it from the repository root:
//
//	go run ./internal/dev test               go test, CGO_ENABLED=0
//	go run ./internal/dev race               go test -race (needs a C compiler)
//	go run ./internal/dev build              receiver for this machine, into bin/
//	go run ./internal/dev build all          every supported platform
//	go run ./internal/dev build linux/arm64  one or more platforms
//	go run ./internal/dev build -o file      this machine, into file
//	go run ./internal/dev bump               advance the number only
//
// One invocation advances the number once, whatever it builds. A plain
// "go build" or "go test" does not advance it.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
)

const binary = "fd-airband"

// platforms are the supported targets (64-bit only).
var platforms = []string{"linux/amd64", "linux/arm64", "windows/amd64", "darwin/amd64", "darwin/arm64"}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "dev:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: go run ./internal/dev test|race|build|bump")
	}
	command, rest := args[0], args[1:]
	switch command {
	case "test", "race", "build", "bump":
	default:
		return fmt.Errorf("unknown command %q", command)
	}
	var targets []target
	if command == "build" {
		var err error
		// Arguments are checked before the number advances.
		if targets, err = buildTargets(rest); err != nil {
			return err
		}
	}
	v, err := bump(".")
	if err != nil {
		return fmt.Errorf("%w (run from the repository root)", err)
	}
	fmt.Fprintln(os.Stderr, "dev: version", v)
	if command == "build" {
		refreshWinRes(".", v)
	}
	switch command {
	case "test":
		return goRun([]string{"CGO_ENABLED=0"}, "test", "-count=1", "./...")
	case "race":
		return goRun([]string{"CGO_ENABLED=1"}, "test", "-race", "-count=1", "./...")
	case "build":
		for _, t := range targets {
			env := []string{"CGO_ENABLED=0", "GOOS=" + t.os, "GOARCH=" + t.arch}
			if err := goRun(env, "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w",
				"-o", t.out, "./cmd/airband"); err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, "dev: built", t.out)
		}
	}
	return nil
}

type target struct{ os, arch, out string }

func buildTargets(args []string) ([]target, error) {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	out := fs.String("o", "", "output file (one platform only)")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	names := fs.Args()
	switch {
	case len(names) == 0:
		names = []string{runtime.GOOS + "/" + runtime.GOARCH}
	case len(names) == 1 && names[0] == "all":
		names = platforms
	}
	if *out != "" && len(names) != 1 {
		return nil, errors.New("-o takes exactly one platform")
	}
	var targets []target
	for _, name := range names {
		if !slices.Contains(platforms, name) {
			return nil, fmt.Errorf("unsupported platform %q (supported: %s)", name, strings.Join(platforms, ", "))
		}
		goos, arch, _ := strings.Cut(name, "/")
		file := *out
		if file == "" {
			file = "bin/" + binary + "-" + goos + "-" + arch
			if goos == "windows" {
				file += ".exe"
			}
		}
		targets = append(targets, target{os: goos, arch: arch, out: file})
	}
	return targets, nil
}

func goRun(env []string, args ...string) error {
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
