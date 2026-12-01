package freq

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
)

func TestParseTable(t *testing.T) {
	cases := []struct {
		in   string
		hz   int64
		d833 bool
	}{
		{"118.1", 118100000, false},
		{"118,1", 118100000, false},
		{"118.100 MHz", 118100000, false},
		{"118.100mhz", 118100000, false},
		{"118100k", 118100000, false},
		{"118100 kHz", 118100000, false},
		{"118100", 118100000, false},
		{"118100000", 118100000, false},
		{"118100000 Hz", 118100000, false},
		{"121.5", 121500000, false},
		{"121,500", 121500000, false},
		{"1.09G", 1090000000, false},
		{"1090 M", 1090000000, false},
		{"0.1185", 118500, false},
		// 8.33 kHz designators (ICAO Annex 10 Vol V).
		{"118.005", 118000000, true},
		{"118.010", 118008333, true},
		{"118.015", 118016667, true},
		{"118.025", 118025000, false}, // pure 25 kHz channel
		{"118.030", 118025000, true},
		{"118.035", 118033333, true},
		{"118.040", 118041667, true},
		{"118.050", 118050000, false},
		{"118.055", 118050000, true},
		{"121.505", 121500000, true},
		{"136.990", 136991667, true},
		{"136.975", 136975000, false},
		{"118.0050 MHz", 118005000, false}, // four decimals: literal frequency
		{"118005k", 118005000, false},      // explicit kHz: literal frequency
	}
	for _, c := range cases {
		hz, info, err := Parse(c.in)
		if err != nil {
			t.Errorf("Parse(%q): %v", c.in, err)
			continue
		}
		if hz != c.hz || info.Designator833 != c.d833 {
			t.Errorf("Parse(%q) = %d, %+v; want %d, d833=%v", c.in, hz, info, c.hz, c.d833)
		}
		if c.d833 && info.Spacing != Spacing833k {
			t.Errorf("Parse(%q) spacing %q", c.in, info.Spacing)
		}
	}
}

func TestParseErrors(t *testing.T) {
	syntax := []string{"", "  ", "abc", "118.1.2", "118,1,2", ".", "118.1 xyz", "-118.1", "118.1MHzz", "1 1 8..1"}
	for _, in := range syntax {
		if _, _, err := Parse(in); !errors.Is(err, ErrSyntax) {
			t.Errorf("Parse(%q) err = %v, want ErrSyntax", in, err)
		}
	}
	rng := []string{"0", "0.0", "0 MHz", "118100000000000", "7G", "1.1234567891"}
	for _, in := range rng {
		if _, _, err := Parse(in); !errors.Is(err, ErrRange) {
			t.Errorf("Parse(%q) err = %v, want ErrRange", in, err)
		}
	}
}

func TestInAirband(t *testing.T) {
	for hz, want := range map[int64]bool{107999999: false, 108000000: true, 121500000: true, 137000000: true, 137000001: false} {
		if InAirband(hz) != want {
			t.Errorf("InAirband(%d) != %v", hz, want)
		}
	}
}

func TestDesignator833(t *testing.T) {
	cases := map[int64]string{
		118000000: "118.005",
		118008333: "118.010",
		118016667: "118.015",
		118025000: "118.030",
		118041667: "118.040",
		136991667: "136.990",
	}
	for hz, want := range cases {
		got, ok := Designator833(hz)
		if !ok || got != want {
			t.Errorf("Designator833(%d) = %q,%v want %q", hz, got, ok, want)
		}
	}
	for _, hz := range []int64{118004000, 118012000, 107000000, 137000000, 121510000} {
		if d, ok := Designator833(hz); ok {
			t.Errorf("Designator833(%d) = %q, want not on grid", hz, d)
		}
	}
}

