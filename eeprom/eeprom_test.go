package eeprom

import (
	"context"
	"errors"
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
}

func (f *fakeTool) run(_ context.Context, _ string, args []string, stdin string) (string, error) {
	f.calls = append(f.calls, args)
	f.stdin = append(f.stdin, stdin)
	switch args[2] {
	case "-r":
		if err := os.WriteFile(args[3], []byte(strings.Repeat("\x28", 256)), 0o600); err != nil {
			return "", err
		}
		return report(f.serial) + "Dump to " + args[3] + " successful.\n", nil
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
	dir := t.TempDir()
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
		if _, err := w.SetSerial(context.Background(), 0, s, t.TempDir()); !errors.Is(err, ErrBadSerial) {
			t.Errorf("%q: %v", s, err)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("tool ran for a bad serial: %v", f.calls)
	}
	f.failSet = true
	res, err := w.SetSerial(context.Background(), 0, "00000002", t.TempDir())
	if err == nil || !fileHasData(res.Backup) || f.serial != "00000001" {
		t.Errorf("failed write: err=%v res=%+v serial=%s", err, res, f.serial)
	}
}

func TestSetSerial_SameSerialWritesNothing(t *testing.T) {
	f := &fakeTool{serial: "00000007"}
	if _, err := (Writer{Run: f.run}).SetSerial(context.Background(), 0, "00000007", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 {
		t.Errorf("calls %v", f.calls)
	}
}

func TestSetSerial_NoTool(t *testing.T) {
	_, err := Writer{Program: "no-such-rtl_eeprom-tool"}.SetSerial(context.Background(), 0, "00000002", t.TempDir())
	if !errors.Is(err, ErrNoTool) {
		t.Errorf("err = %v", err)
	}
}
