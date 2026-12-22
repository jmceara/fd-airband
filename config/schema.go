// Package config defines airband.json: the schema (version 1), defaults,
// validation with per-field errors, atomic save, hot-reload watching and
// schema migration.
package config

import "github.com/jmceara/fd-sdr/plotkit"

// CurrentVersion is the schema version written by this build.
const CurrentVersion = 1

// Secret is a string that never prints itself: fmt verbs and logging show a
// mask, while encoding/json stores the real value (the file is mode 0600).
// The API layer must blank secrets with Config.Public before sending a config out.
type Secret string

// String masks the value for fmt and logs.
func (s Secret) String() string {
	if s == "" {
		return ""
	}
	return "***"
}

// GoString masks the value for %#v.
func (s Secret) GoString() string { return `"` + s.String() + `"` }

// Config is the whole airband.json document.
type Config struct {
	Version       int           `json:"version"`
	Audio         Audio         `json:"audio"`
	Devices       []Device      `json:"devices"`
	Channels      []Channel     `json:"channels"`
	Scan          Scan          `json:"scan"`
	Mixers        []Mixer       `json:"mixers"`
	Outputs       []Output      `json:"outputs"`
	Transcription Transcription `json:"transcription"`
	Watch         WatchSettings `json:"watch"`
	Display       Display       `json:"display,omitzero"`
	// ListenPage holds how the web interface lays out the Listen page (absent = automatic columns, cards on a phone).
	ListenPage ListenPage `json:"listen_page,omitzero"`
	// Station is where the antenna is: the centre of the nearby-airport suggestions (GET suggest). Absent = the
	// host's station position, when the host gives one (the standalone receiver asks for it in the assistant).
	Station *Station `json:"station,omitempty"`
	Web     Web      `json:"web"`
	// Serve publishes the IQ of one dongle to other programs (rtl_tcp, SpyServer). Off when empty; read at start.
	Serve Serve `json:"serve,omitzero"`
}

// Serve is the network publication of a dongle already in use.
type Serve struct {
	RTLTCP     string   `json:"rtl_tcp,omitempty"`     // listen address of the rtl_tcp server ("" = off)
	SpyServer  string   `json:"spyserver,omitempty"`   // listen address of the SpyServer server ("" = off)
	Device     string   `json:"device,omitempty"`      // id of the configured device to publish (required when a server is on)
	Allow      []string `json:"allow,omitempty"`       // CIDR ranges (or single addresses) that may connect; none = nobody
	MaxClients int      `json:"max_clients,omitempty"` // 0 = 2
}

// Station is the antenna position in decimal degrees and the radius of the nearby-airport suggestions.
type Station struct {
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	RadiusKm float64 `json:"radius_km,omitempty"` // 0 = 50 km
}

// Audio holds the global audio settings.
type Audio struct {
	RateHz      int    `json:"rate_hz"`      // 8000 or 16000
	StreamCodec string `json:"stream_codec"` // "adpcm" or "pcm16"
}

// Device is one receiver (local dongle or remote source).
type Device struct {
	ID         string `json:"id"`
	Driver     string `json:"driver"` // rtlsdr, airspy, soapy, rtltcp, spyserver, sdrpp, iqfile
	Serial     string `json:"serial,omitempty"`
	URL        string `json:"url,omitempty"` // remote receivers (rtl_tcp://host:1234) or IQ file path
	Enabled    bool   `json:"enabled"`
	SampleRate int    `json:"sample_rate"` // 0 = chosen by the planner
	Gain       string `json:"gain"`        // "auto" or dB as text ("38.6")
	PPM        int    `json:"ppm"`
	BiasTee    bool   `json:"bias_tee"`
	// IQCorrection removes the DC offset (the line at the centre of the spectrum) and the I/Q gain/phase
	// mismatch before the channelizer and the spectrum. Absent = on. Airspy corrects in its own
	// driver, so the switch never applies to it.
	IQCorrection *bool `json:"iq_correction,omitempty"`
	// SmartGain: with gain "auto", the receiver steps the tuner's gain table itself (down while the ADC
	// clips, up while the noise floor sits under the ADC's own noise) instead of the tuner's AGC. Absent
	// = on. Only 8-bit receivers with a gain table (RTL-SDR, rtl_tcp) use it; a fixed gain is never touched.
	SmartGain *bool `json:"smart_gain,omitempty"`
	// PPMTracking: the receiver follows the slow drift of its reference from the strong carriers it hears
	// and adjusts the correction (at most 2 ppm a day) on top of PPM. Absent = on; drivers without a
	// frequency correction ignore it.
	PPMTracking *bool `json:"ppm_tracking,omitempty"`
}

