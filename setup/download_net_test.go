package setup

import (
	"context"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"os"
	"testing"

	"github.com/jmceara/fd-airband/deploy"
)

// The real downloads, into a temporary directory. Needs the network, so it only
// runs when asked: FD_NET_TEST=1 go test ./setup -run RealDownload
func TestInstallLibrary_RealDownload(t *testing.T) {
	if os.Getenv("FD_NET_TEST") != "1" {
		t.Skip("set FD_NET_TEST=1 to download the real libraries")
	}
	d, err := deploy.Load()
	if err != nil {
		t.Fatal(err)
	}
	for name, lib := range d.Windows.Libraries {
		dest := testtmp.Dir(t)
		if err := installLibrary(context.Background(), Options{System: Host()}, lib, dest); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		entries, _ := os.ReadDir(dest)
		for _, e := range entries {
			t.Logf("%s: %s", name, e.Name())
		}
	}
}
