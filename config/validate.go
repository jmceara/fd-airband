package config

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"github.com/jmceara/fd-sdr/driver/remote"
)

// FieldError is one validation failure at a JSON path such as "outputs[1].sources[0]".
// The JSON names are what the UI reads from a 422 body (web/js/config.js).
type FieldError struct {
	Path string `json:"path"`
	Msg  string `json:"msg"`
}

func (e FieldError) Error() string { return e.Path + ": " + e.Msg }

// ValidationError lists every problem found; it is never empty when returned.
type ValidationError struct{ Errors []FieldError }

func (e *ValidationError) Error() string {
	parts := make([]string, len(e.Errors))
	for i, fe := range e.Errors {
		parts[i] = fe.Error()
	}
	return "invalid airband config: " + strings.Join(parts, "; ")
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// modelPattern is a Whisper model name (ggml-<name>.bin is looked for); langPattern a Whisper language code.
var (
	modelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,40}$`)
	langPattern  = regexp.MustCompile(`^[a-z]{2,3}$`)
)

var (
	deviceDrivers = set("rtlsdr", "airspy", "soapy", "rtltcp", "spyserver", "sdrpp", "iqfile")
	// remoteDrivers need a url.
	remoteDrivers = set("rtltcp", "spyserver", "sdrpp", "iqfile")
	spacings      = set("", "25k", "12.5k", "8.33k", "50k")
	modes         = set("am", "nfm")
	squelchModes  = set("auto", "snr", "level", "off")
	notchModes    = set("", "auto", "off", "on")
	nrModes       = set("", "off", "light", "medium", "strong")
	outputTypes   = set("file", "icecast", "soundcard", "udp", "pipe")
	fileFormats   = set("", "wav", "opus", "mp3")
	transModes    = set("off", "local", "remote", "auto")
	codecs        = set("adpcm", "pcm16")
)

func set(v ...string) map[string]bool {
	m := make(map[string]bool, len(v))
	for _, s := range v {
		m[s] = true
	}
	return m
}

type validator struct{ errs []FieldError }

func (v *validator) add(path, format string, a ...any) {
	v.errs = append(v.errs, FieldError{Path: path, Msg: fmt.Sprintf(format, a...)})
}

// Validate checks the whole document and returns a *ValidationError listing
// every problem with its JSON path, or nil.
func (c *Config) Validate() error {
	v := &validator{}
	if c.Version != CurrentVersion {
		v.add("version", "must be %d, got %d", CurrentVersion, c.Version)
	}
	if c.Audio.RateHz != 8000 && c.Audio.RateHz != 16000 {
		v.add("audio.rate_hz", "must be 8000 or 16000")
	}
	if !codecs[c.Audio.StreamCodec] {
		v.add("audio.stream_codec", "must be adpcm or pcm16")
	}

	devIDs := map[string]bool{}
	for i, d := range c.Devices {
		p := fmt.Sprintf("devices[%d]", i)
		switch {
		case !idPattern.MatchString(d.ID):
			v.add(p+".id", "must match %s", idPattern)
		case devIDs[d.ID]:
			v.add(p+".id", "duplicate id %q", d.ID)
		}
		devIDs[d.ID] = true
		if !deviceDrivers[d.Driver] {
			v.add(p+".driver", "unknown driver %q", d.Driver)
		}
		switch {
		case remoteDrivers[d.Driver] && d.URL == "":
			v.add(p+".url", "required for driver %q", d.Driver)
		case d.Driver != "iqfile" && (remoteDrivers[d.Driver] || remote.IsRemote(d.URL)):
			if _, err := remote.ParseFor(d.Driver, d.URL); err != nil {
				v.add(p+".url", "%s", remote.Mask(err.Error()))
			}
		}
		if d.SampleRate < 0 {
			v.add(p+".sample_rate", "must not be negative")
		}
		if d.Gain != "auto" {
			if _, err := strconv.ParseFloat(d.Gain, 64); err != nil {
				v.add(p+".gain", `must be "auto" or a number of dB`)
			}
		}
		if d.PPM < -1000 || d.PPM > 1000 {
			v.add(p+".ppm", "must be within -1000..1000")
		}
		if d.Driver == "airspy" && d.IQCorrection != nil && *d.IQCorrection {
			v.add(p+".iq_correction", "airspy corrects IQ in its driver: leave it out")
		}
	}

	chIDs := map[string]bool{}
	for i, ch := range c.Channels {
		p := fmt.Sprintf("channels[%d]", i)
		switch {
		case !idPattern.MatchString(ch.ID):
			v.add(p+".id", "must match %s", idPattern)
		case chIDs[ch.ID]:
			v.add(p+".id", "duplicate id %q", ch.ID)
		}
		chIDs[ch.ID] = true
		if ch.FreqHz <= 0 || ch.FreqHz > 6000000000 {
			v.add(p+".freq_hz", "must be within 1..6000000000 Hz")
		}
		if !spacings[ch.Spacing] {
			v.add(p+".spacing", "must be 25k, 12.5k, 8.33k or 50k")
		}
		if !modes[ch.Mode] {
			v.add(p+".mode", "must be am or nfm")
		}
		if !squelchModes[ch.Squelch.Mode] {
			v.add(p+".squelch.mode", "must be auto, snr, level or off")
		}
		if a := ch.Advanced; a != nil {
			if !notchModes[a.Notch] {
				v.add(p+".advanced.notch", "must be auto, off or on")
			}
			if !nrModes[a.NR] {
				v.add(p+".advanced.nr", "must be off, light, medium or strong")
			}
			if a.BandwidthHz != nil && (*a.BandwidthHz < 0 || *a.BandwidthHz > 100000) {
				v.add(p+".advanced.bandwidth_hz", "must be within 0..100000")
			}
		}
		if ch.SkipRepeats && ch.WatchOn() {
			v.add(p+".skip_repeats", "cannot be set on an emergency watch channel: its transmissions are always recorded")
		}
		if a := ch.ATIS; a != "" && !validICAO(a) {
			v.add(p+".atis", "must be an ICAO airport code of four letters or digits, upper case")
		}
		if m := ch.VADMinVoiceMs; m != nil && (*m < 0 || *m > MaxVADMinVoiceMs) {
			v.add(p+".vad_min_voice_ms", "must be within 0..%d", MaxVADMinVoiceMs)
		}
		if m := ch.VADShortOpenMs; m != nil && (*m < 0 || *m > MaxVADMinVoiceMs) {
			v.add(p+".vad_short_open_ms", "must be within 0..%d", MaxVADMinVoiceMs)
		}
		if a := ch.Area; a != nil {
			if a.Lat < -90 || a.Lat > 90 {
				v.add(p+".area.lat", "must be within -90..90")
			}
			if a.Lon < -180 || a.Lon > 180 {
				v.add(p+".area.lon", "must be within -180..180")
			}
			if a.RadiusKm < 0 || a.RadiusKm > 500 {
				v.add(p+".area.radius_km", "must be within 0..500")
			}
		}
	}
	if c.Watch.RadiusKm < 0 || c.Watch.RadiusKm > 500 {
		v.add("watch.radius_km", "must be within 0..500")
	}
	if c.Watch.IQSnippetMaxMB < 0 || c.Watch.IQSnippetMaxMB > 100_000 {
		v.add("watch.iq_snippet_max_mb", "must be within 0..100000")
	}
	if c.Watch.DiscoveryMinHits < 0 || c.Watch.DiscoveryMinHits > 10_000 {
		v.add("watch.discovery_min_hits", "must be within 0..10000")
	}
	if m := c.Watch.VADShortOpenMs; m != nil && (*m < 0 || *m > MaxVADMinVoiceMs) {
		v.add("watch.vad_short_open_ms", "must be within 0..%d", MaxVADMinVoiceMs)
	}
	if m := c.Watch.VADMinVoiceMs; m != nil && (*m < 0 || *m > MaxVADMinVoiceMs) {
		v.add("watch.vad_min_voice_ms", "must be within 0..%d", MaxVADMinVoiceMs)
	}
	if c.Watch.RFHealthRiseDB < 0 || c.Watch.RFHealthRiseDB > 40 {
		v.add("watch.rf_health_rise_db", "must be within 0..40")
	}
	if c.Watch.RFHealthMinutes < 0 || c.Watch.RFHealthMinutes > 1440 {
		v.add("watch.rf_health_minutes", "must be within 0..1440")
	}
	if st := c.Station; st != nil {
		if st.Lat < -90 || st.Lat > 90 {
			v.add("station.lat", "must be within -90..90")
		}
		if st.Lon < -180 || st.Lon > 180 {
			v.add("station.lon", "must be within -180..180")
		}
		if st.RadiusKm < 0 || st.RadiusKm > 300 {
			v.add("station.radius_km", "must be within 0..300")
		}
	}
	validateDisplay(v, c.Display)
	if n := c.ListenPage.Columns; n != 0 && n != 2 && n != 3 {
		v.add("listen_page.columns", "must be 0 (automatic), 2 or 3")
	}
	if p := c.ListenPage.Phone; p != "" && p != PhoneCards && p != PhoneList {
		v.add("listen_page.phone", "must be %q or %q", PhoneCards, PhoneList)
	}

	if c.Scan.DwellMs < 20 || c.Scan.DwellMs > 10000 {
		v.add("scan.dwell_ms", "must be within 20..10000")
	}
	if c.Scan.MaxHoldS < 0 || c.Scan.MaxHoldS > 600 {
		v.add("scan.max_hold_s", "must be within 0..600")
	}
	if c.Scan.PriorityRevisit < 100 || c.Scan.PriorityRevisit > 60000 {
		v.add("scan.priority_revisit_ms", "must be within 100..60000")
	}

	if c.Scan.ProbeMs < 0 || c.Scan.ProbeMs > 10000 || (c.Scan.ProbeMs > 0 && c.Scan.ProbeMs < 10) {
		v.add("scan.probe_ms", "must be 0 (off) or within 10..10000")
	}

	mixIDs := map[string]bool{}
	for i, m := range c.Mixers {
		p := fmt.Sprintf("mixers[%d]", i)
		switch {
		case !idPattern.MatchString(m.ID):
			v.add(p+".id", "must match %s", idPattern)
		case mixIDs[m.ID]:
			v.add(p+".id", "duplicate id %q", m.ID)
		}
		mixIDs[m.ID] = true
		if len(m.Inputs) == 0 {
			v.add(p+".inputs", "needs at least one input")
		}
		if m.DuckDB != nil && (*m.DuckDB < 0 || *m.DuckDB > 60) {
			v.add(p+".duck_db", "must be within 0..60")
		}
		for j, in := range m.Inputs {
			ip := fmt.Sprintf("%s.inputs[%d]", p, j)
			if !chIDs[in.Ch] {
				v.add(ip+".ch", "unknown channel %q", in.Ch)
			}
			if in.Pan < -1 || in.Pan > 1 {
				v.add(ip+".pan", "must be within -1..1")
			}
			if in.GainDB < -60 || in.GainDB > 30 {
				v.add(ip+".gain_db", "must be within -60..30")
			}
		}
	}

	outIDs := map[string]bool{}
	for i, o := range c.Outputs {
		p := fmt.Sprintf("outputs[%d]", i)
		switch {
		case !idPattern.MatchString(o.ID):
			v.add(p+".id", "must match %s", idPattern)
		case outIDs[o.ID]:
			v.add(p+".id", "duplicate id %q", o.ID)
		}
		outIDs[o.ID] = true
		if len([]rune(o.Label)) > 80 {
			v.add(p+".label", "must be at most 80 characters")
		}
		if !outputTypes[o.Type] {
			v.add(p+".type", "must be file, icecast, soundcard, udp or pipe")
		}
		for j, s := range o.Sources {
			sp := fmt.Sprintf("%s.sources[%d]", p, j)
			if id, ok := strings.CutPrefix(s, "mix:"); ok {
				if !mixIDs[id] {
					v.add(sp, "unknown mixer %q", id)
				}
			} else if !chIDs[s] {
				v.add(sp, "unknown channel %q", s)
			}
		}
		validateOutputBody(v, p, o)
	}

	if !transModes[c.Transcription.Mode] {
		v.add("transcription.mode", "must be off, local, remote or auto")
	}
	if c.Transcription.Mode == "remote" && c.Transcription.URL == "" {
		v.add("transcription.url", "required for mode remote")
	}
	if t := c.Transcription; t.Threads < 0 || t.Threads > 64 {
		v.add("transcription.threads", "must be within 0..64")
	}
	if t := c.Transcription; t.MaxAgeH < 0 || t.MaxAgeH > 168 {
		v.add("transcription.max_age_h", "must be within 0..168")
	}
	if m := c.Transcription.Model; m != "" && !modelPattern.MatchString(m) && !strings.HasSuffix(strings.ToLower(m), ".bin") {
		v.add("transcription.model", "must be auto, a model name (tiny, base, small, …) or a .bin model file")
	}
	if l := c.Transcription.Language; l != "" && l != "auto" && !langPattern.MatchString(l) {
		v.add("transcription.language", "must be auto or a two- or three-letter language code")
	}
	for i, id := range c.Transcription.Channels {
		if !chIDs[id] {
			v.add(fmt.Sprintf("transcription.channels[%d]", i), "unknown channel %q", id)
		}
	}
	if n := len(c.Transcription.Keywords); n > MaxKeywords {
		v.add("transcription.keywords", "at most %d words", MaxKeywords)
	}
	for i, k := range c.Transcription.Keywords {
		if k = strings.TrimSpace(k); k == "" || len([]rune(k)) > MaxKeywordLen {
			v.add(fmt.Sprintf("transcription.keywords[%d]", i), "must be 1 to %d characters", MaxKeywordLen)
		}
	}
	if n := len(c.Transcription.Vocabulary); n > MaxVocabulary {
		v.add("transcription.vocabulary", "at most %d groups", MaxVocabulary)
	}
	for i, k := range c.Transcription.Vocabulary {
		if k = strings.TrimSpace(k); k == "" || len([]rune(k)) > MaxVocabularyLen {
			v.add(fmt.Sprintf("transcription.vocabulary[%d]", i), "must be 1 to %d characters", MaxVocabularyLen)
		}
	}
	if c.Web.Listen == "" {
		v.add("web.listen", "must not be empty")
	}
	validateServe(v, c)

	if len(v.errs) == 0 {
		return nil
	}
	return &ValidationError{Errors: v.errs}
}

func validateOutputBody(v *validator, p string, o Output) {
	switch o.Type {
	case "file":
		if o.File == nil || o.File.Dir == "" {
			v.add(p+".file.dir", "required for type file")
		} else if o.File.MaxGB < 0 || o.File.MaxAgeDays < 0 || o.File.MinFreeGB < 0 {
			v.add(p+".file", "max_gb, max_age_days and min_free_gb must not be negative")
		}
		if o.File != nil && !fileFormats[o.File.Format] {
			v.add(p+".file.format", "must be wav, opus or mp3")
		}
	case "icecast":
		if o.Icecast == nil || o.Icecast.URL == "" {
			v.add(p+".icecast.url", "required for type icecast")
		} else if f := o.Icecast.Format; f != "" && f != "opus" && f != "mp3" {
			v.add(p+".icecast.format", "must be opus or mp3")
		}
	case "soundcard":
		if o.Soundcard == nil {
			v.add(p+".soundcard", "required for type soundcard")
		}
	case "udp":
		if o.UDP == nil {
			v.add(p+".udp.addr", "required for type udp")
		} else if _, port, err := net.SplitHostPort(o.UDP.Addr); err != nil || port == "" {
			v.add(p+".udp.addr", "must be host:port")
		}
	case "pipe":
		if o.Pipe == nil || o.Pipe.Command == "" {
			v.add(p+".pipe.command", "required for type pipe")
		}
	}
}

// Public returns a deep-enough copy that is safe to send to a client: every
// secret is blanked. Whether a secret is set is the caller's to report.
func (c *Config) Public() *Config {
	cp := *c
	cp.Outputs = make([]Output, len(c.Outputs))
	copy(cp.Outputs, c.Outputs)
	for i := range cp.Outputs {
		if ic := cp.Outputs[i].Icecast; ic != nil {
			x := *ic
			x.Password = ""
			cp.Outputs[i].Icecast = &x
		}
	}
	cp.Web.Auth.PasswordHash = ""
	return &cp
}

// validateDisplay checks the display section (the web interface's levels).
func validateDisplay(v *validator, d Display) {
	d.Validate(func(field, message string) { v.add("display."+field, "%s", message) })
}

// validICAO reports whether s is four upper-case letters or digits (an ICAO location indicator).
func validICAO(s string) bool {
	if len(s) != 4 {
		return false
	}
	for _, r := range s {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func validateServe(v *validator, c *Config) {
	s := c.Serve
	for _, f := range []struct{ path, addr string }{{"serve.rtl_tcp", s.RTLTCP}, {"serve.spyserver", s.SpyServer}} {
		if f.addr == "" {
			continue
		}
		if _, _, err := net.SplitHostPort(f.addr); err != nil {
			v.add(f.path, "must be host:port")
		}
	}
	for i, a := range s.Allow {
		if _, err := ParseAllow(a); err != nil {
			v.add(fmt.Sprintf("serve.allow[%d]", i), "must be an address or a CIDR range")
		}
	}
	if s.MaxClients < 0 || s.MaxClients > 16 {
		v.add("serve.max_clients", "0 to 16")
	}
	if s.Device == "" && (s.RTLTCP != "" || s.SpyServer != "") {
		v.add("serve.device", "choose the device to publish: none is picked for you")
	}
	if s.Device != "" {
		found := false
		for _, d := range c.Devices {
			if d.ID == s.Device {
				found = true
			}
		}
		if !found {
			v.add("serve.device", "must be the id of a configured device")
		}
	}
	if (s.RTLTCP != "" || s.SpyServer != "") && len(s.Allow) == 0 {
		v.add("serve.allow", "list who may connect: nothing is allowed by default")
	}
}

// ParseAllow reads one entry of serve.allow: a CIDR range or a single address.
func ParseAllow(a string) (netip.Prefix, error) {
	a = strings.TrimSpace(a)
	if p, err := netip.ParsePrefix(a); err == nil {
		return p, nil
	}
	ip, err := netip.ParseAddr(a)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(ip, ip.BitLen()), nil
}
