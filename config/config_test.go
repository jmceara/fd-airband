package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func sample() *Config {
	c := Default()
	c.Devices = []Device{{ID: "rtl-00000001", Driver: "rtlsdr", Serial: "00000001", Enabled: true, SampleRate: 2048000, Gain: "auto"}}
	c.Channels = []Channel{
		{ID: "twr", Label: "Tower", FreqHz: 118050000, Spacing: "25k", Mode: "am", Enabled: true, Squelch: Squelch{Mode: "auto"}},
		{ID: "gnd", Label: "Ground", FreqHz: 121900000, Mode: "am", Enabled: true},
	}
	c.Mixers = []Mixer{{ID: "sbsp", Label: "TWR+GND", Inputs: []MixerInput{{Ch: "twr", Pan: -0.3}, {Ch: "gnd", GainDB: -3, Pan: 0.3}}}}
	c.Outputs = []Output{
		{ID: "rec", Type: "file", Enabled: true, Sources: []string{"twr", "gnd"}, File: &FileOut{Dir: "recordings", PerTransmission: true, Format: "wav", MaxAgeDays: 7, MaxGB: 2}},
		{ID: "ice", Type: "icecast", Enabled: true, Sources: []string{"mix:sbsp"}, Icecast: &IcecastOut{URL: "http://icecast.example:8000/sbsp", User: "source", Password: "s3cret", BitrateKbps: 32}},
		{ID: "udp1", Type: "udp", Sources: []string{"twr"}, UDP: &UDPOut{Addr: "192.0.2.10:7355"}},
	}
	c.ApplyDefaults()
	return c
}

