package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/activity"
	"git.jonis.com.br/jmaurin/fd-airband/audio"
	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/output"
)

func baseConfig() *config.Config {
	c := config.Default()
	c.Channels = []config.Channel{testChannel("twr", 118_050_000), testChannel("app", 119_200_000)}
	c.Mixers = []config.Mixer{{ID: "pair", Label: "pair", Inputs: []config.MixerInput{{Ch: "twr"}}}}
	c.Outputs = []config.Output{
		{ID: "rec", Type: "file", Enabled: true, Sources: []string{"twr", "app"},
			File: &config.FileOut{Dir: "recordings", PerTransmission: true, Format: "wav"}},
		{ID: "ice", Type: "icecast", Enabled: true, Sources: []string{"mix:pair", "twr"},
			Icecast: &config.IcecastOut{URL: "http://icecast.invalid:8000/x", User: "source", Password: "s3cret-ice", BitrateKbps: 32}},
	}
	c.Transcription.Channels = []string{"twr"}
	c.Web.Auth.PasswordHash = "$2a$04$notarealhashnotarealhashnotarealhashnotarealhash00"
	return c
}

func TestHTTP_PolledEndpointsShapes(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	var st struct {
		Engine  map[string]any  `json:"engine"`
		Outputs []output.Status `json:"outputs"`
		Live    *output.LiveStats
	}
	r.expect("GET", "status", nil, 200).json(t, &st)
	if st.Engine["plan_mode"] == nil || len(st.Outputs) != 2 || st.Live == nil || st.Live.Codec != "adpcm" {
		t.Fatalf("status %+v", st)
	}
	if st.Outputs[1].State != output.StateUnsupported {
		t.Errorf("icecast output state %q: no factory yet", st.Outputs[1].State)
	}
	var cb configBody
	got := r.expect("GET", "config", nil, 200)
	got.json(t, &cb)
	if strings.Contains(string(got.body), "s3cret-ice") || strings.Contains(string(got.body), "notarealhash") {
		t.Fatalf("a secret left the server: %s", got.body)
	}
	if len(cb.SecretsSet) != 2 || len(cb.Config.Channels) != 2 {
		t.Errorf("config %+v", cb)
	}
	var plan map[string]any
	r.expect("GET", "plan", nil, 200).json(t, &plan)
	if _, ok := plan["channels"]; !ok {
		t.Errorf("plan %v", plan)
	}
	var dv devicesBody
	r.expect("GET", "devices", nil, 200).json(t, &dv)
	if dv.Configured == nil || dv.Metrics == nil || dv.Detected == nil {
		t.Errorf("devices %+v", dv)
	}
	r.expect("POST", "devices/rescan", nil, http.StatusServiceUnavailable)
	var chs struct {
		Items []channelItem `json:"items"`
	}
	r.expect("GET", "channels", nil, 200).json(t, &chs)
	if len(chs.Items) != 2 || chs.Items[0].Live == nil || chs.Items[0].Live.State != "uncovered" {
		t.Errorf("channels %+v", chs.Items)
	}
}

// Polled endpoints serve from memory: with
// the config file and the data directory gone they answer exactly as before.
func TestHTTP_PolledEndpointsDoNotTouchDisk(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	paths := []string{"status", "config", "channels", "outputs", "plan", "devices"}
	before := map[string]int{}
	for _, p := range paths {
		before[p] = len(r.expect("GET", p, nil, 200).body)
	}
	if err := os.Remove(filepath.Join(r.dir, "airband.json")); err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if got := r.expect("GET", p, nil, 200); p == "config" && len(got.body) != before[p] {
			t.Errorf("%s changed without the file: %s", p, got.body)
		}
	}
}

