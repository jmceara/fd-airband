package setup

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

func offer(f *fake, goos, input string, interactive bool) (shown string, logged []string) {
	var out bytes.Buffer
	o := f.options(goos, &out)
	o.In, o.Interactive = strings.NewReader(input), interactive
	Offer(context.Background(), o, func(format string, a ...any) { logged = append(logged, fmt.Sprintf(format, a...)) })
	return out.String(), logged
}

func TestOffer_SilentWhenComplete(t *testing.T) {
	f := &fake{files: map[string]bool{nativePath("rtlsdr.dll"): true}}
	if shown, logged := offer(f, "windows", "y\n", true); shown != "" || logged != nil {
		t.Fatal(shown, logged)
	}
}

func TestOffer_WithoutTerminalLogsOneLineAndNeverAsks(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		f := &fake{exit: exit(1)}
		shown, logged := offer(f, goos, "y\ny\n", false)
		if shown != "" || len(logged) != 1 || len(f.downloads) != 0 {
			t.Fatal(goos, shown, logged, f.downloads)
		}
		for _, c := range f.commands {
			if c.Args[1] != "check" || c.Stdin != nil && c.Stdin != (*strings.Reader)(nil) {
				t.Fatalf("%+v", c)
			}
		}
	}
}

func TestOffer_EnterMeansNo(t *testing.T) {
	f := &fake{}
	shown, _ := offer(f, "windows", "\n", true)
	if !strings.Contains(shown, "Run the setup now?") || len(f.downloads) != 0 {
		t.Fatal(shown)
	}
}

func TestOffer_YesRunsTheSetupAndItsAnswersFollow(t *testing.T) {
	f := &fake{archive: []byte("x")}
	offer(f, "windows", "s\ns\n", true)
	if len(f.downloads) != 1 {
		t.Fatal(f.downloads)
	}
}