// SmartGainOn reports whether the smart gain switch is on (absent = on).
func (d Device) SmartGainOn() bool { return d.SmartGain == nil || *d.SmartGain }

// PPMTrackingOn reports whether drift tracking is on (absent = on).
func (d Device) PPMTrackingOn() bool { return d.PPMTracking == nil || *d.PPMTracking }

// IQCorrectionOn reports whether the engine corrects this device's IQ.
func (d Device) IQCorrectionOn() bool {
	if d.Driver == "airspy" {
		return false
	}
	return d.IQCorrection == nil || *d.IQCorrection
}

// Channel is one frequency to listen on.
type Channel struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	FreqHz   int64     `json:"freq_hz"`
	Spacing  string    `json:"spacing,omitempty"` // "25k" (default), "12.5k", "8.33k", "50k"
	Mode     string    `json:"mode"`              // "am" or "nfm"
	Priority bool      `json:"priority"`
	Enabled  bool      `json:"enabled"`
	Squelch  Squelch   `json:"squelch"`
	Advanced *Advanced `json:"advanced,omitempty"` // absent = everything automatic
	// Watch marks an emergency watch channel: an opening raises a high-priority alert and is always
	// recorded (with watch.emergency on). Absent = by frequency: 121.500 and 243.000 MHz are watch channels.
	Watch *bool `json:"watch,omitempty"`
	// Area is where the channel's traffic is (an airport's tower or approach): the aircraft within its radius
	// are stored with every transmission ("who was on the air"). Absent = the host's station position, when
	// the host gives one.
	Area *Area `json:"area,omitempty"`
	// Diversity: when a dongle is left over after every window has one, it receives this channel too (another
	// antenna) and the engine keeps, every 20 ms, the branch with the best signal-to-noise ratio. Off by default.
	Diversity bool `json:"diversity,omitempty"`
	// VAD overrides watch.vad for this channel: true keeps only openings that carried a voice, false keeps every
	// opening. Absent = watch.vad. Ignored on emergency watch channels.
	VAD *bool `json:"vad,omitempty"`
	// VADMinVoiceMs overrides watch.vad_min_voice_ms for this channel (0 = no minimum). Absent = watch.vad_min_voice_ms.
	// Only read while the channel's VAD is on.
	VADMinVoiceMs *int `json:"vad_min_voice_ms,omitempty"`
	// VADShortOpenMs overrides watch.vad_short_open_ms for this channel (0 = rule off). Absent = watch.vad_short_open_ms.
	VADShortOpenMs *int `json:"vad_short_open_ms,omitempty"`
	// ATIS marks the channel as an airport's automatic terminal information broadcast and names the airport (ICAO,
	// four letters): its transcripts are turned into data (letter, runway, wind, QNH, ...), see GET atis.
	ATIS string `json:"atis,omitempty"`
	// SkipRepeats drops the recording of an automatic bulletin (ATIS, VOLMET) that repeats an earlier one word for
	// word, recognised by an audio fingerprint; the repeat is logged and points at the original. Off by default; never
	// on an emergency watch channel.
	SkipRepeats bool `json:"skip_repeats,omitempty"`
}

// EmergencyFreqsHz are the frequencies that are watch channels unless the channel says otherwise:
// 121.500 MHz (VHF guard) and 243.000 MHz (UHF guard).
var EmergencyFreqsHz = []int64{121_500_000, 243_000_000}

// WatchOn reports whether the channel is an emergency watch channel (absent = by frequency).
func (c Channel) WatchOn() bool {
	if c.Watch != nil {
		return *c.Watch
	}
	for _, f := range EmergencyFreqsHz {
		if c.FreqHz == f {
			return true
		}
	}
	return false
}

// Area is a circle on the ground: a centre in decimal degrees and a radius.
type Area struct {
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	RadiusKm float64 `json:"radius_km,omitempty"` // 0 = watch.radius_km
}