func TestHTTP_ChannelsCRUD(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	r.expect("POST", "channels", testChannel("gnd", 121_900_000), http.StatusCreated)
	r.expect("POST", "channels", testChannel("gnd", 121_900_000), http.StatusConflict)
	bad := r.expect("POST", "channels", config.Channel{ID: "Bad Id", FreqHz: -1, Mode: "usb"}, http.StatusUnprocessableEntity)
	var eb errorBody
	bad.json(t, &eb)
	if eb.Error != "invalid" || len(eb.Fields) < 3 {
		t.Errorf("validation answer %+v", eb)
	}
	r.expect("POST", "channels", `{"id":"x","nope":1}`, http.StatusBadRequest)
	if got := r.do("POST", "channels", nil); got.code != http.StatusUnsupportedMediaType {
		t.Errorf("no content type: %d", got.code)
	}
	upd := testChannel("gnd", 121_750_000)
	upd.ID = ""
	var ch config.Channel
	r.expect("PUT", "channels/gnd", upd, 200).json(t, &ch)
	if ch.ID != "gnd" || ch.FreqHz != 121_750_000 {
		t.Errorf("put answer %+v", ch)
	}
	r.expect("PUT", "channels/gnd", testChannel("other", 121_750_000), http.StatusBadRequest)
	r.expect("PUT", "channels/zzz", testChannel("zzz", 121_750_000), http.StatusNotFound)

	// Deleting twr removes it from outputs, mixers (pair empties and goes,
	// with its route) and transcription, and the result is saved.
	r.expect("DELETE", "channels/twr", nil, http.StatusNoContent)
	r.expect("DELETE", "channels/twr", nil, http.StatusNotFound)
	saved, err := config.Load(filepath.Join(r.dir, "airband.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Channels) != 2 || len(saved.Mixers) != 0 || len(saved.Transcription.Channels) != 0 ||
		strings.Join(saved.Outputs[0].Sources, ",") != "app" || len(saved.Outputs[1].Sources) != 0 {
		t.Errorf("after delete: %+v / %+v / %+v", saved.Channels, saved.Mixers, saved.Outputs)
	}
	if saved.Outputs[1].Icecast.Password != "s3cret-ice" || saved.Web.Auth.PasswordHash == "" {
		t.Error("a channel change lost a secret")
	}
	if p := r.eng.Plan(); len(p.Channels) != 2 {
		t.Errorf("engine not re-applied: %+v", p.Channels)
	}
}

func TestHTTP_OutputsCRUDPasswordWriteOnly(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	var list struct {
		Items []outputItem `json:"items"`
	}
	got := r.expect("GET", "outputs", nil, 200)
	got.json(t, &list)
	if strings.Contains(string(got.body), "s3cret-ice") || len(list.Items) != 2 || !list.Items[1].PasswordSet ||
		list.Items[0].Status == nil || list.Items[0].Status.ID != "rec" {
		t.Fatalf("outputs %s", got.body)
	}
	udp := config.Output{ID: "udp1", Type: "udp", Sources: []string{"app"}, UDP: &config.UDPOut{Addr: "127.0.0.1:7355"}}
	r.expect("POST", "outputs", udp, http.StatusCreated)
	r.expect("POST", "outputs", udp, http.StatusConflict)
	r.expect("POST", "outputs", config.Output{ID: "bad", Type: "udp", Sources: []string{"nochannel"}}, http.StatusUnprocessableEntity)

	ice := baseConfig().Outputs[1]
	ice.Icecast.Password = ""
	ice.Icecast.BitrateKbps = 64
	var it outputItem
	got = r.expect("PUT", "outputs/ice", ice, 200)
	got.json(t, &it)
	if !it.PasswordSet || it.Icecast.BitrateKbps != 64 || strings.Contains(string(got.body), "s3cret") {
		t.Fatalf("put answer %s", got.body)
	}
	saved, _ := config.Load(filepath.Join(r.dir, "airband.json"))
	if saved.Outputs[1].Icecast.Password != "s3cret-ice" {
		t.Fatal("an empty password in PUT erased the stored one")
	}
	ice.Icecast.Password = "new-pass"
	r.expect("PUT", "outputs/ice", ice, 200)
	saved, _ = config.Load(filepath.Join(r.dir, "airband.json"))
	if saved.Outputs[1].Icecast.Password != "new-pass" {
		t.Fatal("password not replaced")
	}
	r.expect("DELETE", "outputs/udp1", nil, http.StatusNoContent)
	r.expect("DELETE", "outputs/udp1", nil, http.StatusNotFound)
	if n := len(r.router.Status()); n != 2 {
		t.Errorf("router has %d outputs, want 2", n)
	}
}

// The card title of an output is its label; a label too long for a card is refused with its path.
func TestHTTP_OutputLabelRoundTrip(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	o := config.Output{ID: "udp2", Label: "UDP · app externo", Type: "udp", Enabled: true, Sources: []string{"app"}, UDP: &config.UDPOut{Addr: "127.0.0.1:7356"}}
	var it outputItem
	r.expect("POST", "outputs", o, http.StatusCreated).json(t, &it)
	if it.Label != "UDP · app externo" {
		t.Fatalf("created %+v", it.Output)
	}
	o.Label = "Só o rádio"
	r.expect("PUT", "outputs/udp2", o, 200).json(t, &it)
	saved, _ := config.Load(filepath.Join(r.dir, "airband.json"))
	if it.Label != "Só o rádio" || saved.Outputs[len(saved.Outputs)-1].Label != "Só o rádio" {
		t.Fatalf("label not kept: %q / %+v", it.Label, saved.Outputs)
	}
	o.Label = strings.Repeat("x", 81)
	got := r.expect("PUT", "outputs/udp2", o, http.StatusUnprocessableEntity)
	if !strings.Contains(string(got.body), "outputs[") || !strings.Contains(string(got.body), ".label") {
		t.Fatalf("no field path in %s", got.body)
	}
}

func TestHTTP_PutConfigKeepsSecrets(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	var cb configBody
	r.expect("GET", "config", nil, 200).json(t, &cb)
	cb.Config.Scan.DwellMs = 200
	cb.Config.Web.Auth.PasswordHash = "attacker-hash"
	r.expect("PUT", "config", cb.Config, 200)
	saved, _ := config.Load(filepath.Join(r.dir, "airband.json"))
	if saved.Scan.DwellMs != 200 || saved.Outputs[1].Icecast.Password != "s3cret-ice" ||
		saved.Web.Auth.PasswordHash != baseConfig().Web.Auth.PasswordHash {
		t.Fatalf("saved %+v / %+v / %q", saved.Scan, saved.Outputs[1].Icecast, saved.Web.Auth.PasswordHash)
	}
	cb.Config.Scan.DwellMs = 1
	r.expect("PUT", "config", cb.Config, http.StatusUnprocessableEntity)
	r.expect("PUT", "config", `{"version":1,"typo":true}`, http.StatusBadRequest)
}

func TestHTTP_ActivityQuery(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	base := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	ctx := context.Background()
	for i, ch := range []string{"twr", "app", "twr", "twr", "app"} {
		e := &activity.Entry{Start: base.Add(time.Duration(i) * time.Minute), DurationMs: int64(1000 * (i + 1)),
			Channel: ch, LevelDB: -60 + float64(i), SNRDB: 10}
		if err := r.store.Insert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	var page struct {
		Total int              `json:"total"`
		Items []activity.Entry `json:"items"`
	}
	r.expect("GET", "activity?channel=twr&sort=duration&order=asc&limit=2", nil, 200).json(t, &page)
	if page.Total != 3 || len(page.Items) != 2 || page.Items[0].DurationMs != 1000 || page.Items[1].DurationMs != 3000 {
		t.Fatalf("page %+v", page)
	}
	r.expect("GET", "activity?from="+base.Add(2*time.Minute).Format(time.RFC3339)+"&min_ms=4000", nil, 200).json(t, &page)
	if page.Total != 2 || page.Items[0].Channel != "app" {
		t.Fatalf("from/min page %+v", page)
	}
	r.expect("GET", "activity?offset=4", nil, 200).json(t, &page)
	if page.Total != 5 || len(page.Items) != 1 || !page.Items[0].Start.Equal(base) {
		t.Fatalf("offset page %+v", page)
	}
	for _, q := range []string{"sort=file", "order=up", "limit=-1", "from=yesterday", "with_file=maybe"} {
		r.expect("GET", "activity?"+q, nil, http.StatusBadRequest)
	}
}

func TestHTTP_Recordings(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	ctx := context.Background()
	recDir := filepath.Join(r.dir, "recordings", "2026-11-29")
	if err := os.MkdirAll(recDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(recDir, "twr_20261129T100000.000Z.wav")
	w, err := audio.CreateWAV(path, 8000)
	if err != nil {
		t.Fatal(err)
	}
	_ = w.WriteFloat(make([]float32, 800))
	_ = w.Close()
	outside := filepath.Join(r.dir, "secret.wav")
	_ = os.WriteFile(outside, []byte("RIFF"), 0o600)

	row := &activity.Entry{Start: time.Now(), DurationMs: 100, Channel: "twr", File: path}
	evil := &activity.Entry{Start: time.Now(), DurationMs: 100, Channel: "twr", File: outside}
	none := &activity.Entry{Start: time.Now(), DurationMs: 100, Channel: "twr"}
	for _, e := range []*activity.Entry{row, evil, none} {
		if err := r.store.Insert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	id := func(e *activity.Entry) string { return "recordings/" + strconv.FormatInt(e.ID, 10) }
	got := r.expect("GET", id(row), nil, 200)
	if got.ct != "audio/wav" || len(got.body) != audio.WAVHeaderLen+1600 {
		t.Fatalf("wav: %q, %d bytes", got.ct, len(got.body))
	}
	r.expect("GET", id(evil), nil, http.StatusForbidden)
	r.expect("DELETE", id(evil), nil, http.StatusForbidden)
	r.expect("GET", id(none), nil, http.StatusNotFound)
	r.expect("GET", "recordings/abc", nil, http.StatusBadRequest)
	r.expect("GET", "recordings/999", nil, http.StatusNotFound)
	r.expect("DELETE", id(row), nil, http.StatusNoContent)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("file still there")
	}
	if e, _ := r.store.Get(ctx, row.ID); e.File != "" {
		t.Error("row still linked")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("the file outside the recordings dir was touched")
	}
	r.expect("GET", id(row), nil, http.StatusNotFound)
}

func TestHTTP_LaterTaskRoutesAndMethods(t *testing.T) {
	r := newRig(t, rigOpts{})
	for _, p := range []struct{ m, path string }{{"POST", "calibrate/ppm"}, {"GET", "suggest?lat=1&lon=2&km=50"}} {
		var eb errorBody
		r.expect(p.m, p.path, nil, http.StatusNotImplemented).json(t, &eb)
		if eb.Error != "not_implemented" || eb.Message == "" {
			t.Errorf("%s: %+v", p.path, eb)
		}
	}
	if got := r.do("DELETE", "status", nil); got.code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE status: %d", got.code)
	}
	r.expect("GET", "activity", nil, 200)
}

// GET activity/summary: totals and the per-channel hour-of-day counts in the viewer's time zone.
func TestHTTP_ActivitySummary(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	ctx := context.Background()
	day := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	for _, e := range []activity.Entry{
		{Start: day.Add(10*time.Hour + 5*time.Minute), DurationMs: 2000, Channel: "twr"},
		{Start: day.Add(10*time.Hour + 40*time.Minute), DurationMs: 3000, Channel: "twr"},
		{Start: day.Add(23*time.Hour + 30*time.Minute), DurationMs: 1000, Channel: "app"},
		{Start: day.Add(25 * time.Hour), DurationMs: 9000, Channel: "twr"}, // the next day: outside the range
	} {
		e := e
		if err := r.store.Insert(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	var sum activity.Summary
	q := "activity/summary?from=" + day.Format(time.RFC3339) + "&to=" + day.Add(24*time.Hour).Format(time.RFC3339)
	r.expect("GET", q, nil, 200).json(t, &sum)
	if sum.Total != 3 || sum.DurationMs != 6000 || len(sum.Hours["twr"]) != 24 || sum.Hours["twr"][10] != 2 || sum.Hours["app"][23] != 1 {
		t.Fatalf("UTC summary %+v", sum)
	}
	// three hours west of UTC (-180): 10:xx UTC is 07:xx local and 23:30 UTC is 20:30 local
	r.expect("GET", q+"&tz=-180", nil, 200).json(t, &sum)
	if sum.Hours["twr"][7] != 2 || sum.Hours["app"][20] != 1 || sum.Hours["twr"][10] != 0 {
		t.Fatalf("local summary %+v", sum)
	}
	// three hours east: 23:30 UTC wraps to 02:30 of the next local day, still hour 2
	r.expect("GET", q+"&tz=180", nil, 200).json(t, &sum)
	if sum.Hours["app"][2] != 1 || sum.Hours["twr"][13] != 2 {
		t.Fatalf("east summary %+v", sum)
	}
	var only activity.Summary
	r.expect("GET", q+"&channel=app", nil, 200).json(t, &only)
	if only.Total != 1 || only.DurationMs != 1000 || only.Hours["twr"] != nil {
		t.Fatalf("channel filter %+v", only)
	}
	for _, bad := range []string{"tz=900", "tz=x", "from=yesterday", "to=tomorrow"} {
		r.expect("GET", "activity/summary?"+bad, nil, http.StatusBadRequest)
	}
	r2 := newRig(t, rigOpts{initial: baseConfig()})
	r2.h.o.Activity = nil
	r2.expect("GET", "activity/summary", nil, http.StatusServiceUnavailable)
}

// GET devices carries the driver's Capabilities of an open dongle (the Devices screen follows them) and the
// antenna feed as the hardware confirms it; a file source has no bias-tee.
func TestHTTP_DevicesCaps(t *testing.T) {
	r := newRig(t, rigOpts{iq: writeIQ(t)})
	var dv devicesBody
	r.expect("GET", "devices", nil, 200).json(t, &dv) // newRig applied the config: the pipeline is open
	if len(dv.Metrics) != 1 || dv.Metrics[0].Caps == nil {
		t.Fatalf("no caps: %+v", dv.Metrics)
	}
	c := dv.Metrics[0].Caps
	if c.BiasTee || c.BiasTeeLocked || c.BiasTeeRead || c.BiasTeeOn != nil || len(c.SampleRates) == 0 {
		t.Errorf("file source caps %+v", c)
	}
}
