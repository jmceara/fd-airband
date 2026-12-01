package app

import (
	"testing"

	"git.jonis.com.br/jmaurin/fd-sdr/driver"
)

// One RTL-SDR showed as two dongles: the native driver and SoapyRTLSDR both
// listed it.
func TestWithoutNativeUnits_RegressionSoapyListsNativeUnitTwice(t *testing.T) {
	in := []driver.Info{
		{Driver: "soapy", ID: "soapy:driver=rtlsdr,serial=00000001"},
		{Driver: "soapy", ID: "soapy:driver=airspy,serial=aa"},
		{Driver: "soapy", ID: "soapy:driver=hackrf,serial=bb"},
	}
	got := withoutNativeUnits(in, map[string]bool{"rtlsdr": true, "airspy": false})
	if len(got) != 2 || got[0].ID != in[1].ID || got[1].ID != in[2].ID {
		t.Fatalf("got %+v", got)
	}
	if n := len(withoutNativeUnits(in, map[string]bool{})); n != 3 {
		t.Errorf("no native library: %d units, want 3", n)
	}
	if in[0].ID != "soapy:driver=rtlsdr,serial=00000001" {
		t.Error("input modified")
	}
}
