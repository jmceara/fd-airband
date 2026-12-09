package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The portable document: the channel list and the settings of a receiver as one JSON file, to copy to another
// installation. It never carries a secret (an Icecast password, the admin password hash), the web listener, a
// pipe output (it runs a command) or the whisper program path: what a file may bring is data, never a way to run
// something. Outputs arrive switched off.
const (
	PortableFormat  = "airband-config"
	PortableVersion = 1
)

// Sections of a portable document.
const (
	SectionChannels = "channels" // the channel list
	SectionDevices  = "devices"  // the dongles, matched by serial
	SectionSettings = "settings" // audio, scan, watch, display, transcription, station
	SectionOutputs  = "outputs"  // mixers and outputs (switched off on import)
)

// DefaultPortableSections are exported when the caller does not choose: everything but the dongles, whose serials
// belong to one machine.
var DefaultPortableSections = []string{SectionChannels, SectionSettings, SectionOutputs}

var allPortableSections = []string{SectionChannels, SectionDevices, SectionSettings, SectionOutputs}

// ErrPortable is the error of a document this build cannot read.
var ErrPortable = errors.New("not a portable airband configuration")

// Portable is the exchange document.
type Portable struct {
	Format     string            `json:"format"`
	Version    int               `json:"version"`
	ExportedAt string            `json:"exported_at,omitempty"`
	Sections   []string          `json:"sections"`
	Devices    []Device          `json:"devices,omitempty"`
	Channels   []Channel         `json:"channels,omitempty"`
	Settings   *PortableSettings `json:"settings,omitempty"`
	Mixers     []Mixer           `json:"mixers,omitempty"`
	Outputs    []Output          `json:"outputs,omitempty"`
}

// PortableSettings are the settings sections; a nil part is not touched on import.
type PortableSettings struct {
	Audio         *Audio         `json:"audio,omitempty"`
	Scan          *Scan          `json:"scan,omitempty"`
	Watch         *WatchSettings `json:"watch,omitempty"`
	Display       *Display       `json:"display,omitempty"`
	ListenPage    *ListenPage    `json:"listen_page,omitempty"`
	Transcription *Transcription `json:"transcription,omitempty"`
	Station       *Station       `json:"station,omitempty"`
}

// PortableReport says what an import added, changed or left out.
type PortableReport struct {
	Added     []string     `json:"added"`     // "channel:id", "device:id", "output:id", "mixer:id", "settings:scan"
	Updated   []string     `json:"updated"`   // present and different: now as the document says
	Unchanged []string     `json:"unchanged"` // present and equal
	Skipped   []string     `json:"skipped"`   // left out, with a note saying why
	Notes     []ImportNote `json:"notes"`
	Changed   bool         `json:"changed"` // the configuration differs from before
}

func (r *PortableReport) note(path, format string, a ...any) {
	r.Notes = append(r.Notes, ImportNote{Path: path, Msg: fmt.Sprintf(format, a...)})
}

// PortableOptions choose what an import takes and how.
type PortableOptions struct {
	// Sections to take; empty = every section the document holds.
	Sections []string
	// Replace makes each chosen list (channels, dongles, mixers and outputs) exactly the document's; false merges.
	Replace bool
}

// SortedChannels returns chs ordered by frequency, then name (the label, else the id; case ignored), then id.
func SortedChannels(chs []Channel) []Channel {
	out := slices.Clone(chs)
	name := func(c Channel) string { return strings.ToLower(cmp.Or(c.Label, c.ID)) }
	slices.SortStableFunc(out, func(a, b Channel) int {
		return cmp.Or(cmp.Compare(a.FreqHz, b.FreqHz), strings.Compare(name(a), name(b)), strings.Compare(a.ID, b.ID))
	})
	return out
}

func checkSections(sections []string) error {
	for _, s := range sections {
		if !slices.Contains(allPortableSections, s) {
			return fmt.Errorf("unknown section %q (use %s)", s, strings.Join(allPortableSections, ", "))
		}
	}
	return nil
}

