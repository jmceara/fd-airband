package setup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
)

// fake is a simulated computer. Nothing in these tests reads or changes the
// real one.
type fake struct {
	files     map[string]bool
	programs  map[string]bool
	usb       string // output of the USB query
	commands  []Command
	exit      error // result of any command but the USB query
	downloads []string
	archive   []byte
}

func (f *fake) options(goos string, out *bytes.Buffer) Options {
	env := map[string]string{"LOCALAPPDATA": "local", "SystemRoot": "windir"}
	return Options{ConfigPath: filepath.Join("no-such-dir", "airband.json"), ProgramDir: "program",
		In: strings.NewReader(""), Out: out, System: System{
			OS:     goos,
			Getenv: func(k string) string { return env[k] },
			Exists: func(p string) bool { return f.files[p] },
			LookPath: func(n string) (string, error) {
				if f.programs[n] {
					return n, nil
				}
				return "", errors.New("not found")
			},
			Run: func(_ context.Context, c Command) error {
				if c.Name == "powershell" {
					_, err := io.WriteString(c.Stdout, f.usb)
					return err
				}
				f.commands = append(f.commands, c)
				return f.exit
			},
			Download: func(_ context.Context, url string) ([]byte, error) {
				f.downloads = append(f.downloads, url)
				return f.archive, nil
			},
		}}
}

func nativePath(name string) string { return filepath.Join("local", "FD", "native", name) }
