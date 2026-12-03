package transcribe

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Models the configuration names ("auto" picks one for the board).
var Models = []string{"tiny", "base", "small"}

// Found is what Detect found on this machine.
type Found struct {
	Binary string `json:"binary,omitempty"` // whisper-server, "" = not found
	Model  string `json:"model,omitempty"`  // model file, "" = not found
	Name   string `json:"name,omitempty"`   // model name it stands for ("base")
	Board  string `json:"board,omitempty"`  // "Raspberry Pi 4 Model B Rev 1.5", "" = unknown
	// Suggest is the mode this board should use: "local", or "remote" where Whisper is too slow (Pi 3 and older,
	// 32-bit boards, fewer than 4 cores).
	Suggest string `json:"suggest"`
	// AutoModel is what "auto" means here.
	AutoModel string `json:"auto_model"`
}

// Detect looks for whisper-server and the model. binary and model are the
// configured values: a path is used as given; "" (binary) or a name such as
// "base"/"auto" (model) is searched in dataDir/whisper, the directories of
// this OS (detect_<os>.go) and the PATH.
func Detect(binary, model, dataDir string) Found {
	f := Found{Board: boardName()}
	f.Suggest, f.AutoModel = suggestFor(f.Board, runtime.NumCPU(), runtime.GOARCH)
	if binary != "" {
		if isFile(binary) {
			f.Binary = binary
		}
	} else {
		f.Binary = findBinary(dataDir)
	}
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" || name == "auto" {
		name = f.AutoModel
	}
	if strings.HasSuffix(name, ".bin") || strings.ContainsAny(model, `/\`) {
		if isFile(model) {
			f.Model, f.Name = model, filepath.Base(model)
		}
		return f
	}
	f.Name = name
	f.Model = findModel(name, dataDir)
	return f
}

// suggestFor picks the mode and the automatic model of a board.
func suggestFor(board string, cores int, arch string) (mode, model string) {
	b := strings.ToLower(board)
	switch {
	case arch != "arm64" && arch != "amd64":
		return "remote", "tiny"
	case cores < 4 || strings.Contains(b, "raspberry pi 3") || strings.Contains(b, "raspberry pi 2") ||
		strings.Contains(b, "raspberry pi zero"):
		return "remote", "tiny"
	case strings.Contains(b, "raspberry pi 4") || strings.Contains(b, "raspberry pi 400") || strings.Contains(b, "compute module 4"):
		return "local", "tiny"
	case strings.Contains(b, "raspberry pi 5") || arch == "arm64":
		return "local", "base"
	}
	return "local", "small"
}

// modelFiles are the file names a model name may have, best first (quantized q5_1 is what the docs recommend).
func modelFiles(name string) []string {
	return []string{"ggml-" + name + "-q5_1.bin", "ggml-" + name + ".bin", "ggml-" + name + "-q8_0.bin",
		"ggml-" + name + ".en-q5_1.bin", "ggml-" + name + ".en.bin"}
}

func findModel(name, dataDir string) string {
	for _, dir := range modelDirs(dataDir) {
		for _, f := range modelFiles(name) {
			if p := filepath.Join(dir, f); isFile(p) {
				return p
			}
		}
	}
	return ""
}

func modelDirs(dataDir string) []string {
	var dirs []string
	if dataDir != "" {
		dirs = append(dirs, filepath.Join(dataDir, "whisper", "models"), filepath.Join(dataDir, "whisper"))
	}
	return append(dirs, osModelDirs()...)
}

func findBinary(dataDir string) string {
	name := binaryName()
	var dirs []string
	if dataDir != "" {
		dirs = append(dirs, filepath.Join(dataDir, "whisper"), filepath.Join(dataDir, "whisper", "bin"))
	}
	for _, dir := range append(dirs, osBinaryDirs()...) {
		if p := filepath.Join(dir, name); isFile(p) {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// errNotFound explains what is missing.
func (f Found) errNotFound() error {
	switch {
	case f.Binary == "":
		return errors.New("whisper-server not found")
	case f.Model == "":
		return errors.New("model " + f.Name + " not found")
	}
	return nil
}
