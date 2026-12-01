package config

import (
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"

	"git.jonis.com.br/jmaurin/fd-airband/rtlairbandconf"
)

// ImportNote is one thing of an rtl_airband.conf that did not map exactly,
// at its path in the .conf ("devices[0].channels[2].ctcss").
type ImportNote struct {
	Path string `json:"path"`
	Msg  string `json:"msg"`
}

// ImportReport says what ImportRTLAirband added and what it could not map.
type ImportReport struct {
	Devices  []string     `json:"devices"`
	Channels []string     `json:"channels"`
	Mixers   []string     `json:"mixers"`
	Outputs  []string     `json:"outputs"`
	Notes    []ImportNote `json:"notes"`
}

func (r *ImportReport) note(path, format string, a ...any) {
	r.Notes = append(r.Notes, ImportNote{Path: path, Msg: fmt.Sprintf(format, a...)})
}

// ImportRTLAirband adds an rtl_airband configuration to c: dongles, channels
// (a scan device's frequency list becomes channels: our planner scans on its
// own), squelch, mixers and outputs. Outputs with the same destination are
// merged into one output listing every channel that used it (ours route N
// sources each). Nothing in c is replaced: a channel already configured on
// the same frequency is reused, a device with the same serial is skipped,
// clashing ids get a suffix. The caller validates c afterwards.
func ImportRTLAirband(c *Config, rc *rtlairbandconf.Config) ImportReport {
	im := &importer{c: c, ids: map[string]bool{}, byKey: map[string]int{}, mixIdx: map[string]int{}}
	im.rep = ImportReport{Devices: []string{}, Channels: []string{}, Mixers: []string{}, Outputs: []string{}, Notes: []ImportNote{}}
	for _, d := range c.Devices {
		im.ids["dev:"+d.ID] = true
	}
	for _, ch := range c.Channels {
		im.ids["ch:"+ch.ID] = true
	}
	for _, m := range c.Mixers {
		im.ids["mix:"+m.ID] = true
	}
	for i, o := range c.Outputs {
		im.ids["out:"+o.ID] = true
		if k := outputKey(o); k != "" {
			im.byKey[k] = i
		}
	}
	// Mixers first, so channel outputs of type "mixer" find them. A mixer
	// already configured under the same name is extended, not duplicated.
	for _, m := range rc.Mixers {
		im.mixIdx[m.Name] = len(im.newMixers)
		im.mixPaths = append(im.mixPaths, "mixers."+m.Name)
		ex := -1
		for i, have := range c.Mixers {
			if have.Label == m.Name || have.ID == slug(m.Name, "mixer") {
				ex = i
				break
			}
		}
		im.mixExisting = append(im.mixExisting, ex)
		if ex >= 0 {
			im.newMixers = append(im.newMixers, Mixer{ID: c.Mixers[ex].ID, Label: m.Name, Inputs: []MixerInput{}})
			continue
		}
		im.newMixers = append(im.newMixers, Mixer{ID: im.unique("mix", slug(m.Name, "mixer")), Label: m.Name, Inputs: []MixerInput{}})
	}
	for i, d := range rc.Devices {
		im.device(fmt.Sprintf("devices[%d]", i), d)
	}
	for k, m := range im.newMixers {
		if ex := im.mixExisting[k]; ex >= 0 {
			have := &c.Mixers[ex]
			added := 0
			for _, in := range m.Inputs {
				if !slices.ContainsFunc(have.Inputs, func(x MixerInput) bool { return x.Ch == in.Ch }) {
					have.Inputs = append(have.Inputs, in)
					added++
				}
			}
			if added == 0 {
				im.rep.note(im.mixPaths[k], "mixer already configured as %q", have.ID)
			}
		} else if len(m.Inputs) == 0 {
			im.rep.note(im.mixPaths[k], "no channel feeds this mixer: not imported, nor its outputs")
			continue
		} else {
			c.Mixers = append(c.Mixers, m)
			im.rep.Mixers = append(im.rep.Mixers, m.ID)
		}
		for j, o := range rc.Mixers[k].Outputs {
			im.output(fmt.Sprintf("%s.outputs[%d]", im.mixPaths[k], j), o, MixerSourcePrefix+m.ID, rc.Mixers[k].Name)
		}
	}
	return im.rep
}

// MixerSourcePrefix marks a mixer in an output's sources ("mix:<mixer id>").
const MixerSourcePrefix = "mix:"

