//go:build windows

package output

import (
	"context"
	"os/exec"
	"syscall"
)

// setProcGroup: Windows has no process groups to signal; a context cancel
// kills the process itself (the default).
func setProcGroup(*exec.Cmd) {}

func killProc(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

// shellCmd runs an operator's command line through cmd.exe. The command line
// is passed raw (cmd.exe does not understand the C runtime's \" escaping
// that os/exec would apply): /S /C "<line>" strips exactly the outer quotes.
func shellCmd(ctx context.Context, line string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /S /C "` + line + `"`}
	return cmd
}
