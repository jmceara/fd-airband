package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/fake"
	"github.com/jmceara/fd-sdr/eeprom"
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

// fakeEEPROM stands in for rtl_eeprom: one dongle per index, each with a serial in memory.
type fakeEEPROM struct {
	mu      sync.Mutex
	serials []string
	calls   []string
}

func (f *fakeEEPROM) run(_ context.Context, _ string, args []string, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.Join(args, " "))
	idx := int(args[1][0] - '0')
	rep := func(s string) string {
		return "Current configuration:\nManufacturer:\t\tRealtek\nProduct:\t\tRTL2838\nSerial number:\t\t" + s + "\nSerial number enabled:\tyes\n"
	}
	switch args[2] {
	case "-r":
		if err := writeFile(args[3]); err != nil {
			return "", err
		}
		return rep(f.serials[idx]) + "Dump to " + args[3] + " successful.\n", errors.New("exit status 1")
	case "-s":
		f.serials[idx] = args[3]
		return rep(f.serials[idx]) + "Configuration successfully written.\n", nil
	}
	return "", errors.New("unexpected arguments")
}

func writeFile(p string) error { return os.WriteFile(p, []byte{1, 2, 3}, 0o600) }

// devices/identity renames only a free RTL-SDR, by its library index and serial, behind the check, the ticket and
// the typed confirmation, and never to a serial another dongle already has.
func TestHTTP_DeviceIdentity(t *testing.T) {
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
	fe := &fakeEEPROM{serials: []string{"00000001", "00000001", "00000005"}}
	svc := &eeprom.Service{Tool: eeprom.Tool{Run: fe.run}, Dir: testtmp.Dir(t),
		Units:   func() []eeprom.Unit { return eeprom.UnitsOf(m.Snapshot(), engine.DefaultOwner) },
		Probe:   func(context.Context, int) error { return nil },
		Holders: func(context.Context) ([]eeprom.Holder, error) { return nil, nil },
		Rescan:  m.Discover}
	r := newRig(t, rigOpts{initial: baseConfig(), devices: m, identity: svc})

	var st eeprom.Status
	r.expect("GET", "devices/identity/status", nil, 200).json(t, &st)
	if !st.Available {
		t.Fatalf("status %+v", st)
	}
	var chk eeprom.CheckResult
	r.expect("POST", "devices/identity/check", eeprom.CheckRequest{Index: 1, Serial: "00000001"}, 200).json(t, &chk)
	if !chk.Free || chk.Token == "" || len(chk.Taken) != 2 {
		t.Fatalf("check %+v", chk)
	}
	r.expect("POST", "devices/identity/apply", eeprom.ApplyRequest{Token: chk.Token, Serial: "00000005", Confirm: "00000005"}, http.StatusConflict)
	r.expect("POST", "devices/identity/check", eeprom.CheckRequest{Index: 1, Serial: "00000001"}, 200).json(t, &chk)
	r.expect("POST", "devices/identity/apply", eeprom.ApplyRequest{Token: chk.Token, Serial: "00000002", Confirm: "no"}, http.StatusUnprocessableEntity)
	r.expect("POST", "devices/identity/check", eeprom.CheckRequest{Index: 1, Serial: "00000001"}, 200).json(t, &chk)
	var ans eeprom.ApplyResult
	r.expect("POST", "devices/identity/apply", eeprom.ApplyRequest{Token: chk.Token, Serial: "00000002", Confirm: "00000002"}, 200).json(t, &ans)
	if ans.Serial != "00000002" || ans.OldSerial != "00000001" || !ans.Replug || fe.serials[1] != "00000002" || fe.serials[0] != "00000001" {
		t.Errorf("answer %+v serials %v", ans, fe.serials)
	}

	// a dongle this receiver holds is not written
	lease, err := m.Claim(context.Background(), "rtlsdr:00000005", engine.DefaultOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	before := len(fe.calls)
	chk = eeprom.CheckResult{}
	r.expect("POST", "devices/identity/check", eeprom.CheckRequest{Index: 2, Serial: "00000005"}, 200).json(t, &chk)
	if chk.Free || chk.Token != "" || len(chk.Busy) != 1 || chk.Busy[0].Owner != engine.DefaultOwner {
		t.Errorf("held dongle: %+v", chk)
	}
	if len(fe.calls) != before {
		t.Errorf("rtl_eeprom was run for a dongle in use: %v", fe.calls[before:])
	}
}

// Without the service the routes answer 503, and the login still covers them.
func TestHTTP_DeviceIdentityNotAvailable(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	r.expect("GET", "devices/identity/status", nil, http.StatusServiceUnavailable)
}