type importer struct {
	c         *Config
	rep       ImportReport
	ids       map[string]bool // "kind:id" in use
	byKey     map[string]int  // output destination → index in c.Outputs
	newMixers []Mixer
	mixPaths  []string
	// mixExisting[k] is the index in c.Mixers that newMixers[k] extends, or -1.
	mixExisting []int
	mixIdx      map[string]int
}

func (im *importer) unique(kind, base string) string {
	id := base
	for n := 2; im.ids[kind+":"+id]; n++ {
		suffix := "-" + strconv.Itoa(n)
		id = base[:min(len(base), 32-len(suffix))] + suffix
	}
	im.ids[kind+":"+id] = true
	return id
}

func (im *importer) device(p string, d rtlairbandconf.Device) {
	var drv, prefix string
	switch d.Type {
	case "", "rtlsdr":
		drv, prefix = "rtlsdr", "rtl"
	case "soapysdr":
		drv, prefix = "soapy", "soapy"
		im.rep.note(p+".device_string", "SoapySDR device string not imported: pick the device in Devices")
	default:
		im.rep.note(p+".type", "device type %q is not supported: device skipped (its channels are imported)", d.Type)
	}
	if drv != "" {
		im.addDevice(p, d, drv, prefix)
	}
	if d.CenterFreq != 0 || (d.SampleRate != 0 && d.SampleRate != 2560000) {
		im.rep.note(p+".centerfreq", "centre frequency and sample rate are chosen by the planner")
	}
	if d.Tau != 0 {
		im.rep.note(p+".tau", "NFM de-emphasis %d µs not mapped", d.Tau)
	}
	scan := d.Mode == "scan"
	for i, ch := range d.Channels {
		cp := fmt.Sprintf("%s.channels[%d]", p, i)
		if scan {
			if i == 0 && len(ch.Freqs) > 0 {
				im.rep.note(cp+".freqs", "scan list imported as channels: the planner scans them on its own")
			}
			for k, f := range ch.Freqs {
				label := ""
				if k < len(ch.Labels) {
					label = ch.Labels[k]
				}
				mod := ch.Modulation
				if k < len(ch.Modulations) {
					mod = ch.Modulations[k]
				}
				im.channel(fmt.Sprintf("%s.freqs[%d]", cp, k), ch, f, label, mod)
			}
			continue
		}
		im.channel(cp, ch, ch.Freq, ch.Label, ch.Modulation)
	}
}

func (im *importer) addDevice(p string, d rtlairbandconf.Device, drv, prefix string) {
	for _, have := range im.c.Devices {
		if d.Serial != "" && have.Driver == drv && have.Serial == d.Serial {
			im.rep.note(p, "device with serial %q already configured as %q", d.Serial, have.ID)
			return
		}
	}
	base := prefix + strconv.Itoa(d.Index)
	if d.Serial != "" {
		base = slug(prefix+"-"+d.Serial, prefix)
	} else {
		im.rep.note(p+".index", "rtl_airband picked this dongle by index %d: set its serial in Devices", d.Index)
	}
	gain := "auto"
	if d.Gain > 0 {
		gain = strconv.FormatFloat(d.Gain, 'f', 1, 64)
	}
	dev := Device{ID: im.unique("dev", base), Driver: drv, Serial: d.Serial, Enabled: false, Gain: gain, PPM: d.Correction}
	// A file naming a dongle is not the operator choosing it here: it is added
	// switched off and nothing opens it until it is switched on in Devices.
	im.rep.note(p, "dongle added switched off: switch it on in Devices to use it")
	im.c.Devices = append(im.c.Devices, dev)
	im.rep.Devices = append(im.rep.Devices, dev.ID)
}