func TestDefaultIsValidAndHasEmptyListsNotNull(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	data, err := Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"devices": []`, `"channels": []`, `"outputs": []`, `"mixers": []`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("missing %s in %s", key, data)
		}
	}
}

func TestSampleRoundTripAndAdvancedOmitted(t *testing.T) {
	c := sample()
	data, err := Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "advanced") {
		t.Fatal("absent advanced block must not be written")
	}
	back, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := Encode(back)
	if string(again) != string(data) {
		t.Fatal("encode/decode/encode is not stable")
	}
	if back.Channels[0].Advanced != nil {
		t.Fatal("Advanced must stay nil")
	}
}

func TestAdvancedKeysAreOptionalAndPreserved(t *testing.T) {
	c := sample()
	f := true
	c.Channels[0].Advanced = &Advanced{SyncAM: &f, NR: "light"}
	data, _ := Encode(c)
	if strings.Contains(string(data), "bandwidth_hz") || strings.Contains(string(data), "notch") {
		t.Fatalf("unset advanced keys leaked into %s", data)
	}
	back, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	a := back.Channels[0].Advanced
	if a == nil || a.SyncAM == nil || !*a.SyncAM || a.NR != "light" || a.NB != nil {
		t.Fatalf("advanced lost: %+v", a)
	}
}

func TestValidateFieldPaths(t *testing.T) {
	c := sample()
	c.Audio.RateHz = 44100
	c.Channels[1].ID = "twr"                             // duplicate
	c.Channels[0].FreqHz = 0                             // range
	c.Outputs[0].Sources = []string{"nope", "mix:ghost"} // missing sources
	c.Outputs[2].UDP.Addr = "no-port"
	c.Mixers[0].Inputs[0].Ch = "missing"
	c.Devices = append(c.Devices, Device{ID: "net", Driver: "rtltcp", Gain: "auto"}) // url required
	c.Transcription.Channels = []string{"zzz"}
	err := c.Validate()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want *ValidationError, got %v", err)
	}
	have := map[string]bool{}
	for _, fe := range ve.Errors {
		have[fe.Path] = true
	}
	for _, want := range []string{
		"audio.rate_hz", "channels[1].id", "channels[0].freq_hz",
		"outputs[0].sources[0]", "outputs[0].sources[1]", "outputs[2].udp.addr",
		"mixers[0].inputs[0].ch", "devices[1].url", "transcription.channels[0]",
	} {
		if !have[want] {
			t.Errorf("missing error for %s; got %v", want, ve.Errors)
		}
	}
}

func TestMissingOutputSourceIsRejectedByDecodeAndSave(t *testing.T) {
	c := sample()
	c.Outputs[0].Sources = []string{"ghost"}
	path := filepath.Join(testtmp.Dir(t), "airband.json")
	if err := Save(path, c); err == nil {
		t.Fatal("Save must refuse a config with an unknown source")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("refused Save must not create the file")
	}
}

func TestDecodeRejectsUnknownKeysAndTrailingData(t *testing.T) {
	if _, err := Decode([]byte(`{"version":1,"audioo":{}}`)); err == nil {
		t.Fatal("unknown key accepted")
	}
	if _, err := Decode([]byte(`{"version":1} {"x":1}`)); err == nil {
		t.Fatal("trailing data accepted")
	}
	if _, err := Decode([]byte(`{"version":2}`)); !errors.Is(err, ErrFutureVersion) {
		t.Fatalf("future version: %v", err)
	}
	c, err := Decode([]byte(`{}`)) // no version: treated as v1, defaults applied
	if err != nil || c.Version != 1 || c.Web.Listen != "0.0.0.0:8090" {
		t.Fatalf("minimal doc: %v %+v", err, c)
	}
}

func TestMigrateV1IsIdentityAndStepsRun(t *testing.T) {
	in := []byte(`{"version":1,"audio":{"rate_hz":8000}}`)
	out, err := Migrate(in)
	if err != nil || string(out) != string(in) {
		t.Fatalf("v1 must be untouched: %v %s", err, out)
	}
	table := map[int]step{1: func(d map[string]any) error { d["audio"] = map[string]any{"rate_hz": 16000.0}; return nil }}
	out, err = migrateTo(in, 2, table)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	_ = json.Unmarshal(out, &doc)
	if doc["version"] != 2.0 || doc["audio"].(map[string]any)["rate_hz"] != 16000.0 {
		t.Fatalf("step not applied: %s", out)
	}
	if _, err := migrateTo(in, 3, table); err == nil {
		t.Fatal("missing step must fail")
	}
	if _, err := migrateTo([]byte(`{"version":"x"}`), 1, nil); err == nil {
		t.Fatal("bad version type must fail")
	}
}

func TestSaveLoadAtomicAndMode0600(t *testing.T) {
	dir := testtmp.Dir(t)
	path := filepath.Join(dir, "airband.json")
	c := sample()
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(path)
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v, want 0600", st.Mode().Perm())
		}
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if back.Outputs[1].Icecast.Password != "s3cret" {
		t.Fatal("password must round-trip in the file")
	}
	// Overwrite: no temp files may remain and the content must be the new one.
	c.Scan.DwellMs = 250
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("leftover files after save: %v", entries)
	}
	back, _ = Load(path)
	if back.Scan.DwellMs != 250 {
		t.Fatal("overwrite not applied")
	}
}

func TestConcurrentSavesNeverLeaveATruncatedFile(t *testing.T) {
	path := filepath.Join(testtmp.Dir(t), "airband.json")
	if err := Save(path, sample()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c := sample()
			c.Scan.DwellMs = 100 + i
			for j := 0; j < 5; j++ {
				if err := Save(path, c); err != nil {
					t.Error(err)
					return
				}
				if _, err := Load(path); err != nil {
					t.Errorf("reader saw a bad file: %v", err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestLoadOrDefaultMissingFile(t *testing.T) {
	c, err := LoadOrDefault(filepath.Join(testtmp.Dir(t), "nope.json"))
	if err != nil || len(c.Channels) != 0 {
		t.Fatalf("%v %+v", err, c)
	}
	if _, err := Load(filepath.Join(testtmp.Dir(t), "nope.json")); !os.IsNotExist(err) {
		t.Fatalf("Load of a missing file: %v", err)
	}
}

func TestSecretNeverPrintsAndPublicBlanksIt(t *testing.T) {
	c := sample()
	ice := c.Outputs[1].Icecast
	for _, s := range []string{fmt.Sprint(ice.Password), fmt.Sprintf("%v %+v %s", ice, *ice, ice.Password), fmt.Sprintf("%#v", ice.Password)} {
		if strings.Contains(s, "s3cret") {
			t.Fatalf("secret leaked: %s", s)
		}
	}
	c.Web.Auth.PasswordHash = "hash"
	pub := c.Public()
	if pub.Outputs[1].Icecast.Password != "" || pub.Web.Auth.PasswordHash != "" {
		t.Fatal("Public must blank secrets")
	}
	if c.Outputs[1].Icecast.Password != "s3cret" {
		t.Fatal("Public must not modify the original")
	}
	pubJSON, _ := json.Marshal(pub)
	if strings.Contains(string(pubJSON), "s3cret") || strings.Contains(string(pubJSON), "hash") {
		t.Fatal("secret in public JSON")
	}
}

func TestWatchReloadsOnlyWhenContentChanges(t *testing.T) {
	dir := testtmp.Dir(t)
	path := filepath.Join(dir, "airband.json")
	if err := Save(path, sample()); err != nil {
		t.Fatal(err)
	}
	changes := make(chan *Config, 8)
	errs := make(chan error, 8)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = Watch(ctx, path, WatchOptions{
			Debounce: 30 * time.Millisecond,
			OnChange: func(c *Config) { changes <- c },
			OnError:  func(e error) { errs <- e },
		})
	}()
	t.Cleanup(func() { cancel(); <-done })
	time.Sleep(150 * time.Millisecond) // watcher armed

	// 1. Saving identical content: no reload.
	if err := Save(path, sample()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changes:
		t.Fatal("identical content must not trigger a reload")
	case <-time.After(400 * time.Millisecond):
	}

	// 2. Real change: one reload with the new value.
	c := sample()
	c.Scan.DwellMs = 333
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-changes:
		if got.Scan.DwellMs != 333 {
			t.Fatalf("dwell %d", got.Scan.DwellMs)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no reload after a real change")
	}

	// 3. Invalid content: error reported, no OnChange.
	if err := os.WriteFile(path, []byte(`{"version":1,"audio":{"rate_hz":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errs:
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("want validation error, got %v", err)
		}
	case <-changes:
		t.Fatal("invalid config must not be applied")
	case <-time.After(3 * time.Second):
		t.Fatal("no error for invalid content")
	}
}

