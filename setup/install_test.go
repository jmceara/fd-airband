package setup

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmceara/fd-airband/deploy"
)

func zipOf(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, n := range names {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(n))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func library(archive []byte) deploy.Library {
	sum := sha256.Sum256(archive)
	return deploy.Library{SHA256: strings.ToUpper(hex.EncodeToString(sum[:])), Folder: "x64", Files: []string{"rtlsdr.dll"}}
}

func TestInstallLibrary_UnpacksOnlyTheDLLsOfTheFolder(t *testing.T) {
	archive := zipOf(t, "x64/rtlsdr.dll", "x64/dependency.dll", "x64/tool.exe", "x86/rtlsdr.dll", "readme.txt")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(archive) }))
	t.Cleanup(srv.Close)
	lib := library(archive)
	lib.URL = srv.URL
	dest := filepath.Join(testtmp.Dir(t), "native")
	o := Options{System: Host()}
	if err := installLibrary(context.Background(), o, lib, dest); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dest)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, " "); got != "dependency.dll rtlsdr.dll" {
		t.Fatalf("installed %q", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "rtlsdr.dll")); string(b) != "x64/rtlsdr.dll" {
		t.Fatalf("wrong file: %q", b)
	}
}

func TestInstallLibrary_RefusesWithoutWritingAnything(t *testing.T) {
	good := zipOf(t, "x64/rtlsdr.dll")
	for name, tc := range map[string]struct {
		archive []byte
		sha     string
	}{
		"wrong hash":     {good, strings.Repeat("0", 64)},
		"path traversal": {zipOf(t, "x64/rtlsdr.dll", "x64/../../evil.dll"), ""},
		"absolute path":  {zipOf(t, "x64/rtlsdr.dll", "/evil.dll"), ""},
		"backslash":      {zipOf(t, "x64/rtlsdr.dll", `x64\..\evil.dll`), ""},
		"missing file":   {zipOf(t, "x64/other.dll"), ""},
		"not a zip":      {[]byte("<html>"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			lib := library(tc.archive)
			if tc.sha != "" {
				lib.SHA256 = tc.sha
			}
			dest := filepath.Join(testtmp.Dir(t), "native")
			o := (&fake{archive: tc.archive}).options("windows", &bytes.Buffer{})
			if err := installLibrary(context.Background(), o, lib, dest); err == nil {
				t.Fatal("accepted")
			}
			if _, err := os.Stat(dest); !os.IsNotExist(err) {
				t.Fatal("something was written")
			}
		})
	}
}

func TestInstallWindows_NothingWithoutAYes(t *testing.T) {
	for name, tc := range map[string]struct {
		input               string
		interactive, dryRun bool
	}{
		"enter":       {"\n\n\n\n\n\n", true, false},
		"no":          {"n\nn\nn\nn\n", true, false},
		"end":         {"", true, false},
		"no terminal": {"y\ny\ny\ny\n", false, false},
		"dry run":     {"y\ny\ny\ny\n", true, true},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			f := &fake{programs: map[string]bool{"winget": true},
				usb: `USB\VID_0BDA&PID_2838\1|RTL2832UUSB` + "\n"}
			o := f.options("windows", &out)
			o.With = []string{"airspy", "ffmpeg"}
			o.In, o.Interactive, o.DryRun = strings.NewReader(tc.input), tc.interactive, tc.dryRun
			complete, err := Install(context.Background(), o)
			if err != nil || complete {
				t.Fatal(complete, err)
			}
			if len(f.commands)+len(f.downloads) != 0 {
				t.Fatalf("ran %v, downloaded %v", f.commands, f.downloads)
			}
		})
	}
}

func TestInstallWindows_YesDownloadsAndChecksTheHash(t *testing.T) {
	var out bytes.Buffer
	f := &fake{archive: []byte("not the real archive")}
	o := f.options("windows", &out)
	o.In, o.Interactive = strings.NewReader("s\n"), true
	complete, err := Install(context.Background(), o)
	if err != nil || complete || len(f.downloads) != 1 || !strings.Contains(out.String(), "SHA-256") ||
		!strings.Contains(out.String(), "installation failed") {
		t.Fatal(complete, err, f.downloads, out.String())
	}
}

func TestInstallLinux_DryRunNeverRunsForReal(t *testing.T) {
	var out bytes.Buffer
	f := &fake{}
	o := f.options("linux", &out)
	o.DryRun = true
	if _, err := Install(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	c := f.commands[0]
	if c.Args[1] != "setup" || strings.Join(c.Env[:2], " ") != "FD_DRY_RUN=1 FD_ASSUME_TTY=1" {
		t.Fatalf("%+v", c)
	}
}