// Squelch selects the squelch strategy of a channel.
type Squelch struct {
	Mode    string   `json:"mode"`               // "auto", "snr", "level", "off"
	LevelDB *float64 `json:"level_db,omitempty"` // threshold for "level"/"snr" modes
}

// Advanced overrides the automatic voice chain. Every key is optional: nil or
// empty means automatic and is never written to the file.
type Advanced struct {
	BandwidthHz *int   `json:"bandwidth_hz,omitempty"`
	SyncAM      *bool  `json:"sync_am,omitempty"`
	Notch       string `json:"notch,omitempty"` // "auto", "off", "on"
	NR          string `json:"nr,omitempty"`    // "off", "light", "medium", "strong"
	NB          *bool  `json:"nb,omitempty"`
	Limiter     *bool  `json:"limiter,omitempty"`
	EQ          *bool  `json:"eq,omitempty"`
}

// Scan tunes the automatic scan controller.
type Scan struct {
	DwellMs         int `json:"dwell_ms"`
	MaxHoldS        int `json:"max_hold_s"`
	PriorityRevisit int `json:"priority_revisit_ms"`
	// ProbeMs is the shortest visit of a window: once the channels are measuring, a window with no carrier is left after
	// this long instead of the whole dwell (0 = off, every visit lasts the dwell).
	ProbeMs int `json:"probe_ms"`
	// ActivityOrder visits the busier windows more often (decaying activity weight); false = plain round-robin.
	ActivityOrder bool `json:"activity_order"`
}

// Mixer sums several channels into one stereo source routable to outputs as
// "mix:<id>". While a priority channel among its inputs is
// heard, the other inputs are lowered by DuckDB.
type Mixer struct {
	ID     string       `json:"id"`
	Label  string       `json:"label"`
	Inputs []MixerInput `json:"inputs"`
	// DuckDB is the priority ducking depth in dB: nil = DefaultDuckDB, 0 = off.
	DuckDB *float64 `json:"duck_db,omitempty"`
}

// DefaultDuckDB is how much a mixer lowers its other inputs while a priority
// channel is heard, when the mixer does not say.
const DefaultDuckDB = 12.0

// Duck returns the effective ducking depth in dB (0 = no ducking).
func (m Mixer) Duck() float64 {
	if m.DuckDB == nil {
		return DefaultDuckDB
	}
	return *m.DuckDB
}

// MixerInput is one channel inside a mixer.
type MixerInput struct {
	Ch     string  `json:"ch"`
	GainDB float64 `json:"gain_db"`
	Pan    float64 `json:"pan"` // -1 (left) .. 1 (right)
}

// Output sends audio from its sources (channel ids or "mix:<mixer id>") somewhere.
// Exactly the sub-object matching Type is used.
type Output struct {
	ID        string      `json:"id"`
	Label     string      `json:"label,omitempty"` // shown on the card; empty = the id
	Type      string      `json:"type"`            // file, icecast, soundcard, udp, pipe
	Enabled   bool        `json:"enabled"`
	Sources   []string    `json:"sources"`
	File      *FileOut    `json:"file,omitempty"`
	Icecast   *IcecastOut `json:"icecast,omitempty"`
	Soundcard *SoundOut   `json:"soundcard,omitempty"`
	UDP       *UDPOut     `json:"udp,omitempty"`
	Pipe      *PipeOut    `json:"pipe,omitempty"`
}

// FileOut records audio to disk.
type FileOut struct {
	Dir             string  `json:"dir"`
	PerTransmission bool    `json:"per_transmission"`
	Format          string  `json:"format"` // "wav" (default), "opus" (Ogg Opus, libopus), "mp3" (external ffmpeg)
	MaxAgeDays      int     `json:"max_age_days"`
	MaxGB           float64 `json:"max_gb"`
	// MinFreeGB pauses recording while the disk holding dir has less free
	// space than this (0 = DefaultMinFreeGB); recording resumes by itself.
	MinFreeGB float64 `json:"min_free_gb,omitempty"`
}

// DefaultMinFreeGB is the free space a file output leaves on its disk.
const DefaultMinFreeGB = 1.0