func TestWatchNeedsOnChange(t *testing.T) {
	if err := Watch(context.Background(), filepath.Join(testtmp.Dir(t), "x.json"), WatchOptions{}); err == nil {
		t.Fatal("missing OnChange must be an error")
	}
}

// iq_correction is on when absent, off only when written false, never on for Airspy.
func TestDeviceIQCorrection(t *testing.T) {
	on, off := true, false
	cases := []struct {
		d    Device
		want bool
	}{
		{Device{Driver: "rtlsdr"}, true},
		{Device{Driver: "rtlsdr", IQCorrection: &on}, true},
		{Device{Driver: "rtlsdr", IQCorrection: &off}, false},
		{Device{Driver: "iqfile", IQCorrection: &off}, false},
		{Device{Driver: "airspy"}, false},
	}
	for _, c := range cases {
		if got := c.d.IQCorrectionOn(); got != c.want {
			t.Errorf("%+v: IQCorrectionOn = %v, want %v", c.d, got, c.want)
		}
	}
	// absent stays absent on disk
	b, _ := json.Marshal(Device{ID: "a", Driver: "rtlsdr", Gain: "auto"})
	if strings.Contains(string(b), "iq_correction") {
		t.Errorf("absent iq_correction written: %s", b)
	}
	var d Device
	if err := json.Unmarshal([]byte(`{"id":"a","driver":"rtlsdr","iq_correction":false}`), &d); err != nil || d.IQCorrectionOn() {
		t.Fatalf("iq_correction false not read: %v %+v", err, d)
	}
	c := sample()
	c.Devices = append(c.Devices, Device{ID: "air", Driver: "airspy", Gain: "auto", IQCorrection: &on})
	var ve *ValidationError
	if err := c.Validate(); !errors.As(err, &ve) || ve.Errors[0].Path != "devices[1].iq_correction" {
		t.Fatalf("airspy with iq_correction true: %v", err)
	}
	c.Devices[1].IQCorrection = &off
	if err := c.Validate(); err != nil {
		t.Fatalf("airspy with iq_correction false: %v", err)
	}
}

