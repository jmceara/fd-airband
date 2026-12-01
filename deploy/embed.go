// Package deploy embeds the dependency list and the Linux/macOS installer
// scripts, so that the receiver binary can check and set up a computer without
// a copy of this repository. deps.json stays the only list of URLs, versions,
// SHA-256 sums and package names.
package deploy

import (
	"embed"
	"encoding/json"
	"fmt"
)

// Scripts holds deps.json and the shell scripts that read it. They only work
// side by side in one directory.
//
//go:embed deps.json lib.sh run.sh install-rtlsdr-blog.sh install-airspy.sh install-soapy.sh
var Scripts embed.FS

// Library is one Windows library download of deps.json.
type Library struct {
	Label  string   `json:"label"`
	URL    string   `json:"url"`
	SHA256 string   `json:"sha256"`
	Folder string   `json:"folder"` // folder of the archive that holds the files
	Files  []string `json:"files"`  // files that must be in it
}

// Deps is the part of deps.json the Go code reads.
type Deps struct {
	USB     map[string][]string `json:"usb"` // "vid:pid" per driver
	Windows struct {
		NativeSubdir string             `json:"native_subdir"`
		Libraries    map[string]Library `json:"libraries"`
		ZadigURL     string             `json:"zadig_url"`
		VCRedistURL  string             `json:"vcredist_url"`
		SoapyNote    string             `json:"soapy_note"`
	} `json:"windows"`
}

// Load reads the embedded deps.json.
func Load() (*Deps, error) {
	raw, err := Scripts.ReadFile("deps.json")
	if err != nil {
		return nil, fmt.Errorf("deploy: %w", err)
	}
	var d Deps
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("deploy: deps.json: %w", err)
	}
	return &d, nil
}
