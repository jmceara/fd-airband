// Package deploy_test guards the installer scripts: the dependency file
// both run.sh and run.ps1 read, the encoding rules of the scripts and, where a
// Linux bash exists, the ask-before-changing behaviour of run.sh. Nothing here
// installs anything: the shell tests run against a fake system tree
// (FD_SYSROOT) with FD_DRY_RUN=1 or with nothing missing.
package deploy_test

import (
	"bytes"
	"encoding/json"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

type winLibrary struct {
	Label, URL, SHA256, Folder string
	Files                      []string
}

func TestDepsJSON(t *testing.T) {
	var d struct {
		RTLSDRBlog struct {
			Repo, Tag, Commit string
			BuildPackages     []string `json:"build_packages"`
		} `json:"rtlsdr_blog"`
		USB     map[string][]string `json:"usb"`
		Apt     map[string][]string `json:"apt"`
		Brew    map[string][]string `json:"brew"`
		Windows struct {
			NativeSubdir string                `json:"native_subdir"`
			Libraries    map[string]winLibrary `json:"libraries"`
		} `json:"windows"`
	}
	raw := read(t, "deps.json")
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatalf("deps.json: %v", err)
	}
	if bytes.Contains(raw, []byte(`\`)) {
		t.Error("deps.json: the awk parser of lib.sh does not handle escapes")
	}
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(d.RTLSDRBlog.Commit) || d.RTLSDRBlog.Tag == "" {
		t.Errorf("rtlsdr_blog must pin a tag and a full commit: %+v", d.RTLSDRBlog)
	}
	for _, name := range []string{"airspy", "soapy", "opus", "ffmpeg", "aplay"} {
		if len(d.Apt[name]) == 0 {
			t.Errorf("apt.%s is empty", name)
		}
	}
	for _, name := range []string{"rtlsdr", "airspy", "soapy", "opus", "ffmpeg"} {
		if len(d.Brew[name]) == 0 {
			t.Errorf("brew.%s is empty", name)
		}
	}
	for _, name := range []string{"rtlsdr", "airspy"} {
		l := d.Windows.Libraries[name]
		if !strings.HasPrefix(l.URL, "https://") || !regexp.MustCompile(`^[0-9A-F]{64}$`).MatchString(l.SHA256) ||
			l.Folder == "" || len(l.Files) == 0 {
			t.Errorf("windows.libraries.%s needs an https url, a SHA-256, a folder and files: %+v", name, l)
		}
	}
	// The Go loader looks for the libraries in this folder (fd-sdr/driver/native).
	if d.Windows.NativeSubdir != "FD/native" {
		t.Errorf("windows.native_subdir = %q", d.Windows.NativeSubdir)
	}
}

func TestScriptEncoding(t *testing.T) {
	sh, _ := filepath.Glob("*.sh")
	ps, _ := filepath.Glob("*.ps1")
	if len(sh) == 0 || len(ps) == 0 {
		t.Fatalf("scripts missing: sh=%v ps1=%v", sh, ps)
	}
	for _, f := range sh {
		b := read(t, f)
		if !bytes.HasPrefix(b, []byte("#!/usr/bin/env bash\n")) {
			t.Errorf("%s: want a bash shebang", f)
		}
		if bytes.ContainsRune(b, '\r') {
			t.Errorf("%s: must have LF line endings", f)
		}
	}
	for _, f := range ps {
		for i, c := range read(t, f) {
			if c > 126 {
				t.Errorf("%s: non-ASCII byte at offset %d (PowerShell 5.1 reads it as ANSI)", f, i)
				break
			}
		}
	}
}

func TestShellDepsParserMatchesJSON(t *testing.T) {
	out, err := bash(t, nil, "", "-c", `. ./lib.sh; deps rtlsdr_blog.commit; deps_line apt.soapy; echo; deps usb.rtlsdr; deps windows.libraries.airspy.folder`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := "aed0ea19f3a273370a13c9009b96313c75d54c7b\n" +
		"libsoapysdr0.8 soapysdr0.8-module-rtlsdr soapysdr0.8-module-airspy\n" +
		"0bda:2832\n0bda:2838\n" +
		"airspy_host_tools_win32_x86_x64_v1_0_10/x64\n"
	if out != want {
		t.Errorf("deps parser:\n got %q\nwant %q", out, want)
	}
}

func TestRunShWithoutTerminalInstallsNothing(t *testing.T) {
	out, err := bash(t, []string{"FD_SYSROOT=" + testtmp.Dir(t), "FD_SDR_USER=root"}, "", "run.sh", "run")
	if err == nil || !strings.Contains(out, "nothing was installed") {
		t.Errorf("want a clear failure, got err=%v\n%s", err, out)
	}
}

func TestRunShDryRunAnsweringOnlyS(t *testing.T) {
	env := []string{"FD_SYSROOT=" + testtmp.Dir(t), "FD_SDR_USER=root", "FD_DRY_RUN=1", "FD_ASSUME_TTY=1"}
	out, err := bash(t, env, strings.Repeat("s\n", 6), "run.sh", "run")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"git clone", "aed0ea19f3a273370a13c9009b96313c75d54c7b", "blacklist dvb_usb_rtl28xxu",
		`ATTRS{idProduct}=="2838"`, "the receiver is not started"} {
		if !strings.Contains(out, want) {
			t.Errorf("output misses %q\n%s", want, out)
		}
	}
}

// A freshly installed Debian has never run "apt-get update": every install then fails with "Unable to locate package".
// The installers refresh the index first when the machine has none, and only then.
func TestRunShRefreshesAnEmptyAptIndex_Regression20261205(t *testing.T) {
	run := func(root string) string {
		env := []string{"FD_SYSROOT=" + root, "FD_SDR_USER=root", "FD_DRY_RUN=1", "FD_ASSUME_TTY=1"}
		out, err := bash(t, env, strings.Repeat("s\n", 6), "install-rtlsdr-blog.sh")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return out
	}
	empty := run(testtmp.Dir(t))
	update, install := strings.Index(empty, "apt-get update"), strings.Index(empty, "apt-get install")
	if update < 0 || install < 0 || update > install {
		t.Errorf("an empty package index must be refreshed before the install:\n%s", empty)
	}
	root := testtmp.Dir(t)
	write(t, filepath.Join(root, "var/lib/apt/lists/deb.debian.org_debian_dists_trixie_main_binary-amd64_Packages.xz"), "x", 0o644)
	if out := run(root); strings.Contains(out, "apt-get update") {
		t.Errorf("a machine with a package index must not be refreshed again:\n%s", out)
	}
}

func TestRunShDeclinedSkipsAndFails(t *testing.T) {
	env := []string{"FD_SYSROOT=" + testtmp.Dir(t), "FD_SDR_USER=root", "FD_ASSUME_TTY=1"}
	out, err := bash(t, env, "n\nn\n", "run.sh", "setup")
	if err == nil || !strings.Contains(out, "Installation skipped") || strings.Contains(out, "git clone") {
		t.Errorf("a declined installation must run nothing and fail: err=%v\n%s", err, out)
	}
}

// With nothing missing run.sh asks nothing and hands its arguments to the receiver.
func TestRunShStartsTheReceiverWhenNothingIsMissing(t *testing.T) {
	root := testtmp.Dir(t)
	write(t, filepath.Join(root, "usr/local/lib/librtlsdr.so.0"), "", 0o644)
	write(t, filepath.Join(root, "etc/udev/rules.d/rtl-sdr.rules"), "2832\n2838\n", 0o644)
	write(t, filepath.Join(root, "etc/modprobe.d/rtl.conf"), "blacklist dvb_usb_rtl28xxu\n", 0o644)
	fake := filepath.Join(root, "receiver")
	write(t, fake, "#!/bin/sh\necho receiver-args: \"$@\"\n", 0o755)
	env := []string{"FD_SYSROOT=" + root, "FD_SDR_USER=root", "AIRBAND_BIN=" + fake}
	out, err := bash(t, env, "", "run.sh", "run", "--", "-listen", ":0")
	if err != nil || !strings.Contains(out, "receiver-args: -listen :0") {
		t.Errorf("err=%v\n%s", err, out)
	}
}

func bash(t *testing.T, env []string, stdin string, args ...string) (string, error) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("run.sh behaviour is tested on Linux")
	}
	cmd := exec.Command("bash", args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}