// ExportPortable builds the document for sections (empty = DefaultPortableSections) with the notes of what it left
// out.
func ExportPortable(c *Config, sections []string, now time.Time) (*Portable, []ImportNote, error) {
	if len(sections) == 0 {
		sections = DefaultPortableSections
	}
	if err := checkSections(sections); err != nil {
		return nil, nil, err
	}
	p := &Portable{Format: PortableFormat, Version: PortableVersion, ExportedAt: now.UTC().Format(time.RFC3339)}
	var notes []ImportNote
	for _, s := range allPortableSections { // fixed order, whatever the caller wrote
		if !slices.Contains(sections, s) {
			continue
		}
		p.Sections = append(p.Sections, s)
		switch s {
		case SectionChannels:
			p.Channels = SortedChannels(c.Channels)
		case SectionDevices:
			p.Devices = slices.Clone(c.Devices)
		case SectionSettings:
			st := &PortableSettings{Audio: &c.Audio, Scan: &c.Scan, Watch: &c.Watch, Display: &c.Display, ListenPage: &c.ListenPage, Station: c.Station}
			tr := c.Transcription
			tr.Binary = "" // a program path belongs to one machine
			st.Transcription = &tr
			p.Settings = clonePortable(st)
		case SectionOutputs:
			p.Mixers = slices.Clone(c.Mixers)
			for _, o := range c.Outputs {
				if o.Type == "pipe" {
					notes = append(notes, ImportNote{Path: "outputs/" + o.ID, Msg: "a pipe output runs a command and is not exported"})
					continue
				}
				if o.Icecast != nil {
					x := *o.Icecast
					if x.Password != "" {
						notes = append(notes, ImportNote{Path: "outputs/" + o.ID, Msg: "the Icecast password is not exported"})
					}
					x.Password = ""
					o.Icecast = &x
				}
				p.Outputs = append(p.Outputs, o)
			}
		}
	}
	return p, notes, nil
}

func clonePortable(s *PortableSettings) *PortableSettings {
	data, _ := json.Marshal(s)
	var out PortableSettings
	_ = json.Unmarshal(data, &out)
	return &out
}

