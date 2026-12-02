//go:build ignore

// Command gen builds suggest/data/airports.tsv.gz from the two OurAirports
// CSV files (public domain, https://ourairports.com/data/):
//
//	go run ./suggest/gen -airports airports.csv -frequencies airport-frequencies.csv -date 2026-12-02
//
// It keeps the airports that are not closed and have at least one frequency
// inside 118-137 MHz, and only those frequencies. The output is sorted by
// ident and gzip'd without a timestamp, so the same input gives the same bytes.
// See suggest/data/SOURCE.md for the format.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type airport struct {
	ident, kind, name, country string
	lat, lon                   float64
	freqs                      []freq
}

type freq struct {
	kind, mhz, desc string
}

func main() {
	airports := flag.String("airports", "airports.csv", "OurAirports airports.csv")
	frequencies := flag.String("frequencies", "airport-frequencies.csv", "OurAirports airport-frequencies.csv")
	out := flag.String("out", filepath.Join("suggest", "data", "airports.tsv.gz"), "output file")
	date := flag.String("date", "", "download date of the CSV files (YYYY-MM-DD)")
	flag.Parse()
	if *date == "" {
		log.Fatal("-date is required")
	}
	byRef := map[string]*airport{}
	read(*airports, func(row map[string]string) {
		if row["type"] == "closed" {
			return
		}
		lat, e1 := strconv.ParseFloat(row["latitude_deg"], 64)
		lon, e2 := strconv.ParseFloat(row["longitude_deg"], 64)
		if e1 != nil || e2 != nil || row["ident"] == "" {
			return
		}
		byRef[row["id"]] = &airport{ident: clean(row["ident"]), kind: clean(row["type"]), name: clean(row["name"]),
			country: clean(row["iso_country"]), lat: lat, lon: lon}
	})
	nf := 0
	read(*frequencies, func(row map[string]string) {
		a := byRef[row["airport_ref"]]
		if a == nil {
			return
		}
		mhz, err := strconv.ParseFloat(row["frequency_mhz"], 64)
		if err != nil || mhz < 118 || mhz > 137 {
			return
		}
		kind := strings.ToUpper(clean(row["type"]))
		if kind == "" {
			kind = "MISC"
		}
		s := strconv.FormatFloat(mhz, 'f', 3, 64)
		for _, f := range a.freqs {
			if f.kind == kind && f.mhz == s {
				return // listed twice
			}
		}
		a.freqs = append(a.freqs, freq{kind: kind, mhz: s, desc: clean(row["description"])})
		nf++
	})
	var list []*airport
	nf = 0
	for _, a := range byRef {
		if len(a.freqs) == 0 {
			continue
		}
		sort.Slice(a.freqs, func(i, j int) bool {
			if a.freqs[i].mhz != a.freqs[j].mhz {
				return a.freqs[i].mhz < a.freqs[j].mhz
			}
			return a.freqs[i].kind < a.freqs[j].kind
		})
		nf += len(a.freqs)
		list = append(list, a)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].ident != list[j].ident {
			return list[i].ident < list[j].ident
		}
		return list[i].name < list[j].name
	})
	var b bytes.Buffer
	fmt.Fprintf(&b, "# fd-airband nearby frequencies v1\tsource=OurAirports\tdate=%s\tairports=%d\tfrequencies=%d\n",
		*date, len(list), nf)
	for _, a := range list {
		fmt.Fprintf(&b, "%s\t%s\t%.5f\t%.5f\t%s\t%s\n", a.ident, a.kind, a.lat, a.lon, a.country, a.name)
		for _, f := range a.freqs {
			fmt.Fprintf(&b, "\t%s\t%s\t%s\n", f.kind, f.mhz, f.desc)
		}
	}
	var z bytes.Buffer
	w, _ := gzip.NewWriterLevel(&z, gzip.BestCompression)
	w.Write(b.Bytes())
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, z.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s: %d airports, %d frequencies, %d bytes (%d plain)\n", *out, len(list), nf, z.Len(), b.Len())
}

// clean keeps a field on one line and out of the separators.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func read(path string, row func(map[string]string)) {
	f, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	head, err := r.Read()
	if err != nil {
		log.Fatal(err)
	}
	for {
		rec, err := r.Read()
		if err == io.EOF {
			return
		}
		if err != nil {
			log.Fatalf("%s: %v", path, err)
		}
		m := make(map[string]string, len(head))
		for i, h := range head {
			if i < len(rec) {
				m[h] = rec[i]
			}
		}
		row(m)
	}
}
