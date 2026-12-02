package suggest

import (
	"bytes"
	"compress/gzip"
	"math"
	"os"
	"strings"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/freq"
)

// The embedded data file is what the generator promises: header with source and date, airports sorted by ident and
// unique (Find relies on it), positions on the globe, every frequency inside 118–137 MHz, a size that stays small, and
// SOURCE.md naming the same date.
func TestEmbeddedFrequencyDatasetIsValid(t *testing.T) {
	if len(embedded) > 1_500_000 {
		t.Fatalf("data file is %d bytes, the budget is 1.5 MB", len(embedded))
	}
	d, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	if d.Source != "OurAirports" || len(d.Date) != 10 {
		t.Fatalf("header source=%q date=%q", d.Source, d.Date)
	}
	src, err := os.ReadFile("data/SOURCE.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), d.Date) {
		t.Errorf("data/SOURCE.md does not name the data date %s", d.Date)
	}
	if n := len(d.Airports); n < 5000 || n > 50000 {
		t.Fatalf("%d airports", n)
	}
	for i, a := range d.Airports {
		if i > 0 && d.Airports[i-1].Ident >= a.Ident {
			t.Fatalf("not sorted/unique at %q after %q", a.Ident, d.Airports[i-1].Ident)
		}
		if a.Ident == "" || a.Name == "" || a.Type == "" || a.Type == "closed" {
			t.Fatalf("incomplete airport %+v", a)
		}
		if a.Lat < -90 || a.Lat > 90 || a.Lon < -180 || a.Lon > 180 || (a.Lat == 0 && a.Lon == 0) {
			t.Fatalf("%s: position %v,%v", a.Ident, a.Lat, a.Lon)
		}
		if len(a.Freqs) == 0 {
			t.Fatalf("%s has no frequency", a.Ident)
		}
		for _, f := range a.Freqs {
			if f.Hz < 117_975_000 || f.Hz > 137_000_000 || !freq.InAirband(f.Hz) || f.Kind == "" || f.Group == "" {
				t.Fatalf("%s: frequency %+v", a.Ident, f)
			}
		}
	}
}

func TestNearKnownAirports(t *testing.T) {
	d, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		lat, lon float64
		ident    string
		group    string
		hz       int64
	}{
		{-23.4356, -46.4731, "SBGR", GroupTower, 132_750_000}, // Guarulhos tower
		{-23.6261, -46.6564, "SBSP", GroupTower, 127_150_000}, // Congonhas tower
		{-21.1364, -47.7767, "SBRP", GroupATIS, 127_425_000},  // Ribeirão Preto ATIS
	}
	for _, c := range cases {
		got := d.Near(c.lat, c.lon, 30, 0)
		if len(got) == 0 || got[0].Ident != c.ident {
			t.Fatalf("near %v,%v: %+v", c.lat, c.lon, idents(got))
		}
		if got[0].DistKm > 3 {
			t.Errorf("%s at %.1f km", c.ident, got[0].DistKm)
		}
		found := false
		for _, f := range got[0].Freqs {
			found = found || (f.Group == c.group && f.Hz == c.hz)
		}
		if !found {
			t.Errorf("%s lacks %s %d: %+v", c.ident, c.group, c.hz, got[0].Freqs)
		}
		for i := 1; i < len(got); i++ {
			if got[i].DistKm < got[i-1].DistKm || got[i].DistKm > 30 {
				t.Fatalf("order/radius broken: %+v", got)
			}
		}
	}
	// from Guarulhos, Congonhas is ~28 km away: inside 30 km, outside 10 km
	if !contains(d.Near(-23.4356, -46.4731, 30, 50), "SBSP") || contains(d.Near(-23.4356, -46.4731, 10, 50), "SBSP") {
		t.Error("radius not applied")
	}
	if n := len(d.Near(-23.5, -46.6, 300, 3)); n != 3 {
		t.Errorf("max 3 gave %d", n)
	}
	if got := d.Near(0, -30, 50, 0); len(got) != 0 { // mid Atlantic
		t.Errorf("ocean: %v", idents(got))
	}
	if a, ok := d.Find("SBGR"); !ok || a.Country != "BR" {
		t.Errorf("Find SBGR: %+v %v", a, ok)
	}
	if _, ok := d.Find("ZZZZZZ"); ok {
		t.Error("Find of an unknown ident")
	}
}

func TestDistanceKm(t *testing.T) {
	// SBGR → SBSP is about 28 km; a degree of latitude about 111.2 km
	if d := DistanceKm(-23.4356, -46.4731, -23.6261, -46.6564); math.Abs(d-28.1) > 1.5 {
		t.Errorf("SBGR-SBSP %.2f km", d)
	}
	if d := DistanceKm(0, 0, 1, 0); math.Abs(d-111.2) > 0.2 {
		t.Errorf("1° lat %.2f km", d)
	}
	if d := DistanceKm(10, 20, 10, 20); d != 0 {
		t.Errorf("same point %v", d)
	}
}

func TestGroupOf(t *testing.T) {
	for kind, want := range map[string]string{"TWR": GroupTower, "twr 2": GroupTower, "A/D": GroupTower, "GND": GroupGround,
		"CLD": GroupDelivery, "ATIS": GroupATIS, "APP": GroupApproach, "DEP": GroupApproach, "APP-W": GroupApproach,
		"CNTR": GroupCentre, "ACC": GroupCentre, "AFIS": GroupInfo, "RDO": GroupInfo, "AWOS": GroupWeather,
		"CTAF": GroupTraffic, "UNIC": GroupTraffic, "UNICOM": GroupTraffic, "MISC": GroupOther, "TWRX": GroupOther, "": GroupOther} {
		if got := GroupOf(kind); got != want {
			t.Errorf("GroupOf(%q) = %q, want %q", kind, got, want)
		}
	}
	if len(Groups()) != 10 || DefaultGroups()[0] != GroupTower {
		t.Error("groups")
	}
}

func TestParseRejectsBadFiles(t *testing.T) {
	gz := func(s string) []byte {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		w.Write([]byte(s))
		w.Close()
		return b.Bytes()
	}
	const head = "# fd-airband nearby frequencies v1\tsource=X\tdate=2026-01-01\n"
	for name, s := range map[string]string{
		"header":   "# something else\n",
		"orphan":   head + "\tTWR\t118.000\tx\n",
		"position": head + "AAAA\tsmall_airport\tx\t1\tBR\tA\n",
		"columns":  head + "AAAA\tsmall_airport\t1\n",
		"freq":     head + "AAAA\tsmall_airport\t1\t1\tBR\tA\n\tTWR\tabc\tx\n",
	} {
		if _, err := Parse(gz(s)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Parse([]byte("not gzip")); err == nil {
		t.Error("not gzip accepted")
	}
	d, err := Parse(gz(head + "AAAA\tsmall_airport\t1\t2\tBR\tA field\n\tTWR\t118.005\tTower\n"))
	if err != nil || len(d.Airports) != 1 || d.Airports[0].Freqs[0].Hz != 118_000_000 || d.Date != "2026-01-01" {
		t.Fatalf("%+v %v", d, err) // 118.005 is the 8.33 kHz designator of 118.000 MHz
	}
}

func idents(l []Nearby) []string {
	var s []string
	for _, n := range l {
		s = append(s, n.Ident)
	}
	return s
}

func contains(l []Nearby, ident string) bool {
	for _, n := range l {
		if n.Ident == ident {
			return true
		}
	}
	return false
}
