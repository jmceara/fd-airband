package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/eeprom"
	"git.jonis.com.br/jmaurin/fd-sdr/device"
	"git.jonis.com.br/jmaurin/fd-sdr/driver"
	"git.jonis.com.br/jmaurin/fd-sdr/driver/fake"
)

// A 422 must name each field as "path"/"msg": the UI printed
// "undefined: undefined" while FieldError had no JSON tags.
func TestHTTP_ValidationBody_RegressionFieldErrorKeys(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	var cb configBody
	r.expect("GET", "config", nil, 200).json(t, &cb)
	cb.Config.Devices = append(cb.Config.Devices, config.Device{ID: "soapy:driver=rtlsdr,serial=00000001",
		Driver: "soapy", Enabled: true, Gain: "auto"})
	got := r.expect("PUT", "config", cb.Config, http.StatusUnprocessableEntity)
	var raw struct {
		Fields []map[string]any `json:"fields"`
	}
	if err := json.Unmarshal(got.body, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.Fields) == 0 {
		t.Fatalf("no fields in %s", got.body)
	}
	for _, f := range raw.Fields {
		p, okP := f["path"].(string)
		m, okM := f["msg"].(string)
		if !okP || !okM || p == "" || m == "" {
			t.Errorf("field %v: want non-empty \"path\" and \"msg\"", f)
		}
	}
}

type fakeSerials struct {
	calls []string
	err   error
}

func (f *fakeSerials) Available() bool { return true }
func (f *fakeSerials) SetSerial(_ context.Context, index int, serial, dir string) (eeprom.Result, error) {
	f.calls = append(f.calls, fmt.Sprintf("%d:%s", index, serial))
	if f.err != nil {
		return eeprom.Result{}, f.err
	}
	return eeprom.Result{Old: "00000001", Serial: serial, Backup: filepath.Join(dir, "b.bin")}, nil
}

// POST devices/serial writes only a free RTL-SDR, by its library index, and
// never a serial another dongle already has.
func TestHTTP_DeviceSerial(t *testing.T) {
	twin := driver.Info{Driver: "rtlsdr", ID: "rtl-00000001", Serial: "00000001"}
	other := driver.Info{Driver: "rtlsdr", ID: "rtl-00000005", Serial: "00000005"}
	m := device.New(device.Options{Sources: []device.Source{device.SourceFuncs{
		Name:   "rtlsdr",
		ListFn: func(context.Context) ([]driver.Info, error) { return []driver.Info{twin, twin, other}, nil },
		OpenFn: func(context.Context, device.Target) (driver.Device, error) {
			return fake.New(fake.Config{ID: "x"}), nil
		},
	}}})
	m.Discover(context.Background())
	fs := &fakeSerials{}
	r := newRig(t, rigOpts{initial: baseConfig(), devices: m, serials: fs})

	keys := map[string]bool{}
	for _, e := range m.Snapshot() {
		keys[e.Key] = true
	}
	second := "rtlsdr:00000001#2"
	if !keys[second] {
		t.Fatalf("keys %v", keys)
	}
	r.expect("POST", "devices/serial", serialBody{Key: second, Serial: "bad serial"}, http.StatusUnprocessableEntity)
	r.expect("POST", "devices/serial", serialBody{Key: "nope", Serial: "00000002"}, http.StatusNotFound)
	r.expect("POST", "devices/serial", serialBody{Key: second, Serial: "00000005"}, http.StatusConflict)

	var ans serialAnswer
	r.expect("POST", "devices/serial", serialBody{Key: second, Serial: "00000002"}, 200).json(t, &ans)
	if ans.Serial != "00000002" || !ans.Replug || len(fs.calls) != 1 || fs.calls[0] != "1:00000002" {
		t.Errorf("answer %+v calls %v", ans, fs.calls)
	}

	lease, err := m.Claim(context.Background(), "rtlsdr:00000005", device.OwnerAirband)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	r.expect("POST", "devices/serial", serialBody{Key: "rtlsdr:00000005", Serial: "00000009"}, http.StatusConflict)
	if len(fs.calls) != 1 {
		t.Errorf("wrote a dongle in use: %v", fs.calls)
	}
}
