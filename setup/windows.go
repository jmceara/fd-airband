package setup

// The Windows checks. The file name has no _windows suffix on purpose: every
// computer compiles and tests it against a simulated System.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/deploy"
)

// needs is what the configuration asks for.
type needs struct{ rtlsdr, airspy, soapy, opus, mp3 bool }

func configNeeds(path string) (needs, error) {
	var n needs
	c, err := config.Load(path)
	if err != nil {
		// No configuration yet: the RTL-SDR is the default receiver.
		n.rtlsdr = true
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return n, err
	}
	n.rtlsdr = len(c.Devices) == 0
	for _, d := range c.Devices {
		switch d.Driver {
		case "rtlsdr":
			n.rtlsdr = true
		case "airspy":
			n.airspy = true
		case "soapy":
			n.soapy = true
		}
	}
	for _, out := range c.Outputs {
		if out.File != nil && out.Type == "file" {
			n.opus = n.opus || out.File.Format == "opus"
			n.mp3 = n.mp3 || out.File.Format == "mp3"
		}
		if out.Icecast != nil && out.Type == "icecast" {
			if out.Icecast.Format == "mp3" {
				n.mp3 = true
			} else {
				n.opus = true
			}
		}
	}
	return n, nil
}

func nativeDir(o Options, d *deploy.Deps) string {
	la := o.System.Getenv("LOCALAPPDATA")
	if la == "" {
		return ""
	}
	return filepath.Join(la, filepath.FromSlash(d.Windows.NativeSubdir))
}

// findDLL returns the first of names in the places the receiver loads from.
func findDLL(o Options, d *deploy.Deps, names ...string) string {
	dirs := []string{nativeDir(o, d), filepath.Join(o.ProgramDir, "native"), o.ProgramDir}
	if root := o.System.Getenv("SystemRoot"); root != "" {
		dirs = append(dirs, filepath.Join(root, "System32"))
	}
	dirs = append(dirs, strings.Split(o.System.Getenv("PATH"), ";")...)
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for _, name := range names {
			if p := filepath.Join(dir, name); o.System.Exists(p) {
				return p
			}
		}
	}
	return ""
}

// usbUnit is one plugged USB device node and the driver Windows bound to it.
type usbUnit struct{ id, service string }

// usbUnits lists the plugged nodes whose "vid:pid" is in ids.
func usbUnits(ctx context.Context, o Options, ids []string) ([]usbUnit, error) {
	var patterns []string
	for _, id := range ids {
		vendor, product, ok := strings.Cut(id, ":")
		if ok {
			patterns = append(patterns, "VID_"+strings.ToUpper(vendor)+"&PID_"+strings.ToUpper(product))
		}
	}
	script := "Get-CimInstance Win32_PnPEntity | Where-Object { $_.PNPDeviceID -match '" +
		strings.Join(patterns, "|") + "' } | ForEach-Object { $_.PNPDeviceID + '|' + $_.Service }"
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	if err := o.System.Run(ctx, Command{Name: "powershell",
		Args: []string{"-NoProfile", "-NonInteractive", "-Command", script}, Stdout: &out, Stderr: &errOut}); err != nil {
		return nil, err
	}
	var units []usbUnit
	for _, line := range strings.Split(out.String(), "\n") {
		id, service, ok := strings.Cut(strings.TrimSpace(line), "|")
		upper := strings.ToUpper(id)
		for _, p := range patterns {
			if ok && strings.Contains(upper, p) {
				units = append(units, usbUnit{id: upper, service: service})
				break
			}
		}
	}
	return units, nil
}

// winUSBMissing reports whether a plugged dongle still has another driver.
// A composite dongle shows a parent node (usbccgp) and one node per
// interface; only interface 0 carries the radio.
func winUSBMissing(units []usbUnit) bool {
	relevant := units
	var first []usbUnit
	for _, u := range units {
		if strings.Contains(u.id, "&MI_00") {
			first = append(first, u)
		}
	}
	if len(first) > 0 {
		relevant = first
		// A second dongle may be a single node without interfaces.
		for _, u := range units {
			if !strings.Contains(u.id, "&MI_") && !strings.EqualFold(u.service, "usbccgp") {
				relevant = append(relevant, u)
			}
		}
	}
	for _, u := range relevant {
		if !strings.EqualFold(u.service, "WinUSB") {
			return true
		}
	}
	return false
}

