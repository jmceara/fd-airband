package config

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

// devicesURLErrors validates a configuration holding ds and returns the messages of devices[i].url.
func devicesURLErrors(t *testing.T, ds ...Device) map[int]string {
	t.Helper()
	c := sample()
	base := len(c.Devices)
	c.Devices = append(c.Devices, ds...)
	out := map[int]string{}
	var ve *ValidationError
	if err := c.Validate(); err != nil && !errors.As(err, &ve) {
		t.Fatal(err)
	}
	if ve == nil {
		return out
	}
	for _, fe := range ve.Errors {
		for i := range ds {
			if fe.Path == "devices["+strconv.Itoa(base+i)+"].url" {
				out[i] = fe.Msg
			}
		}
	}
	return out
}

func TestValidate_RemoteURLs(t *testing.T) {
	good := []Device{
		{ID: "a", Driver: "rtltcp", URL: "rtl_tcp://192.0.2.20:1234", Gain: "auto"},
		{ID: "b", Driver: "rtltcp", URL: "192.0.2.20", Gain: "auto"}, // scheme may be left out
		{ID: "c", Driver: "spyserver", URL: "spyserver://spy.example", Gain: "auto"},
		{ID: "d", Driver: "soapy", URL: "soapy://remote=192.0.2.30", Gain: "auto"},
		{ID: "e", Driver: "soapy", URL: "soapy:driver=hackrf,serial=ab", Gain: "auto"}, // a local SoapySDR unit
		{ID: "f", Driver: "sdrpp", URL: "sdrpp://192.0.2.40", Gain: "auto"},
	}
	if errs := devicesURLErrors(t, good...); len(errs) != 0 {
		t.Fatalf("good addresses refused: %v", errs)
	}
	bad := []Device{
		{ID: "a", Driver: "rtltcp", URL: "spyserver://h", Gain: "auto"},      // another driver's scheme
		{ID: "b", Driver: "spyserver", URL: "spyserver://h:0", Gain: "auto"}, // bad port
		{ID: "c", Driver: "soapy", URL: "soapy://remote=", Gain: "auto"},     // no host
		{ID: "d", Driver: "rtltcp", URL: "tcp://u:secret@h:1234", Gain: "auto"},
	}
	errs := devicesURLErrors(t, bad...)
	for i := range bad {
		if errs[i] == "" {
			t.Errorf("%s: %q accepted", bad[i].ID, bad[i].URL)
		}
	}
	if strings.Contains(errs[3], "secret") {
		t.Errorf("the error quotes the password: %s", errs[3])
	}
}
