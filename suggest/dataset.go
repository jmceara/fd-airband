// Package suggest answers "which airband frequencies are used near here": an
// embedded, compact subset of the OurAirports data (public domain) with every
// airport that publishes a frequency between 118 and 137 MHz, and a query by
// distance from a position (Near).
//
// The data file is suggest/data/airports.tsv.gz, built by suggest/gen from the
// two OurAirports CSV files; data/SOURCE.md says where it comes from, its date
// and its format. It is parsed on the first query and kept in memory (about
// 11 000 airports).
package suggest

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"git.jonis.com.br/jmaurin/fd-airband/freq"
)

//go:embed data/airports.tsv.gz
var embedded []byte

// Frequency is one published frequency of an airport.
type Frequency struct {
	Kind  string // the source's type, upper case ("TWR", "APP", "CTAF", ...)
	Group string // Kind sorted into a few groups, see GroupOf
	Label string // the source's description ("GUARULHOS TWR"), may be empty
	MHz   string // as published, three decimals ("132.750"; 8.33 kHz channels by their designator)
	Hz    int64  // the real frequency (8.33 kHz designators resolved)
	// Spacing is "8.33k" when MHz is an 8.33 kHz channel designator, else "25k".
	Spacing string
}

// Airport is one airport, heliport or seaplane base with its frequencies.
type Airport struct {
	Ident   string // ICAO code or the source's local ident
	Type    string // large_airport, medium_airport, small_airport, heliport, seaplane_base, balloonport
	Name    string
	Country string // ISO 3166-1 alpha-2
	Lat     float64
	Lon     float64
	Freqs   []Frequency
}

// Dataset is the parsed data file.
type Dataset struct {
	Source   string // "OurAirports"
	Date     string // download date of the source files, YYYY-MM-DD
	Airports []Airport
}

var (
	once    sync.Once
	loaded  *Dataset
	loadErr error
)

// Default returns the embedded dataset, parsed once.
func Default() (*Dataset, error) {
	once.Do(func() { loaded, loadErr = Parse(embedded) })
	return loaded, loadErr
}

// Parse reads a data file (gzip'd TSV, see data/SOURCE.md).
func Parse(gz []byte) (*Dataset, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, fmt.Errorf("suggest: %w", err)
	}
	defer zr.Close()
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	if !sc.Scan() {
		return nil, errors.New("suggest: empty data file")
	}
	d := &Dataset{}
	head := strings.Split(sc.Text(), "\t")
	if head[0] != "# fd-airband nearby frequencies v1" {
		return nil, fmt.Errorf("suggest: unknown header %q", head[0])
	}
	for _, kv := range head[1:] {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "source":
			d.Source = v
		case "date":
			d.Date = v
		case "airports":
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n < 100_000 {
				d.Airports = make([]Airport, 0, n)
			}
		}
	}
	line := 1
	for sc.Scan() {
		line++
		t := sc.Text()
		f := strings.Split(t, "\t")
		if strings.HasPrefix(t, "\t") {
			if len(d.Airports) == 0 || len(f) != 4 {
				return nil, fmt.Errorf("suggest: line %d: bad frequency row", line)
			}
			hz, info, err := freq.Parse(f[2])
			if err != nil {
				return nil, fmt.Errorf("suggest: line %d: %w", line, err)
			}
			a := &d.Airports[len(d.Airports)-1]
			a.Freqs = append(a.Freqs, Frequency{Kind: f[1], Group: GroupOf(f[1]), Label: f[3], MHz: f[2], Hz: hz, Spacing: string(info.Spacing)})
			continue
		}
		if len(f) != 6 {
			return nil, fmt.Errorf("suggest: line %d: bad airport row", line)
		}
		lat, e1 := strconv.ParseFloat(f[2], 64)
		lon, e2 := strconv.ParseFloat(f[3], 64)
		if e1 != nil || e2 != nil {
			return nil, fmt.Errorf("suggest: line %d: bad position", line)
		}
		d.Airports = append(d.Airports, Airport{Ident: f[0], Type: f[1], Lat: lat, Lon: lon, Country: f[4], Name: f[5]})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("suggest: %w", err)
	}
	return d, nil
}