func (im *importer) channel(p string, rc rtlairbandconf.Channel, mhz float64, label, mod string) {
	hz := int64(math.Round(mhz * 1e6))
	if hz <= 0 {
		im.rep.note(p+".freq", "no frequency: channel skipped")
		return
	}
	id := ""
	for _, have := range im.c.Channels {
		if have.FreqHz == hz {
			id = have.ID
			im.rep.note(p, "%.3f MHz already configured as %q: reused", mhz, have.ID)
			break
		}
	}
	if id == "" {
		if mod != "am" && mod != "nfm" {
			im.rep.note(p+".modulation", "modulation %q not supported: imported as am", mod)
			mod = "am"
		}
		if label == "" {
			label = strconv.FormatFloat(mhz, 'f', 3, 64)
		}
		ch := Channel{ID: im.unique("ch", slug(label, "ch-"+strconv.FormatInt(hz/1000, 10))), Label: label,
			FreqHz: hz, Spacing: spacingOf(hz), Mode: mod, Enabled: true, Squelch: im.squelch(p, rc)}
		ch.Advanced = im.advanced(p, rc)
		im.c.Channels = append(im.c.Channels, ch)
		im.rep.Channels = append(im.rep.Channels, ch.ID)
		id = ch.ID
	}
	for j, o := range rc.Outputs {
		op := fmt.Sprintf("%s.outputs[%d]", p, j)
		if o.Type == "mixer" {
			im.mixerInput(op, o, id, rc.AmpFactor)
			continue
		}
		im.output(op, o, id, label)
	}
}

// spacingOf guesses the channel raster from the frequency: off the 25 kHz
// grid is 12.5 kHz (NFM) when it fits that grid, else an 8.33 kHz channel.
func spacingOf(hz int64) string {
	switch {
	case hz%25000 == 0:
		return ""
	case hz%12500 == 0:
		return "12.5k"
	default:
		return "8.33k"
	}
}

func (im *importer) squelch(p string, rc rtlairbandconf.Channel) Squelch {
	switch {
	case rc.SquelchThreshold != 0:
		v := float64(rc.SquelchThreshold)
		return Squelch{Mode: "level", LevelDB: &v}
	case rc.SquelchSNRThreshold != nil && *rc.SquelchSNRThreshold == 0:
		return Squelch{Mode: "off"}
	case rc.SquelchSNRThreshold != nil:
		v := *rc.SquelchSNRThreshold
		return Squelch{Mode: "snr", LevelDB: &v}
	}
	return Squelch{Mode: "auto"}
}

func (im *importer) advanced(p string, rc rtlairbandconf.Channel) *Advanced {
	var a Advanced
	set := false
	if rc.Bandwidth > 0 {
		bw := rc.Bandwidth
		a.BandwidthHz, set = &bw, true
	}
	if rc.Notch > 0 {
		a.Notch, set = "on", true
		im.rep.note(p+".notch", "notch at %g Hz: our notch finds the tone itself", rc.Notch)
	}
	if rc.CTCSS > 0 {
		im.rep.note(p+".ctcss", "CTCSS %g Hz not mapped (squelch is level/SNR based)", rc.CTCSS)
	}
	if rc.AFC != 0 {
		im.rep.note(p+".afc", "AFC not mapped (the channelizer tracks the carrier)")
	}
	if (rc.Highpass != 0 && rc.Highpass != 100) || (rc.Lowpass != 0 && rc.Lowpass != 2500) {
		im.rep.note(p+".highpass", "audio band %d–%d Hz not mapped: the voice chain sets its own", rc.Highpass, rc.Lowpass)
	}
	if rc.AmpFactor != 0 && rc.AmpFactor != 1 {
		im.rep.note(p+".ampfactor", "ampfactor %g not mapped (the AGC levels every channel); a mixer input keeps it as gain", rc.AmpFactor)
	}
	if rc.Tau != 0 {
		im.rep.note(p+".tau", "NFM de-emphasis %d µs not mapped", rc.Tau)
	}
	if !set {
		return nil
	}
	return &a
}

func (im *importer) mixerInput(p string, o rtlairbandconf.Output, ch string, chAmp float64) {
	k, ok := im.mixIdx[o.Name]
	if !ok {
		im.rep.note(p+".name", "mixer %q is not defined in mixers: input skipped", o.Name)
		return
	}
	amp := o.AmpFactor
	if amp == 0 {
		amp = 1
	}
	if chAmp > 0 {
		amp *= chAmp
	}
	db := min(max(20*math.Log10(amp), -60), 30)
	m := &im.newMixers[k]
	m.Inputs = append(m.Inputs, MixerInput{Ch: ch, GainDB: math.Round(db*10) / 10, Pan: min(max(o.Balance, -1), 1)})
}

