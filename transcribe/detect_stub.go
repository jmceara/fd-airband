//go:build !linux && !windows

package transcribe

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func binaryName() string { return "whisper-server" }

func osBinaryDirs() []string {
	dirs := []string{"/usr/local/bin", "/opt/homebrew/bin", "/opt/local/bin"}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, "whisper.cpp", "build", "bin"))
	}
	return dirs
}

func osModelDirs() []string {
	dirs := []string{"/usr/local/share/whisper/models", "/opt/homebrew/share/whisper/models"}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, "whisper.cpp", "models"))
	}
	return dirs
}

func boardName() string { return "" }

// lowPriority runs the process in its own group, ended as a whole.
func lowPriority(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// afterStart lowers the process to nice 19 (there is no portable I/O class here).
func afterStart(pid int) { _ = syscall.Setpriority(syscall.PRIO_PROCESS, pid, 19) }

func killTree(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