// MinFree returns the effective free-space floor in GB.
func (f FileOut) MinFree() float64 {
	if f.MinFreeGB <= 0 {
		return DefaultMinFreeGB
	}
	return f.MinFreeGB
}

// IcecastOut streams to an Icecast mount.
type IcecastOut struct {
	URL         string `json:"url"`
	User        string `json:"user"`
	Password    Secret `json:"password,omitempty"`
	BitrateKbps int    `json:"bitrate_kbps"`
	Format      string `json:"format,omitempty"` // "opus" (default, native) or "mp3" (external ffmpeg)
	// SendTags sends the label of the channel that starts transmitting as the
	// stream title.
	SendTags bool `json:"send_tags,omitempty"`
}

// SoundOut plays on a local audio device.
type SoundOut struct {
	Device string `json:"device"`
}

// UDPOut sends raw PCM16 datagrams.
type UDPOut struct {
	Addr string `json:"addr"` // host:port
}

// PipeOut writes PCM16 to the stdin of an external command.
type PipeOut struct {
	Command string `json:"command"`
}

// Transcription configures speech-to-text.
type Transcription struct {
	Mode     string   `json:"mode"`          // "off", "local", "remote", "auto" (local or remote by board)
	Model    string   `json:"model"`         // "auto", "tiny", "base", "small" or a model file (.bin)
	Language string   `json:"language"`      // "auto" (or empty), "en", "pt", … (Whisper language codes)
	Channels []string `json:"channels"`      // empty = every channel
	URL      string   `json:"url,omitempty"` // remote engine
	// Binary is the whisper-server program; empty = looked for in <data>/whisper, the usual places and the PATH.
	Binary string `json:"binary,omitempty"`
	// Threads given to Whisper; 0 = the cores the receiver leaves free, minus one (at least one).
	Threads int `json:"threads,omitempty"`
	// MaxAgeH drops queued clips that waited longer than this many hours; 0 = 6.
	MaxAgeH int `json:"max_age_h,omitempty"`
	// Keywords are the words and phrases (a callsign too) that raise an alert when a transcript contains them, on
	// top of the built-in emergency phrases unless KeywordsBuiltin is false.
	Keywords []string `json:"keywords,omitempty"`
	// KeywordsBuiltin: also alert on the emergency phrases (MAYDAY, PAN PAN). Absent = on.
	KeywordsBuiltin *bool `json:"keywords_builtin,omitempty"`
	// Vocabulary is what the recogniser is told to expect (units, airlines, phraseology, the phonetic alphabet) as
	// groups, most useful first; each group is a sentence of the prompt (commas separate its words) and the end is
	// cut when the prompt is full. Empty = the built-in groups of the language.
	Vocabulary []string `json:"vocabulary,omitempty"`
	// Correct writes the code numbers of a transcript as digits and fixes a callsign that is one character away from
	// an aircraft heard near the channel (transcribe.Correct). Absent = on.
	Correct *bool `json:"correct,omitempty"`
}

// CorrectOn reports whether the transcript correction is on (absent = on).
func (t Transcription) CorrectOn() bool {
	return t.Correct == nil || *t.Correct
}

// BuiltinKeywordsOn reports whether the built-in emergency phrases raise alerts (absent = on).
func (t Transcription) BuiltinKeywordsOn() bool {
	return t.KeywordsBuiltin == nil || *t.KeywordsBuiltin
}

// Limits of Transcription.Keywords.
const (
	MaxKeywords   = 50
	MaxKeywordLen = 40
)

// Limits of Transcription.Vocabulary.
const (
	MaxVocabulary    = 20  // groups
	MaxVocabularyLen = 300 // characters of one group
)