// output adds source to the output for o's destination, creating it on first use.
func (im *importer) output(p string, o rtlairbandconf.Output, source, label string) {
	out, idBase, ok := im.convertOutput(p, o, label)
	if !ok {
		return
	}
	key := outputKey(out)
	if i, seen := im.byKey[key]; seen {
		have := &im.c.Outputs[i]
		for _, s := range have.Sources {
			if s == source {
				return
			}
		}
		have.Sources = append(have.Sources, source)
		return
	}
	out.ID = im.unique("out", idBase)
	out.Sources = []string{source}
	out.Enabled = true
	im.byKey[key] = len(im.c.Outputs)
	im.c.Outputs = append(im.c.Outputs, out)
	im.rep.Outputs = append(im.rep.Outputs, out.ID)
}

// convertOutput maps one rtl_airband output to ours (no id, no sources) and
// the base of its id. Notes are written once per destination.
func (im *importer) convertOutput(p string, o rtlairbandconf.Output, label string) (Output, string, bool) {
	var out Output
	var base string
	switch o.Type {
	case "file":
		dir := o.Directory
		if dir == "" {
			dir = "recordings"
		}
		out, base = Output{Type: "file", File: &FileOut{Dir: dir, PerTransmission: !o.Continuous, Format: "wav"}}, "rec"
	case "icecast":
		port := o.Port
		if port == 0 {
			port = 8000
		}
		scheme := "http"
		if o.TLS != "" && o.TLS != "disabled" {
			scheme = "https"
		}
		mount := "/" + strings.TrimPrefix(o.Mountpoint, "/")
		user := o.Username
		if user == "" {
			user = "source"
		}
		out = Output{Type: "icecast", Icecast: &IcecastOut{URL: scheme + "://" + net.JoinHostPort(o.Server, strconv.Itoa(port)) + mount,
			User: user, Password: Secret(o.Password), BitrateKbps: 32}}
		base = slug("ice-"+strings.TrimSuffix(strings.TrimPrefix(mount, "/"), ".mp3"), "ice")
	case "udp_stream":
		out = Output{Type: "udp", UDP: &UDPOut{Addr: net.JoinHostPort(o.DestAddress, strconv.Itoa(o.DestPort))}}
		base = "udp-" + strconv.Itoa(o.DestPort)
	case "pulseaudio":
		out, base = Output{Type: "soundcard", Soundcard: &SoundOut{Device: "default"}}, "speaker"
	default:
		im.rep.note(p+".type", "output type %q (%s) is not supported: skipped", o.Type, label)
		return Output{}, "", false
	}
	if _, seen := im.byKey[outputKey(out)]; seen {
		return out, base, true
	}
	switch o.Type {
	case "file":
		im.rep.note(p, "recordings are WAV (rtl_airband wrote MP3)")
		if o.FilenameTemplate != "" || o.DatedSubdirectories || o.IncludeFreq {
			im.rep.note(p+".filename_template", "file naming not mapped: files go to <dir>/<date>/<channel>_<time>.wav")
		}
	case "icecast":
		if o.Name != "" || o.Description != "" || o.Genre != "" || o.SendScanFreqTags {
			im.rep.note(p+".name", "stream name/description/genre and scan tags not mapped")
		}
	case "udp_stream":
		if o.Continuous {
			im.rep.note(p+".continuous", "udp sends only while a source is heard")
		}
	case "pulseaudio":
		im.rep.note(p, "PulseAudio server/sink not mapped: plays on the default sound card")
	}
	return out, base, true
}

// outputKey is an output's destination: two outputs with the same key are
// one output with more sources.
func outputKey(o Output) string {
	switch {
	case o.Type == "file" && o.File != nil:
		return "file|" + o.File.Dir + "|" + strconv.FormatBool(o.File.PerTransmission)
	case o.Type == "icecast" && o.Icecast != nil:
		return "icecast|" + o.Icecast.URL
	case o.Type == "udp" && o.UDP != nil:
		return "udp|" + o.UDP.Addr
	case o.Type == "soundcard" && o.Soundcard != nil:
		return "soundcard|" + o.Soundcard.Device
	case o.Type == "pipe" && o.Pipe != nil:
		return "pipe|" + o.Pipe.Command
	}
	return ""
}

// slug makes an id (validate's idPattern) from free text, or returns def.
func slug(s, def string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if len(out) > 32 {
		out = strings.TrimRight(out[:32], "-")
	}
	if out == "" || !idPattern.MatchString(out) {
		if def != "" && def != s {
			return slug(def, "x")
		}
		return "x"
	}
	return out
}
