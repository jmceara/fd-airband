package deploy_test

import (
	"github.com/jmceara/fd-airband/internal/testtmp"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A download whose SHA-256 is not the pinned one must install nothing. The
// archive is a local fake: the test never goes to the network.
func TestNativePs1RefusesAWrongHash(t *testing.T) {
	dir := testtmp.Dir(t)
	archive := filepath.Join(dir, "fake.zip")
	if err := os.WriteFile(archive, []byte("not the release"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "native")
	out := powershell(t, `try { Install-FdLibrary -Name rtlsdr -Archive $env:FD_T_ARCHIVE -Destination $env:FD_T_DEST; 'INSTALLED' } catch { $_.Exception.Message }`,
		"FD_T_ARCHIVE="+archive, "FD_T_DEST="+dest)
	if !strings.Contains(out, "does not match the expected SHA-256") || strings.Contains(out, "INSTALLED") {
		t.Errorf("output: %s", out)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Errorf("destination was created: %v", err)
	}
}

// Only an explicit yes counts; Enter is no.
func TestNativePs1OnlyAnExplicitYes(t *testing.T) {
	out := powershell(t, `foreach ($a in 's','sim','y','YES','','n','nao','sure') { function Read-Host { param($p) $a }; "$a=$(Request-FdYes 'q')" }`)
	got := strings.Fields(strings.ReplaceAll(out, "\r", ""))
	want := []string{"s=True", "sim=True", "y=True", "YES=True", "=False", "n=False", "nao=False", "sure=False"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestNativePs1FindsALibraryWhereTheLoaderLooks(t *testing.T) {
	dir := testtmp.Dir(t)
	if err := os.WriteFile(filepath.Join(dir, "rtlsdr.dll"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out := powershell(t, `"hit=$(Find-FdLibrary -Names rtlsdr.dll -SearchDirs @('', $env:FD_T_DIR))"; "miss=$(Find-FdLibrary -Names other.dll -SearchDirs @($env:FD_T_DIR))"`,
		"FD_T_DIR="+dir)
	if !strings.Contains(out, "hit="+filepath.Join(dir, "rtlsdr.dll")) || !strings.Contains(strings.ReplaceAll(out, "\r", ""), "miss=\n") {
		t.Errorf("output: %s", out)
	}
}

// powershell dot-sources native.ps1 and runs script (Windows PowerShell 5.1).
func powershell(t *testing.T, script string, env ...string) string {
	t.Helper()
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command",
		"$ErrorActionPreference='Stop'; . .\\native.ps1; "+script)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("powershell: %v\n%s", err, out)
	}
	return string(out)
}
