package setup

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"git.jonis.com.br/jmaurin/fd-airband/deploy"
)

// Install reports like Check and then offers to fix what is missing. Nothing
// changes without an explicit yes. On Linux the scripts ask step by step and
// use sudo only in the steps that need it: do not run the program as root.
func Install(ctx context.Context, o Options) (complete bool, err error) {
	o = o.normalised()
	switch o.System.OS {
	case "windows":
		return installWindows(ctx, o)
	case "linux":
		return runScripts(ctx, o, "setup")
	}
	unsupported(o)
	return true, nil
}

// Confirm asks a question and accepts only an explicit yes; Enter, the end of
// the input and a cancelled ctx mean no.
func Confirm(ctx context.Context, in *bufio.Reader, out io.Writer, question string) bool {
	fmt.Fprintf(out, "%s [y/N, s = sim] ", question)
	answer := make(chan string, 1)
	go func() {
		defer func() { _ = recover() }()
		line, _ := in.ReadString('\n')
		answer <- line
	}()
	select {
	case <-ctx.Done():
		return false
	case line := <-answer:
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes", "s", "sim":
			return true
		}
		return false
	}
}

func installWindows(ctx context.Context, o Options) (bool, error) {
	d, err := deploy.Load()
	if err != nil {
		return false, err
	}
	items := diagnoseWindows(ctx, o, d)
	report(o, items)

	in, ok := o.In.(*bufio.Reader)
	if !ok {
		in = bufio.NewReader(o.In)
	}
	ask := func(question string) bool {
		switch {
		case o.DryRun:
			fmt.Fprintf(o.Out, "(dry run) not asked: %s\n", question)
		case !o.Interactive:
			fmt.Fprintln(o.Out, "No terminal: nothing was changed.")
		default:
			return Confirm(ctx, in, o.Out, question)
		}
		return false
	}
	changed := false
	for _, i := range items {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if i.status != statusMissing && i.status != statusWanted {
			continue
		}
		switch {
		case i.library != "":
			lib := d.Windows.Libraries[i.library]
			dest := nativeDir(o, d)
			if dest == "" {
				return false, fmt.Errorf("setup: LOCALAPPDATA is not set")
			}
			fmt.Fprintf(o.Out, "\n%s\n  download  %s\n  SHA-256   %s\n  into      %s (no administrator rights)\n",
				lib.Label, lib.URL, lib.SHA256, dest)
			if !ask("Download and install it now?") {
				continue
			}
			if err := installLibrary(ctx, o, lib, dest); err != nil {
				fmt.Fprintf(o.Out, "  installation failed: %v\n", err)
				continue
			}
			fmt.Fprintf(o.Out, "  installed in %s\n", dest)
			changed = true
		case i.page != "":
			fmt.Fprintf(o.Out, "\n%s\n  This step is manual: %s\n", i.text, i.page)
			if ask("Open that page in the browser now?") {
				if err := o.System.Run(ctx, Command{Name: "rundll32",
					Args: []string{"url.dll,FileProtocolHandler", i.page}}); err != nil {
					fmt.Fprintf(o.Out, "  the page could not be opened: %v\n", err)
				}
			}
		case i.winget != "":
			if _, err := o.System.LookPath("winget"); err != nil {
				continue
			}
			args := []string{"install", "--id", i.winget, "--exact", "--source", "winget"}
			fmt.Fprintf(o.Out, "\n%s\n  command   winget %s\n", i.text, strings.Join(args, " "))
			if !ask("Run it now?") {
				continue
			}
			if err := o.System.Run(ctx, Command{Name: "winget", Args: args,
				Stdout: o.Out, Stderr: o.Err}); err != nil {
				fmt.Fprintf(o.Out, "  winget failed: %v\n", err)
				continue
			}
			fmt.Fprintln(o.Out, "  open a new terminal so that the program is found")
		}
	}
	if changed {
		fmt.Fprintln(o.Out, "\nChecking again")
		items = diagnoseWindows(ctx, o, d)
		report(o, items)
	}
	return completeItems(items), nil
}

// installLibrary downloads one archive, refuses it when the SHA-256 differs
// and only then unpacks it.
func installLibrary(ctx context.Context, o Options, lib deploy.Library, dest string) error {
	b, err := o.System.Download(ctx, lib.URL)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, lib.SHA256) {
		return fmt.Errorf("the download does not match the expected SHA-256 (got %s); nothing was installed", got)
	}
	files, err := readLibrary(b, lib)
	if err != nil {
		return err
	}
	return writeFiles(dest, files)
}

// readLibrary returns the DLLs that sit directly in lib.Folder: the listed
// library and the DLLs it depends on. An archive with an unsafe path, or
// without a listed file, is refused as a whole.
func readLibrary(archive []byte, lib deploy.Library) (map[string][]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("archive: %w", err)
	}
	files := map[string][]byte{}
	for _, f := range z.File {
		name := f.Name
		if strings.ContainsAny(name, `\:`) || path.IsAbs(name) ||
			strings.Contains("/"+name+"/", "/../") {
			return nil, fmt.Errorf("archive: unsafe path %q; nothing was installed", name)
		}
		base := path.Base(name)
		if f.FileInfo().IsDir() || path.Dir(name) != lib.Folder || !strings.EqualFold(path.Ext(base), ".dll") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("archive: %w", err)
		}
		b, err := io.ReadAll(io.LimitReader(r, maxDownload+1))
		_ = r.Close()
		if err != nil {
			return nil, fmt.Errorf("archive: %w", err)
		}
		if len(b) > maxDownload {
			return nil, fmt.Errorf("archive: %s is larger than expected; nothing was installed", base)
		}
		files[base] = b
	}
	for _, want := range lib.Files {
		if _, ok := files[want]; !ok {
			return nil, fmt.Errorf("archive: %s is not in it; nothing was installed", want)
		}
	}
	return files, nil
}

// writeFiles writes every file under a temporary name first, so that a full
// disk does not leave half a library behind.
func writeFiles(dest string, files map[string][]byte) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	temps := map[string]string{}
	defer func() {
		for _, t := range temps {
			_ = os.Remove(t)
		}
	}()
	for name, b := range files {
		t := filepath.Join(dest, name+".new")
		temps[name] = t
		if err := os.WriteFile(t, b, 0o644); err != nil {
			return err
		}
	}
	for name, t := range temps {
		if err := os.Rename(t, filepath.Join(dest, name)); err != nil {
			return err
		}
		delete(temps, name)
	}
	return nil
}