// WatchSettings holds the switches of the automatic watch features. Every switch has a documented default and the
// zero value of the block is that default.
type WatchSettings struct {
	// Emergency: an opening on a watch channel raises a high-priority event (and the host's alert, when it
	// has one) and is recorded even when no output records the channel. Absent = on.
	Emergency *bool `json:"emergency,omitempty"`
	// Aircraft: every transmission stores the aircraft that were near the channel's area at that moment, when
	// the host supplies aircraft positions (ADS-B). Absent = on; without an aircraft source it does nothing.
	Aircraft *bool `json:"aircraft,omitempty"`
	// RadiusKm is the default radius around a channel's area (0 = DefaultRadiusKm).
	RadiusKm float64 `json:"radius_km,omitempty"`
	// IQSnippet keeps the channel's IQ from 2 s before to 2 s after every opening, for debugging. Off by
	// default.
	IQSnippet bool `json:"iq_snippet,omitempty"`
	// IQSnippetMaxMB bounds the disk the IQ snippets use (0 = DefaultIQSnippetMaxMB); the oldest go first.
	IQSnippetMaxMB int `json:"iq_snippet_max_mb,omitempty"`
	// Discovery watches the windows already tuned for carriers on frequencies no channel has and suggests the
	// ones heard again and again ("118.875 MHz heard 12 times today"). Absent = on.
	Discovery *bool `json:"discovery,omitempty"`
	// DiscoveryMinHits is how many times a day a frequency must be heard to be suggested (0 = DefaultDiscoveryMinHits).
	DiscoveryMinHits int `json:"discovery_min_hits,omitempty"`
	// VAD (voice-activity detection): an opening without a voice (an empty carrier, noise, a steady tone) is
	// neither recorded nor written to the activity log. Off by default; a channel's own "vad" overrides it.
	// Emergency watch channels are never filtered.
	VAD bool `json:"vad,omitempty"`
	// VADMinVoiceMs is the least audio an opening (or a discovered carrier) must have to count as a voice while the VAD
	// is on: a shorter one is judged "no voice". Absent = DefaultVADMinVoiceMs; 0 = no minimum.
	VADMinVoiceMs *int `json:"vad_min_voice_ms,omitempty"`
	// VADShortOpenMs is the length of audio under which an opening is "short" and must show a stronger syllable rhythm
	// (at least 20 % of its frames jumping) to count as a voice, while the VAD is on. Absent = DefaultVADShortOpenMs;
	// 0 = no stronger rule.
	VADShortOpenMs *int `json:"vad_short_open_ms,omitempty"`
	// RFHealth follows the noise floor of every dongle and channel and raises an alarm when it rises by
	// RFHealthRiseDB within RFHealthMinutes (interference, a broken antenna, a dead preamplifier). Absent = on.
	RFHealth *bool `json:"rf_health,omitempty"`
	// RFHealthRiseDB is the rise that alarms (0 = DefaultRFHealthRiseDB).
	RFHealthRiseDB float64 `json:"rf_health_rise_db,omitempty"`
	// RFHealthMinutes is the window the rise is measured over (0 = DefaultRFHealthMinutes).
	RFHealthMinutes int `json:"rf_health_minutes,omitempty"`
}

// Watch defaults.
const (
	DefaultRadiusKm         = 50.0
	DefaultIQSnippetMaxMB   = 512
	DefaultDiscoveryMinHits = 3
	DefaultRFHealthRiseDB   = 6.0
	DefaultRFHealthMinutes  = 10
	// DefaultVADMinVoiceMs: long enough to drop a PTT click or an interference pulse, short enough to keep a brief
	// "confirm" or "stand by"; short openings must also pass the stricter rhythm test of the vad package.
	DefaultVADMinVoiceMs = 240
	// DefaultVADShortOpenMs: a short call has few frames, so under this much audio the rhythm test is stricter.
	DefaultVADShortOpenMs = 1500
	// MaxVADMinVoiceMs bounds vad_min_voice_ms (and vad_short_open_ms).
	MaxVADMinVoiceMs = 60_000
)

// DiscoveryOn reports whether active-frequency discovery is on (absent = on).
func (w WatchSettings) DiscoveryOn() bool { return w.Discovery == nil || *w.Discovery }

// MinHits returns the effective number of daily hits that makes a suggestion.
func (w WatchSettings) MinHits() int {
	if w.DiscoveryMinHits <= 0 {
		return DefaultDiscoveryMinHits
	}
	return w.DiscoveryMinHits
}

// RFHealthOn reports whether the noise-floor watch is on (absent = on).
func (w WatchSettings) RFHealthOn() bool { return w.RFHealth == nil || *w.RFHealth }

// RiseDB returns the effective noise-floor rise that raises the RF-health alarm.
func (w WatchSettings) RiseDB() float64 {
	if w.RFHealthRiseDB <= 0 {
		return DefaultRFHealthRiseDB
	}
	return w.RFHealthRiseDB
}

