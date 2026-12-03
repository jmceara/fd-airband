// Package eeprom gives an RTL-SDR dongle its own serial number by running the
// external rtl_eeprom tool (librtlsdr, GPL: run as a separate process, never
// linked or ported). Identical dongles ship with the same serial; the serial is
// the only identity that survives moving cables between USB ports.
//
// Every write first dumps the whole EEPROM to a backup file, writes only the
// serial string (never the bias-tee or any other field) and reads the EEPROM
// back to confirm. The new serial shows on USB only after the dongle is
// unplugged and plugged in again.
package eeprom

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrNoTool: rtl_eeprom is not installed (package rtl-sdr / the RTL-SDR Blog build).
var ErrNoTool = errors.New("rtl_eeprom not found: install the rtl-sdr tools")

// ErrBadSerial: the requested serial is not 1–8 letters or digits.
var ErrBadSerial = errors.New("the serial must be 1 to 8 letters or digits")

var serialPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,8}$`)

// ValidSerial reports whether s can be written (short, ASCII letters and
// digits: fits every EEPROM layout and is safe on a command line).
func ValidSerial(s string) bool { return serialPattern.MatchString(s) }

// Runner runs a program with stdin and returns its combined output.
type Runner func(ctx context.Context, program string, args []string, stdin string) (string, error)

// Writer runs rtl_eeprom.
type Writer struct {
	// Program is the tool (default "rtl_eeprom", searched in PATH).
	Program string
	// Run executes it (default: os/exec with the context's deadline).
	Run Runner
	// Timeout bounds each run (default 30 s).
	Timeout time.Duration
}

// Result is what SetSerial did.
type Result struct {
	Old    string `json:"old"`
	Serial string `json:"serial"`
	Backup string `json:"backup"`
}

func (w Writer) program() string {
	if w.Program != "" {
		return w.Program
	}
	return "rtl_eeprom"
}

// Available reports whether the tool can be found.
func (w Writer) Available() bool {
	if w.Run != nil {
		return true
	}
	_, err := exec.LookPath(w.program())
	return err == nil
}

// SetSerial writes serial to the dongle at librtlsdr index after saving the
// EEPROM to a new file in backupDir. The dongle must not be open elsewhere.
func (w Writer) SetSerial(ctx context.Context, index int, serial, backupDir string) (Result, error) {
	if !ValidSerial(serial) {
		return Result{}, ErrBadSerial
	}
	if index < 0 {
		return Result{}, fmt.Errorf("eeprom: bad device index %d", index)
	}
	prog := w.program()
	if w.Run == nil {
		p, err := exec.LookPath(prog)
		if err != nil {
			return Result{}, ErrNoTool
		}
		prog = p
	}
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		return Result{}, fmt.Errorf("eeprom: backup dir: %w", err)
	}
	dev := strconv.Itoa(index)
	backup := filepath.Join(backupDir, "eeprom-"+time.Now().UTC().Format("20060102-150405")+"-dev"+dev+".bin")

	out, err := w.run(ctx, prog, []string{"-d", dev, "-r", backup}, "")
	if err != nil && !dumped(out) {
		return Result{}, fmt.Errorf("eeprom: reading the EEPROM failed: %w: %s", err, tail(out))
	}
	old, ok := serialOf(out)
	if !ok || !fileHasData(backup) {
		return Result{}, fmt.Errorf("eeprom: could not read the EEPROM (no valid configuration): %s", tail(out))
	}
	res := Result{Old: old, Serial: serial, Backup: backup}
	if old == serial {
		return res, nil
	}

	out, err = w.run(ctx, prog, []string{"-d", dev, "-s", serial}, "y\n")
	if err != nil || !strings.Contains(strings.ToLower(out), "successfully written") {
		return res, fmt.Errorf("eeprom: writing the serial failed (backup kept in %s): %v: %s", backup, err, tail(out))
	}

	verify := backup + ".after"
	out, err = w.run(ctx, prog, []string{"-d", dev, "-r", verify}, "")
	_ = os.Remove(verify)
	got, ok := serialOf(out)
	if (err != nil && !dumped(out)) || !ok || got != serial {
		return res, fmt.Errorf("eeprom: the EEPROM reads back serial %q, not %q (backup in %s): %s", got, serial, backup, tail(out))
	}
	return res, nil
}

func (w Writer) run(ctx context.Context, prog string, args []string, stdin string) (string, error) {
	to := w.Timeout
	if to <= 0 {
		to = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	if w.Run != nil {
		return w.Run(ctx, prog, args, stdin)
	}
	cmd := exec.CommandContext(ctx, prog, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var b bytes.Buffer
	cmd.Stdout, cmd.Stderr = &b, &b
	err := cmd.Run()
	return b.String(), err
}

// dumped reports whether a read-only run saved the EEPROM. rtl_eeprom ends a
// run that changes nothing with exit status 1 even after a good dump, so the
// exit status alone cannot tell a failed read.
func dumped(out string) bool {
	return strings.Contains(out, "Dump to ") && strings.Contains(out, " successful.")
}

// serialOf reads "Serial number:  X" from rtl_eeprom's report of the current
// configuration (the first one printed; a write prints the new one after it).
func serialOf(out string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(k) == "Serial number" {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func fileHasData(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Size() > 0
}

// tail keeps the last lines of a tool's output for an error message.
func tail(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) > 4 {
		lines = lines[len(lines)-4:]
	}
	return strings.Join(lines, " | ")
}