func TestVADMinVoice_DefaultsAndRange(t *testing.T) {
	c := sample()
	ch := c.Channels[0]
	if got := c.VADMinVoiceMs(ch); got != DefaultVADMinVoiceMs || DefaultVADMinVoiceMs != 240 {
		t.Fatalf("default = %d", got)
	}
	zero, big, two := 0, MaxVADMinVoiceMs+1, 2000
	c.Watch.VADMinVoiceMs = &zero
	if got := c.VADMinVoiceMs(ch); got != 0 {
		t.Errorf("watch 0 = %d, want 0 (no minimum)", got)
	}
	ch.VADMinVoiceMs = &two
	if got := c.VADMinVoiceMs(ch); got != 2000 {
		t.Errorf("channel override = %d", got)
	}
	c.Watch.VADMinVoiceMs, c.Channels[0].VADMinVoiceMs = &big, &big
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "watch.vad_min_voice_ms") || !strings.Contains(err.Error(), "channels[0].vad_min_voice_ms") {
		t.Errorf("out-of-range values accepted: %v", err)
	}
}

func TestVADShortOpen_DefaultsOverrideAndRange(t *testing.T) {
	c := sample()
	ch := c.Channels[0]
	if got := c.VADShortOpenMs(ch); got != DefaultVADShortOpenMs || DefaultVADShortOpenMs != 1500 {
		t.Fatalf("default = %d", got)
	}
	w, own, big := 2500, 0, MaxVADMinVoiceMs+1
	c.Watch.VADShortOpenMs = &w
	if got := c.VADShortOpenMs(ch); got != 2500 {
		t.Fatalf("watch value = %d", got)
	}
	ch.VADShortOpenMs = &own
	if got := c.VADShortOpenMs(ch); got != 0 {
		t.Fatalf("channel value (0 = rule off) = %d", got)
	}
	c.Watch.VADShortOpenMs = &big
	c.Channels[0].VADShortOpenMs = &big
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "watch.vad_short_open_ms") || !strings.Contains(err.Error(), "channels[0].vad_short_open_ms") {
		t.Fatalf("out of range accepted: %v", err)
	}
}

func TestChannelATIS_MustBeAnICAOCode(t *testing.T) {
	c := sample()
	c.Channels[0].ATIS = "SBGR"
	if err := c.Validate(); err != nil {
		t.Fatalf("valid code refused: %v", err)
	}
	for _, bad := range []string{"sbgr", "SBG", "SBGRX", "SB-R"} {
		c.Channels[0].ATIS = bad
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "channels[0].atis") {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
}

func TestChannelSkipRepeats_NotOnAnEmergencyWatchChannel(t *testing.T) {
	c := sample()
	c.Channels[0].SkipRepeats = true
	w := true
	c.Channels[0].Watch = &w
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "channels[0].skip_repeats") {
		t.Errorf("accepted on a watch channel: %v", err)
	}
	off := false
	c.Channels[0].Watch = &off
	if err := c.Validate(); err != nil {
		t.Errorf("refused on a normal channel: %v", err)
	}
}