func TestFormat(t *testing.T) {
	cases := []struct {
		hz   int64
		sp   Spacing
		want string
	}{
		{118050000, Spacing25k, "118.050 MHz"},
		{121500000, "", "121.500 MHz"},
		{118000000, Spacing833k, "118.005 (8.33)"},
		{118008333, Spacing833k, "118.010 (8.33)"},
		{118008333, Spacing25k, "118.008333 MHz"},
		{118004000, Spacing833k, "118.004 MHz"}, // off grid: plain display
		{1090000000, Spacing25k, "1.09 GHz"},
		{118500, Spacing25k, "118.5 kHz"},
		{500, Spacing25k, "500 Hz"},
	}
	for _, c := range cases {
		if got := Format(c.hz, c.sp); got != c.want {
			t.Errorf("Format(%d,%q) = %q want %q", c.hz, c.sp, got, c.want)
		}
	}
}

func TestRoundTripFormatParse(t *testing.T) {
	for _, in := range []string{"118.1", "121.5", "118.005", "118.010", "118.015", "118.040", "136.990", "119.375", "130.200"} {
		hz, info, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		text := Format(hz, info.Spacing)
		hz2, info2, err := Parse(trimUnit(text))
		if err != nil {
			t.Fatalf("Parse(Format(%q)=%q): %v", in, text, err)
		}
		if hz2 != hz || info2.Designator833 != info.Designator833 {
			t.Errorf("round trip %q -> %q -> %d,%v (was %d,%v)", in, text, hz2, info2.Designator833, hz, info.Designator833)
		}
	}
}

// trimUnit turns "118.005 (8.33)" / "118.050 MHz" back into typed input.
func trimUnit(s string) string {
	for i, c := range s {
		if c == ' ' {
			return s[:i]
		}
	}
	return s
}

// TestSharedCases runs testdata/cases.json, the table the browser's parser (web/js/freq.js) is tested against
// too, so the two implementations cannot drift apart.
func TestSharedCases(t *testing.T) {
	b, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Parse []struct {
			In      string `json:"in"`
			Hz      int64  `json:"hz"`
			D833    bool   `json:"d833"`
			Spacing string `json:"spacing"`
		} `json:"parse"`
		Errors []struct {
			In  string `json:"in"`
			Err string `json:"err"`
		} `json:"errors"`
		Designator []struct {
			Hz         int64   `json:"hz"`
			Designator *string `json:"designator"`
		} `json:"designator833"`
		Format []struct {
			Hz      int64  `json:"hz"`
			Spacing string `json:"spacing"`
			Out     string `json:"out"`
		} `json:"format"`
		Airband []struct {
			Hz int64 `json:"hz"`
			In bool  `json:"in"`
		} `json:"airband"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Parse) < 20 || len(c.Errors) < 10 || len(c.Designator) < 6 || len(c.Format) < 5 || len(c.Airband) < 4 {
		t.Fatalf("cases.json is too small to be a guard: %+v", c)
	}
	for _, x := range c.Parse {
		hz, info, err := Parse(x.In)
		if err != nil || hz != x.Hz || info.Designator833 != x.D833 || string(info.Spacing) != x.Spacing {
			t.Errorf("Parse(%q) = %d %+v %v; want %d d833=%v %s", x.In, hz, info, err, x.Hz, x.D833, x.Spacing)
		}
	}
	for _, x := range c.Errors {
		want := ErrSyntax
		if x.Err == "range" {
			want = ErrRange
		}
		if _, _, err := Parse(x.In); !errors.Is(err, want) {
			t.Errorf("Parse(%q) err = %v, want %v", x.In, err, want)
		}
	}
	for _, x := range c.Designator {
		d, ok := Designator833(x.Hz)
		if (x.Designator == nil) == ok || (ok && d != *x.Designator) {
			t.Errorf("Designator833(%d) = %q,%v; want %v", x.Hz, d, ok, x.Designator)
		}
	}
	for _, x := range c.Format {
		if got := Format(x.Hz, Spacing(x.Spacing)); got != x.Out {
			t.Errorf("Format(%d,%q) = %q want %q", x.Hz, x.Spacing, got, x.Out)
		}
	}
	for _, x := range c.Airband {
		if InAirband(x.Hz) != x.In {
			t.Errorf("InAirband(%d) != %v", x.Hz, x.In)
		}
	}
}
