package config

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"

	"git.jonis.com.br/jmaurin/fd-airband/freq"
)

// CSV exchange of the channel list, for people who keep their frequencies in a spreadsheet. Columns (header row
// required, in any order, any case): freq_mhz (the only one that must be there; "118,1", "118.1", "118.005" as an 8.33
// designator and "118100k" all work), name, mode (am, nfm), spacing (25k, 12.5k, 8.33k, 50k), priority (yes/no, 1/0,
// sim/não, true/false) and squelch (auto, snr, level, off). The separator is "," or ";" (the first header line says
// which); a file written by a spreadsheet in a comma-decimal locale uses ";".
const csvHeader = "freq_mhz,name,mode,spacing,priority,squelch"

var csvColumnNames = map[string]string{
	"freq_mhz": "freq", "freq": "freq", "frequency": "freq", "frequencia": "freq", "frequência": "freq", "mhz": "freq",
	"name": "name", "label": "name", "nome": "name",
	"mode": "mode", "modo": "mode", "modulation": "mode",
	"spacing": "spacing", "espacamento": "spacing", "espaçamento": "spacing",
	"priority": "priority", "prioridade": "priority", "prio": "priority",
	"squelch": "squelch",
}

// ExportChannelsCSV writes chs (in frequency order) as CSV with a header row, "," separated, "." decimal, UTF-8.
func ExportChannelsCSV(chs []Channel) []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	_ = w.Write(strings.Split(csvHeader, ","))
	for _, c := range SortedChannels(chs) {
		spacing := c.Spacing
		if spacing == "" {
			spacing = "25k"
		}
		prio := "no"
		if c.Priority {
			prio = "yes"
		}
		_ = w.Write([]string{strconv.FormatFloat(float64(c.FreqHz)/1e6, 'f', -1, 64), c.Label, c.Mode, spacing, prio, c.Squelch.Mode})
	}
	w.Flush()
	return b.Bytes()
}

func stripBOM(data []byte) []byte { return bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) }

// ParseChannelsCSV reads a channel list. A bad row is left out and named in the notes (its line number); a file with no
// usable header or no usable row is an error. Channels come back enabled, with ids made from the names.
func ParseChannelsCSV(data []byte) ([]Channel, []ImportNote, error) {
	data = stripBOM(data)
	first, _, _ := strings.Cut(string(data), "\n")
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = ','
	if strings.Count(first, ";") > strings.Count(first, ",") {
		r.Comma = ';'
	}
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	head, err := r.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("no header row: %w", err)
	}
	col := map[string]int{}
	for i, h := range head {
		if k, ok := csvColumnNames[strings.ToLower(strings.TrimSpace(h))]; ok {
			if _, dup := col[k]; !dup {
				col[k] = i
			}
		}
	}
	fi, ok := col["freq"]
	if !ok {
		return nil, nil, fmt.Errorf("the header row has no frequency column (use %q)", csvHeader)
	}
	get := func(rec []string, k string) string {
		if i, ok := col[k]; ok && i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	var out []Channel
	var notes []ImportNote
	used := map[string]bool{}
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		line, _ := r.FieldPos(0)
		if err != nil {
			notes = append(notes, ImportNote{Path: fmt.Sprintf("line %d", line), Msg: err.Error()})
			continue
		}
		if len(rec) == 0 || (len(rec) == 1 && strings.TrimSpace(rec[0]) == "") {
			continue
		}
		path := fmt.Sprintf("line %d", line)
		hz, info, err := freq.Parse(get(rec, "freq"))
		if err != nil || fi >= len(rec) {
			notes = append(notes, ImportNote{Path: path, Msg: fmt.Sprintf("not a frequency: %q", get(rec, "freq"))})
			continue
		}
		c := Channel{FreqHz: hz, Label: get(rec, "name"), Enabled: true, Mode: "am", Spacing: "25k", Squelch: Squelch{Mode: "auto"}}
		if info.Designator833 {
			c.Spacing = "8.33k"
		}
		if m := strings.ToLower(get(rec, "mode")); m != "" {
			if m != "am" && m != "nfm" {
				notes = append(notes, ImportNote{Path: path, Msg: fmt.Sprintf("mode %q is not am or nfm: left out", get(rec, "mode"))})
				continue
			}
			c.Mode = m
		}
		if s := strings.ToLower(get(rec, "spacing")); s != "" {
			if !spacings[s] {
				notes = append(notes, ImportNote{Path: path, Msg: fmt.Sprintf("spacing %q is not 25k, 12.5k, 8.33k or 50k: left out", get(rec, "spacing"))})
				continue
			}
			c.Spacing = s
		}
		if q := strings.ToLower(get(rec, "squelch")); q != "" {
			if !squelchModes[q] {
				notes = append(notes, ImportNote{Path: path, Msg: fmt.Sprintf("squelch %q is not auto, snr, level or off: left out", get(rec, "squelch"))})
				continue
			}
			c.Squelch.Mode = q
		}
		switch strings.ToLower(get(rec, "priority")) {
		case "", "0", "no", "não", "nao", "n", "false", "off":
		case "1", "yes", "sim", "s", "y", "true", "on", "x":
			c.Priority = true
		default:
			notes = append(notes, ImportNote{Path: path, Msg: fmt.Sprintf("priority %q is not yes or no: taken as no", get(rec, "priority"))})
		}
		c.ID = suffixed(slugOf(c.Label, hz), used)
		used[c.ID] = true
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, notes, fmt.Errorf("no usable row in the file")
	}
	return out, notes, nil
}

var accentFold = strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o", "ú", "u", "ù", "u", "û", "u",
	"ü", "u", "ç", "c", "ñ", "n")

// slugOf makes a channel id from the name (accents folded), else from the frequency ("f118100").
func slugOf(label string, hz int64) string {
	return slug(accentFold.Replace(strings.ToLower(label)), fmt.Sprintf("f%d", hz/1000))
}
