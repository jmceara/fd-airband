//go:build linux

package transcribe

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func binaryName() string { return "whisper-server" }

func osBinaryDirs() []string {
	dirs := []string{"/usr/local/bin", "/usr/bin", "/opt/whisper.cpp/build/bin", "/usr/local/share/whisper.cpp/build/bin"}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, "whisper.cpp", "build", "bin"))
	}
	return dirs
}

func osModelDirs() []string {
	dirs := []string{"/usr/local/share/whisper/models", "/usr/share/whisper/models", "/opt/whisper.cpp/models"}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, "whisper.cpp", "models"))
	}
	return dirs
}

// boardName reads the device-tree model (Raspberry Pi and other ARM boards).
func boardName() string {
	b, err := os.ReadFile("/proc/device-tree/model")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(string(b), "\x00"))
}

// lowPriority runs the process in its own group, ended as a whole, and has the kernel kill it if the receiver dies
// without closing it (Pdeathsig): a whisper-server must never outlive the receiver and hold a model in memory.
func lowPriority(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

// afterStart drops the started process to nice 19 and the idle I/O class (ioprio_set, IOPRIO_CLASS_IDLE); the
// threads it creates later inherit both.
func afterStart(pid int) {
	_ = unix.Setpriority(unix.PRIO_PROCESS, pid, 19)
	const ioprioWhoProcess, ioprioClassIdle, ioprioClassShift = 1, 3, 13
	_, _, _ = unix.Syscall(unix.SYS_IOPRIO_SET, ioprioWhoProcess, uintptr(pid), ioprioClassIdle<<ioprioClassShift)
}

func killTree(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
