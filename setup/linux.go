package setup

// On Linux the work is done by the scripts of the deploy folder, embedded in
// the binary: one implementation for the clone and for the ready-made program.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"git.jonis.com.br/jmaurin/fd-airband/deploy"
)

// extractScripts writes the scripts into a new directory only this user can
// enter. The caller removes it.
func extractScripts() (string, error) {
	dir, err := os.MkdirTemp("", "fd-setup-*")
	if err != nil {
		return "", fmt.Errorf("setup: %w", err)
	}
	err = fs.WalkDir(deploy.Scripts, ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := deploy.Scripts.ReadFile(name)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, name), b, 0o600)
	})
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("setup: %w", err)
	}
	return dir, nil
}

// runScripts runs "run.sh check" or "run.sh setup". The scripts exit with 1
// when something required is missing.
func runScripts(ctx context.Context, o Options, command string) (bool, error) {
	dir, err := extractScripts()
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(dir)

	args := []string{filepath.Join(dir, "run.sh"), command}
	if o.ConfigPath != "" && o.System.Exists(o.ConfigPath) {
		args = append(args, "--config", o.ConfigPath)
	}
	for _, n := range o.With {
		args = append(args, "--with", n)
	}
	c := Command{Name: "bash", Args: args, Stdin: o.In, Stdout: o.Out, Stderr: o.Err,
		Env: []string{"FD_DRY_RUN=0", "FD_NATIVE_DIR=" + filepath.Join(o.ProgramDir, "native"),
			"FD_SETUP_HINT=fd-airband setup"}}
	if o.DryRun && command == "setup" {
		// A dry run answers the questions itself so that it lists every command.
		c.Env = append([]string{"FD_DRY_RUN=1", "FD_ASSUME_TTY=1"}, c.Env[1:]...)
		c.Stdin = strings.NewReader("y\n")
	}
	err = o.System.Run(ctx, c)
	var exit interface{ ExitCode() int }
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return false, nil
	case errors.Is(err, exec.ErrNotFound):
		return false, errors.New("setup: bash was not found")
	}
	return false, fmt.Errorf("setup: %w", err)
}