// RiseMinutes returns the effective window of the RF-health rise, in minutes.
func (w WatchSettings) RiseMinutes() int {
	if w.RFHealthMinutes <= 0 {
		return DefaultRFHealthMinutes
	}
	return w.RFHealthMinutes
}

// VADOn reports whether voice-activity detection filters ch's openings: the channel's own switch, else watch.vad.
// An emergency watch channel is never filtered (a beacon on 121.5 MHz is a swept tone, not a voice).
func (c *Config) VADOn(ch Channel) bool {
	if ch.WatchOn() {
		return false
	}
	if ch.VAD != nil {
		return *ch.VAD
	}
	return c.Watch.VAD
}

// VADMinVoiceMs returns the least audio, in ms, that makes an opening of ch a voice (0 = no minimum): the channel's
// own value, else watch.vad_min_voice_ms, else DefaultVADMinVoiceMs.
func (c *Config) VADMinVoiceMs(ch Channel) int {
	if ch.VADMinVoiceMs != nil {
		return *ch.VADMinVoiceMs
	}
	return c.Watch.VADMinVoice()
}

// VADShortOpenMs returns the audio length under which an opening of ch needs the stronger rhythm (0 = rule off): the
// channel's own value, else watch.vad_short_open_ms, else DefaultVADShortOpenMs.
func (c *Config) VADShortOpenMs(ch Channel) int {
	if ch.VADShortOpenMs != nil {
		return *ch.VADShortOpenMs
	}
	if c.Watch.VADShortOpenMs != nil {
		return *c.Watch.VADShortOpenMs
	}
	return DefaultVADShortOpenMs
}

// VADMinVoice returns the effective watch.vad_min_voice_ms.
func (w WatchSettings) VADMinVoice() int {
	if w.VADMinVoiceMs != nil {
		return *w.VADMinVoiceMs
	}
	return DefaultVADMinVoiceMs
}

// EmergencyOn reports whether the emergency watch is on (absent = on).
func (w WatchSettings) EmergencyOn() bool { return w.Emergency == nil || *w.Emergency }

// AircraftOn reports whether the "who was on the air" correlation is on (absent = on).
func (w WatchSettings) AircraftOn() bool { return w.Aircraft == nil || *w.Aircraft }

// Radius returns the effective default radius in km.
func (w WatchSettings) Radius() float64 {
	if w.RadiusKm <= 0 {
		return DefaultRadiusKm
	}
	return w.RadiusKm
}

// IQSnippetMaxBytes returns the effective disk bound of the IQ snippets.
func (w WatchSettings) IQSnippetMaxBytes() int64 {
	mb := w.IQSnippetMaxMB
	if mb <= 0 {
		mb = DefaultIQSnippetMaxMB
	}
	return int64(mb) << 20
}

// Display holds how the web interface draws the spectrum and the waterfall (the plot kit's section), kept in
// the configuration so that every browser shows the same picture. Nothing in the receiver reads it.
type Display = plotkit.Display

// Display levels modes.
const (
	LevelsAuto   = plotkit.LevelsAuto
	LevelsManual = plotkit.LevelsManual
)

// ListenPage holds how the Listen page of the web interface lays the channels out, kept in the configuration so
// that every browser shows the same page. Nothing in the receiver reads it.
type ListenPage struct {
	// Columns of channel cards under the waterfall on a wide screen: 0 = 3, 2 or 1 by the width; 2 or 3 = always
	// that many (one on a phone).
	Columns int `json:"columns,omitempty"`
	// Phone is the layout on a phone: "" or "cards" = the channel cards; "list" = a compact list whose rows open a
	// bottom sheet with the controls.
	Phone string `json:"phone,omitempty"`
}

// Phone layouts of ListenPage.
const (
	PhoneCards = "cards"
	PhoneList  = "list"
)

// Web configures the standalone web server (ignored when embedded in the host).
type Web struct {
	Listen string  `json:"listen"`
	Auth   WebAuth `json:"auth"`
}

// WebAuth is the standalone admin login.
type WebAuth struct {
	Enabled      bool   `json:"enabled"`
	PasswordHash Secret `json:"password_hash,omitempty"`
}