// Groups, in the order the interface lists them.
const (
	GroupTower     = "twr"  // tower
	GroupGround    = "gnd"  // ground, ramp, apron
	GroupDelivery  = "del"  // clearance delivery
	GroupATIS      = "atis" // ATIS (recorded information)
	GroupApproach  = "app"  // approach, departure, arrival, radar
	GroupCentre    = "ctr"  // area control centre
	GroupInfo      = "info" // AFIS, aerodrome radio, flight information
	GroupWeather   = "wx"   // automated weather (AWOS, ASOS, VOLMET)
	GroupTraffic   = "trf"  // common traffic frequencies (CTAF, UNICOM, air-to-air)
	GroupOther     = "other"
	groupsInOrder  = "twr gnd del atis app ctr info wx trf other"
	maxKindPrefix  = 6
	defaultGroupsS = "twr gnd del atis app info"
)

var kindGroups = map[string]string{
	"TWR": GroupTower, "TOWER": GroupTower, "A/D": GroupTower, "ADC": GroupTower,
	"GND": GroupGround, "GROUND": GroupGround, "RMP": GroupGround, "RAMP": GroupGround, "APRON": GroupGround, "SMC": GroupGround,
	"CLD": GroupDelivery, "DEL": GroupDelivery, "CLNC": GroupDelivery, "PTD": GroupDelivery,
	"ATIS": GroupATIS, "D-ATIS": GroupATIS,
	"APP": GroupApproach, "DEP": GroupApproach, "ARR": GroupApproach, "RDR": GroupApproach, "RADAR": GroupApproach,
	"TCA": GroupApproach, "DIR": GroupApproach, "GCA": GroupApproach, "PAR": GroupApproach, "TMA": GroupApproach, "ACP": GroupApproach,
	"CNTR": GroupCentre, "CTR": GroupCentre, "ACC": GroupCentre, "ARTC": GroupCentre, "ARTCC": GroupCentre, "CENTER": GroupCentre,
	"AFIS": GroupInfo, "RDO": GroupInfo, "RADIO": GroupInfo, "INFO": GroupInfo, "FIS": GroupInfo, "FIA": GroupInfo, "FSS": GroupInfo,
	"AWOS": GroupWeather, "ASOS": GroupWeather, "AWIB": GroupWeather, "VOLMET": GroupWeather, "PMSV": GroupWeather, "WX": GroupWeather,
	"CTAF": GroupTraffic, "UNIC": GroupTraffic, "UNICOM": GroupTraffic, "A/G": GroupTraffic, "A/A": GroupTraffic, "ATF": GroupTraffic,
	"MF": GroupTraffic, "MULTICOM": GroupTraffic, "ARCAL": GroupTraffic, "PAL": GroupTraffic,
}

// GroupOf sorts a source frequency type into one of the groups above (the
// source's types are free text; unknown ones are "other").
func GroupOf(kind string) string {
	k := strings.ToUpper(strings.TrimSpace(kind))
	if g, ok := kindGroups[k]; ok {
		return g
	}
	for p, g := range kindGroups { // "TWR 2", "APP-W", "ATIS ARR"
		if len(p) >= 3 && len(p) <= maxKindPrefix && strings.HasPrefix(k, p) && len(k) > len(p) && !isLetter(k[len(p)]) {
			return g
		}
	}
	return GroupOther
}

func isLetter(c byte) bool { return c >= 'A' && c <= 'Z' }

// Groups lists every group in display order.
func Groups() []string { return strings.Fields(groupsInOrder) }

// DefaultGroups are the groups the interface preselects for the nearest airport.
func DefaultGroups() []string { return strings.Fields(defaultGroupsS) }
