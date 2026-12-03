//go:build windows

package transcribe

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func binaryName() string { return "whisper-server.exe" }

func osBinaryDirs() []string {
	var dirs []string
	for _, env := range []string{"ProgramFiles", "LOCALAPPDATA"} {
		if v := os.Getenv(env); v != "" {
			dirs = append(dirs, filepath.Join(v, "whisper.cpp"), filepath.Join(v, "whisper.cpp", "bin"))
		}
	}
	return dirs
}

func osModelDirs() []string {
	var dirs []string
	for _, env := range []string{"ProgramFiles", "LOCALAPPDATA"} {
		if v := os.Getenv(env); v != "" {
			dirs = append(dirs, filepath.Join(v, "whisper.cpp", "models"))
		}
	}
	return dirs
}

func boardName() string { return "" }

// lowPriority starts the process in the idle priority class (IDLE_PRIORITY_CLASS) and its own process group.
func lowPriority(cmd *exec.Cmd) {
	const idlePriorityClass, createNewProcessGroup = 0x00000040, 0x00000200
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: idlePriorityClass | createNewProcessGroup}
}

func afterStart(int) {}

func killTree(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