func diagnoseWindows(ctx context.Context, o Options, d *deploy.Deps) []item {
	var items []item
	add := func(i item) { items = append(items, i) }

	n, err := configNeeds(o.ConfigPath)
	if err != nil {
		add(item{status: statusWanted, text: "the configuration could not be read: " + err.Error()})
	}
	units := map[string][]usbUnit{}
	for _, name := range []string{"rtlsdr", "airspy"} {
		u, err := usbUnits(ctx, o, d.USB[name])
		if err != nil {
			add(item{status: statusOptional, text: "the USB devices could not be listed: " + err.Error()})
			break
		}
		units[name] = u
	}
	need := map[string]bool{
		"rtlsdr": n.rtlsdr || o.wants("rtlsdr") || len(units["rtlsdr"]) > 0,
		"airspy": n.airspy || o.wants("airspy") || len(units["airspy"]) > 0,
	}
	label := map[string]string{"rtlsdr": "RTL-SDR", "airspy": "Airspy"}

	for _, name := range []string{"rtlsdr", "airspy"} {
		if !need[name] {
			add(item{status: statusOptional, text: label[name] + ": no unit plugged in or configured (-with " + name + ")"})
			continue
		}
		lib, ok := d.Windows.Libraries[name]
		if !ok || len(lib.Files) == 0 {
			add(item{status: statusMissing, text: name + ": no download is known"})
			continue
		}
		if p := findDLL(o, d, lib.Files...); p != "" {
			add(item{status: statusOK, text: label[name] + " library (" + p + ")"})
		} else {
			add(item{status: statusMissing, text: label[name] + " library (" + strings.Join(lib.Files, ", ") + ")",
				details: []string{lib.Label}, library: name})
		}
	}

	for _, name := range []string{"rtlsdr", "airspy"} {
		switch {
		case len(units[name]) == 0:
		case !winUSBMissing(units[name]):
			add(item{status: statusOK, text: label[name] + " uses the WinUSB driver"})
		default:
			add(item{status: statusMissing, text: label[name] + " is plugged in without the WinUSB driver",
				details: []string{
					"1. run Zadig as administrator   2. Options > List All Devices",
					"3. pick 'Bulk-In, Interface (Interface 0)' and check the USB ID",
					"4. choose WinUSB, press Replace Driver, then plug the dongle in again",
					d.Windows.ZadigURL,
				}, page: d.Windows.ZadigURL})
		}
	}

	if need["airspy"] && findDLL(o, d, "vcruntime140.dll") == "" {
		add(item{status: statusMissing, text: "Visual C++ runtime (vcruntime140.dll)",
			details: []string{d.Windows.VCRedistURL}, page: d.Windows.VCRedistURL})
	}

	if n.soapy || o.wants("soapy") {
		if p := findDLL(o, d, "SoapySDR.dll"); p != "" {
			add(item{status: statusOK, text: "SoapySDR (" + p + ")"})
		} else {
			add(item{status: statusMissing, text: "SoapySDR.dll", details: []string{d.Windows.SoapyNote}})
		}
	}

	switch p := findDLL(o, d, "opus.dll", "libopus-0.dll"); {
	case p != "":
		add(item{status: statusOK, text: "libopus (" + p + ")"})
	case n.opus || o.wants("opus"):
		add(item{status: statusWanted, text: "libopus (Opus recordings and Icecast streams)",
			details: []string{fmt.Sprintf("put opus.dll or libopus-0.dll in %s", o.ProgramDir)}})
	default:
		add(item{status: statusOptional, text: "libopus: needed only by Opus outputs"})
	}

	switch p, err := o.System.LookPath("ffmpeg"); {
	case err == nil:
		add(item{status: statusOK, text: "ffmpeg (" + p + ")"})
	case n.mp3 || o.wants("ffmpeg"):
		add(item{status: statusWanted, text: "ffmpeg (MP3 recordings and Icecast streams)", winget: "Gyan.FFmpeg"})
	default:
		add(item{status: statusOptional, text: "ffmpeg: needed only for MP3"})
	}
	return items
}