// CheckPortable says whether p is a document this build reads.
func CheckPortable(p *Portable) error {
	switch {
	case p.Format != PortableFormat:
		return fmt.Errorf("%w: format %q", ErrPortable, p.Format)
	case p.Version < 1:
		return fmt.Errorf("%w: no version", ErrPortable)
	case p.Version > PortableVersion:
		return fmt.Errorf("%w: version %d is newer than this program reads (%d); update it first", ErrPortable, p.Version, PortableVersion)
	}
	return checkSections(p.Sections)
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// MergePortable applies p to c as o says and reports it. The caller applies defaults and validates c afterwards.
func (c *Config) MergePortable(p *Portable, o PortableOptions) (PortableReport, error) {
	rep := PortableReport{Added: []string{}, Updated: []string{}, Unchanged: []string{}, Skipped: []string{}, Notes: []ImportNote{}}
	if err := CheckPortable(p); err != nil {
		return rep, err
	}
	if err := checkSections(o.Sections); err != nil {
		return rep, err
	}
	take := func(s string) bool {
		if len(o.Sections) > 0 {
			return slices.Contains(o.Sections, s)
		}
		return slices.Contains(p.Sections, s)
	}
	before, _ := json.Marshal(c)
	remap := map[string]string{} // channel id in the document → id here
	if take(SectionChannels) {
		c.mergeChannels(p.Channels, o.Replace, remap, &rep)
	}
	if take(SectionDevices) {
		c.mergeDevices(p.Devices, o, &rep)
	}
	if take(SectionSettings) && p.Settings != nil {
		c.mergeSettings(p.Settings, remap, &rep)
	}
	if take(SectionOutputs) {
		c.mergeOutputs(p, o.Replace, remap, &rep)
	}
	after, _ := json.Marshal(c)
	rep.Changed = string(before) != string(after)
	return rep, nil
}

func (c *Config) uniqueChannelID(id string) string {
	ids := map[string]bool{}
	for _, ch := range c.Channels {
		ids[ch.ID] = true
	}
	return suffixed(id, ids)
}

func suffixed(id string, used map[string]bool) string {
	if !used[id] {
		return id
	}
	for n := 2; ; n++ {
		s := fmt.Sprintf("%s-%d", id, n)
		if !used[s] {
			return s
		}
	}
}

func (c *Config) mergeChannels(in []Channel, replace bool, remap map[string]string, rep *PortableReport) {
	if replace {
		old := map[string]Channel{}
		for _, ch := range c.Channels {
			old[ch.ID] = ch
		}
		c.Channels = slices.Clone(in)
		for _, ch := range in {
			remap[ch.ID] = ch.ID
			switch o, ok := old[ch.ID]; {
			case !ok:
				rep.Added = append(rep.Added, "channel:"+ch.ID)
			case sameJSON(o, ch):
				rep.Unchanged = append(rep.Unchanged, "channel:"+ch.ID)
			default:
				rep.Updated = append(rep.Updated, "channel:"+ch.ID)
			}
		}
		for id := range old {
			if _, kept := remap[id]; !kept {
				rep.Skipped = append(rep.Skipped, "channel:"+id)
				rep.note("channels/"+id, "removed: it is not in the document (replace)")
			}
		}
		slices.Sort(rep.Skipped)
		return
	}
	type key struct {
		hz   int64
		mode string
	}
	existing := map[key][]int{}
	for i, ch := range c.Channels {
		k := key{ch.FreqHz, ch.Mode}
		existing[k] = append(existing[k], i)
	}
	for _, ch := range in {
		k := key{ch.FreqHz, ch.Mode}
		if idx := existing[k]; len(idx) > 0 { // the same frequency and mode: this one, once
			i := idx[0]
			existing[k] = idx[1:]
			n := ch
			n.ID = c.Channels[i].ID
			remap[ch.ID] = n.ID
			if sameJSON(c.Channels[i], n) {
				rep.Unchanged = append(rep.Unchanged, "channel:"+n.ID)
			} else {
				c.Channels[i] = n
				rep.Updated = append(rep.Updated, "channel:"+n.ID)
			}
			continue
		}
		n := ch
		n.ID = c.uniqueChannelID(ch.ID)
		if n.ID != ch.ID {
			rep.note("channels/"+ch.ID, "id already used by another frequency: added as %q", n.ID)
		}
		remap[ch.ID] = n.ID
		c.Channels = append(c.Channels, n)
		rep.Added = append(rep.Added, "channel:"+n.ID)
	}
}

// localDongle reports a receiver plugged into this machine, as opposed to one on the network or a recording.
func localDongle(d Device) bool {
	switch d.Driver {
	case "rtltcp", "spyserver", "sdrpp", "iqfile":
		return false
	}
	return true
}

func (c *Config) mergeDevices(in []Device, o PortableOptions, rep *PortableReport) {
	// An import never switches a dongle on: another program on this machine may be using it. What is already
	// on here stays on unless the document turns it off; everything else waits for the operator in Devices.
	prep := func(d Device) Device {
		if d.Enabled && localDongle(d) {
			d.Enabled = false
			rep.note("devices/"+d.ID, "dongle added switched off: switch it on in Devices to use it")
		}
		return d
	}
	keep := func(here, d Device) Device {
		if localDongle(d) && !(localDongle(here) && here.Enabled && here.Driver == d.Driver && here.Serial == d.Serial) {
			return prep(d)
		}
		return d
	}
	if o.Replace {
		old := map[string]Device{}
		for _, d := range c.Devices {
			old[d.ID] = d
		}
		c.Devices = nil
		for _, d := range in {
			d = keep(old[d.ID], d)
			c.Devices = append(c.Devices, d)
			switch prev, ok := old[d.ID]; {
			case !ok:
				rep.Added = append(rep.Added, "device:"+d.ID)
			case sameJSON(prev, d):
				rep.Unchanged = append(rep.Unchanged, "device:"+d.ID)
			default:
				rep.Updated = append(rep.Updated, "device:"+d.ID)
			}
		}
		return
	}
	for _, d := range in {
		i := -1
		for j, x := range c.Devices { // the serial names the unit; no serial: the id
			if d.Serial != "" && x.Serial == d.Serial && x.Driver == d.Driver || d.Serial == "" && x.ID == d.ID {
				i = j
				break
			}
		}
		if i >= 0 {
			n := c.Devices[i] // keep our id and address; the tuning comes from the document
			n.SampleRate, n.Gain, n.PPM, n.BiasTee = d.SampleRate, d.Gain, d.PPM, d.BiasTee
			n.Enabled = d.Enabled && (n.Enabled || !localDongle(n))
			n.IQCorrection, n.SmartGain, n.PPMTracking = d.IQCorrection, d.SmartGain, d.PPMTracking
			if sameJSON(c.Devices[i], n) {
				rep.Unchanged = append(rep.Unchanged, "device:"+n.ID)
			} else {
				c.Devices[i] = n
				rep.Updated = append(rep.Updated, "device:"+n.ID)
			}
			continue
		}
		ids := map[string]bool{}
		for _, x := range c.Devices {
			ids[x.ID] = true
		}
		d.ID = suffixed(d.ID, ids)
		c.Devices = append(c.Devices, prep(d))
		rep.Added = append(rep.Added, "device:"+d.ID)
	}
}

func (c *Config) mergeSettings(s *PortableSettings, remap map[string]string, rep *PortableReport) {
	part := func(name string, cur, next any, set func()) {
		if next == nil || isNilPtr(next) {
			return
		}
		if sameJSON(cur, next) {
			rep.Unchanged = append(rep.Unchanged, "settings:"+name)
			return
		}
		set()
		rep.Updated = append(rep.Updated, "settings:"+name)
	}
	part("audio", c.Audio, s.Audio, func() { c.Audio = *s.Audio })
	part("scan", c.Scan, s.Scan, func() { c.Scan = *s.Scan })
	part("watch", c.Watch, s.Watch, func() { c.Watch = *s.Watch })
	part("display", c.Display, s.Display, func() { c.Display = *s.Display })
	part("listen_page", c.ListenPage, s.ListenPage, func() { c.ListenPage = *s.ListenPage })
	if s.Station != nil {
		part("station", c.Station, s.Station, func() { st := *s.Station; c.Station = &st })
	}
	if t := s.Transcription; t != nil {
		n := *t
		n.Binary = c.Transcription.Binary // never taken from a file
		n.Channels = []string{}
		for _, id := range t.Channels {
			if to, ok := remap[id]; ok {
				id = to
			}
			if c.hasChannel(id) {
				n.Channels = append(n.Channels, id)
			} else {
				rep.note("settings/transcription", "channel %q is not here: left out of the transcription list", id)
			}
		}
		part("transcription", c.Transcription, n, func() { c.Transcription = n })
	}
}

func isNilPtr(v any) bool {
	switch x := v.(type) {
	case *Audio:
		return x == nil
	case *Scan:
		return x == nil
	case *WatchSettings:
		return x == nil
	case *Display:
		return x == nil
	case *ListenPage:
		return x == nil
	case *Station:
		return x == nil
	}
	return false
}

func (c *Config) hasChannel(id string) bool {
	return slices.ContainsFunc(c.Channels, func(ch Channel) bool { return ch.ID == id })
}

func (c *Config) mergeOutputs(p *Portable, replace bool, remap map[string]string, rep *PortableReport) {
	mixIDs := map[string]bool{}
	var mixers []Mixer
	for _, m := range p.Mixers {
		m.Inputs = slices.Clone(m.Inputs)
		for i := range m.Inputs {
			if to, ok := remap[m.Inputs[i].Ch]; ok {
				m.Inputs[i].Ch = to
			}
		}
		m.Inputs = slices.DeleteFunc(m.Inputs, func(in MixerInput) bool {
			if c.hasChannel(in.Ch) {
				return false
			}
			rep.note("mixers/"+m.ID, "channel %q is not here: left out of the mixer", in.Ch)
			return true
		})
		mixers = append(mixers, m)
		mixIDs["mix:"+m.ID] = true
	}
	oldMix := map[string]Mixer{}
	for _, m := range c.Mixers {
		oldMix[m.ID] = m
	}
	oldOut := map[string]Output{}
	for _, o := range c.Outputs {
		oldOut[o.ID] = o
	}
	if replace {
		c.Mixers, c.Outputs = nil, nil
	}
	for _, m := range mixers {
		if _, ok := oldMix[m.ID]; ok && !replace {
			rep.Skipped = append(rep.Skipped, "mixer:"+m.ID)
			rep.note("mixers/"+m.ID, "a mixer with this id exists: left as it is")
			continue
		}
		c.Mixers = append(c.Mixers, m)
		rep.Added = append(rep.Added, "mixer:"+m.ID)
	}
	for _, o := range p.Outputs {
		if o.Type == "pipe" {
			rep.Skipped = append(rep.Skipped, "output:"+o.ID)
			rep.note("outputs/"+o.ID, "a pipe output runs a command: never imported")
			continue
		}
		prev, had := oldOut[o.ID]
		if had && !replace {
			rep.Skipped = append(rep.Skipped, "output:"+o.ID)
			rep.note("outputs/"+o.ID, "an output with this id exists: left as it is")
			continue
		}
		var src []string
		for _, s := range o.Sources {
			if to, ok := remap[s]; ok {
				s = to
			}
			if c.hasChannel(s) || mixIDs[s] || (strings.HasPrefix(s, "mix:") && slices.ContainsFunc(c.Mixers, func(m Mixer) bool { return "mix:"+m.ID == s })) {
				src = append(src, s)
			} else {
				rep.note("outputs/"+o.ID, "source %q is not here: left out", s)
			}
		}
		o.Sources = src
		if ic := o.Icecast; ic != nil {
			x := *ic
			x.Password = ""
			if had && prev.Icecast != nil {
				x.Password = prev.Icecast.Password // a replace keeps the password it already has
			}
			if x.Password == "" {
				rep.note("outputs/"+o.ID, "the Icecast password is not in a document: type it in Outputs before switching it on")
			}
			o.Icecast = &x
		}
		if o.Enabled {
			rep.note("outputs/"+o.ID, "added switched off: check it, then switch it on")
		}
		o.Enabled = false
		c.Outputs = append(c.Outputs, o)
		rep.Added = append(rep.Added, "output:"+o.ID)
	}
	slices.Sort(rep.Skipped)
}
