package setup

import (
	"bytes"
	"context"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func check(t *testing.T, o Options, out *bytes.Buffer) (bool, string) {
	t.Helper()
	complete, err := Check(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return complete, out.String()
}

func TestCheckWindows_CleanComputerMissesTheRTLSDRLibrary(t *testing.T) {
	var out bytes.Buffer
	f := &fake{}
	complete, text := check(t, f.options("windows", &out), &out)
	if complete || !strings.Contains(text, "[MISSING]  RTL-SDR library") {
		t.Fatalf("complete=%v\n%s", complete, text)
	}
	if len(f.commands)+len(f.downloads) != 0 {
		t.Fatal("a check must change nothing")
	}
}

func TestCheckWindows_OptionalAndOutputsDoNotFailTheCheck(t *testing.T) {
	var out bytes.Buffer
	f := &fake{files: map[string]bool{nativePath("rtlsdr.dll"): true},
		usb: `USB\VID_0BDA&PID_2838\1|usbccgp` + "\r\n" + `USB\VID_0BDA&PID_2838&MI_00\2|WinUSB` + "\r\n"}
	o := f.options("windows", &out)
	o.With = []string{"opus", "ffmpeg"}
	complete, text := check(t, o, &out)
	if !complete || !strings.Contains(text, "uses the WinUSB driver") || !strings.Contains(text, "libopus (Opus") {
		t.Fatalf("complete=%v\n%s", complete, text)
	}
}

func TestCheckWindows_DongleWithoutWinUSB(t *testing.T) {
	var out bytes.Buffer
	f := &fake{files: map[string]bool{nativePath("rtlsdr.dll"): true},
		usb: `USB\VID_0BDA&PID_2838&MI_00\A|WinUSB` + "\n" + `USB\VID_0BDA&PID_2832\B|RTL2832UUSB` + "\n"}
	complete, text := check(t, f.options("windows", &out), &out)
	if complete || !strings.Contains(text, "without the WinUSB driver") {
		t.Fatalf("complete=%v\n%s", complete, text)
	}
}

func TestConfigNeeds_BrokenFileKeepsTheDefaultReceiver(t *testing.T) {
	path := filepath.Join(testtmp.Dir(t), "airband.json")
	if err := os.WriteFile(path, []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := configNeeds(path); err == nil || !n.rtlsdr {
		t.Fatalf("a broken file must be reported and keep the default receiver: %+v %v", n, err)
	}
}

type exit int

func (e exit) Error() string { return "exit" }
func (e exit) ExitCode() int { return int(e) }

func TestCheckLinux_RunsTheEmbeddedScripts(t *testing.T) {
	var out bytes.Buffer
	f := &fake{exit: exit(1)}
	o := f.options("linux", &out)
	o.With = []string{"airspy"}
	var script string
	run := o.System.Run
	o.System.Run = func(ctx context.Context, c Command) error {
		dir := filepath.Dir(c.Args[0])
		for _, name := range []string{"run.sh", "lib.sh", "deps.json", "install-rtlsdr-blog.sh", "install-airspy.sh", "install-soapy.sh"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				t.Error(err)
			}
		}
		script = c.Args[0]
		return run(ctx, c)
	}
	complete, _ := check(t, o, &out)
	if complete || len(f.commands) != 1 {
		t.Fatalf("complete=%v commands=%d", complete, len(f.commands))
	}
	c := f.commands[0]
	if c.Name != "bash" || strings.Join(c.Args[1:], " ") != "check --with airspy" || c.Env[0] != "FD_DRY_RUN=0" {
		t.Fatalf("%+v", c)
	}
	if _, err := os.Stat(filepath.Dir(script)); !os.IsNotExist(err) {
		t.Error("the extracted scripts were left behind")
	}
}

func TestParseWith(t *testing.T) {
	if got, err := ParseWith("rtlsdr, opus"); err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	if _, err := ParseWith("x"); err == nil {
		t.Fatal("unknown name accepted")
	}
}
