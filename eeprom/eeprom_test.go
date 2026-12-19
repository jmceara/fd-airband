package eeprom

import (
	"context"
	"errors"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"os"
	"strings"
	"testing"
)

// report is what rtl_eeprom prints (format checked on real hardware).
func report(serial string) string {
	return "Found 1 device(s):\n  0:  Generic RTL2832U OEM\n\nCurrent configuration:\n__________\nVendor ID:\t\t0x0bda\n" +
		"Manufacturer:\t\tRealtek\nProduct:\t\tRTL2838UHIDIR\nSerial number:\t\t" + serial + "\nSerial number enabled:\tyes\n" +
		"Bias Tee always on:\tno\n__________\n"
}

// fakeTool emulates rtl_eeprom with a serial in memory.
type fakeTool struct {
	serial  string
	calls   [][]string
	stdin   []string
	failSet bool
	// readExit1: like the real tool, a read-only run ends with exit status 1
	// even after "Dump to ... successful."
	readExit1 bool
}

func (f *fakeTool) run(_ context.Context, _ string, args []string, stdin string) (string, error) {
	f.calls = append(f.calls, args)
	f.stdin = append(f.stdin, stdin)
	switch args[2] {
	case "-r":
		if err := os.WriteFile(args[3], []byte(strings.Repeat("\x28", 256)), 0o600); err != nil {
			return "", err
		}
		out := report(f.serial) + "Dump to " + args[3] + " successful.\n"
		if f.readExit1 {
			return out, errors.New("exit status 1")
		}
		return out, nil
	case "-s":
		if f.failSet {
			return report(f.serial) + "Error while writing EEPROM: -1\n", errors.New("exit status 1")
		}
		old := f.serial
		f.serial = args[3]
		return report(old) + "New configuration:\n" + report(args[3]) + "Write new configuration to device [y/n]? \nConfiguration successfully written.\nPlease replug the device for changes to take effect.\n", nil
	}
	return "", errors.New("unexpected args")
}

func TestSetSerial_BacksUpWritesOnlyTheSerialAndReadsBack(t *testing.T) {
	f := &fakeTool{serial: "00000001"}
	dir := testtmp.Dir(t)
	res, err := Writer{Run: f.run}.SetSerial(context.Background(), 1, "AB000002", dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Old != "00000001" || res.Serial != "AB000002" || !fileHasData(res.Backup) {
		t.Errorf("result %+v", res)
	}
	want := [][]string{{"-d", "1", "-r"}, {"-d", "1", "-s", "AB000002"}, {"-d", "1", "-r"}}
	if len(f.calls) != 3 {
		t.Fatalf("calls %v", f.calls)
	}
	for i, w := range want {
		for j, a := range w {
			if f.calls[i][j] != a {
				t.Errorf("call %d = %v, want prefix %v", i, f.calls[i], w)
			}
		}
	}
	if f.stdin[1] != "y\n" {
		t.Errorf("write confirmation %q", f.stdin[1])
	}
	for _, c := range f.calls {
		for _, a := range c {
			if a == "-b" || a == "-w" || a == "-g" {
				t.Errorf("touched more than the serial: %v", c)
			}
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("backup dir has %d files, want only the backup", len(entries))
	}
}

func TestSetSerial_RefusesBadSerialsAndReportsAFailedWrite(t *testing.T) {
	f := &fakeTool{serial: "00000001"}
	w := Writer{Run: f.run}
	for _, s := range []string{"", "123456789", "a b", "x;rm", "ção"} {
		if _, err := w.SetSerial(context.Background(), 0, s, testtmp.Dir(t)); !errors.Is(err, ErrBadSerial) {
			t.Errorf("%q: %v", s, err)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("tool ran for a bad serial: %v", f.calls)
	}
	f.failSet = true
	res, err := w.SetSerial(context.Background(), 0, "00000002", testtmp.Dir(t))
	if err == nil || !fileHasData(res.Backup) || f.serial != "00000001" {
		t.Errorf("failed write: err=%v res=%+v serial=%s", err, res, f.serial)
	}
}

func TestSetSerial_SameSerialWritesNothing(t *testing.T) {
	f := &fakeTool{serial: "00000007"}
	if _, err := (Writer{Run: f.run}).SetSerial(context.Background(), 0, "00000007", testtmp.Dir(t)); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 {
		t.Errorf("calls %v", f.calls)
	}
}

// The real rtl_eeprom (checked on an RTL-SDR Blog V3) exits with status 1
// after a successful read-only dump; that must not be taken as a failed read.
func TestSetSerial_RegressionReadExitsOneAfterADump(t *testing.T) {
	f := &fakeTool{serial: "00000001", readExit1: true}
	res, err := (Writer{Run: f.run}).SetSerial(context.Background(), 0, "00000003", testtmp.Dir(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.Old != "00000001" || f.serial != "00000003" || len(f.calls) != 3 {
		t.Errorf("res %+v serial %s calls %v", res, f.serial, f.calls)
	}
}

func TestSetSerial_NoTool(t *testing.T) {
	_, err := Writer{Program: "no-such-rtl_eeprom-tool"}.SetSerial(context.Background(), 0, "00000002", testtmp.Dir(t))
	if !errors.Is(err, ErrNoTool) {
		t.Errorf("err = %v", err)
	}
}

// TestSetSerial_RealDongleSameSerial runs the real rtl_eeprom against a
// dongle without changing it: asked for the serial it already has, SetSerial
// reads and backs up the EEPROM and writes nothing. It runs only when
// FD_EEPROM_PROGRAM (the tool), FD_EEPROM_INDEX and
// FD_EEPROM_SERIAL (the dongle's current serial) are set.
func TestSetSerial_RealDongleSameSerial(t *testing.T) {
	prog, idx, serial := os.Getenv("FD_EEPROM_PROGRAM"), os.Getenv("FD_EEPROM_INDEX"), os.Getenv("FD_EEPROM_SERIAL")
	if prog == "" || idx == "" || serial == "" {
		t.Skip("set FD_EEPROM_PROGRAM, FD_EEPROM_INDEX and FD_EEPROM_SERIAL to run against a real dongle")
	}
	index := 0
	for _, c := range idx {
		index = index*10 + int(c-'0')
	}
	dir := testtmp.Dir(t)
	res, err := Writer{Program: prog}.SetSerial(context.Background(), index, serial, dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Old != serial || res.Serial != serial {
		t.Fatalf("result %+v, want serial %q unchanged", res, serial)
	}
	if st, err := os.Stat(res.Backup); err != nil || st.Size() == 0 {
		t.Fatalf("backup %q: %v", res.Backup, err)
	}
}
