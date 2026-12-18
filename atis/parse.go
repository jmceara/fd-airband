package atis

import (
	"strconv"
	"strings"
	"unicode"
)

// Report is what one transcript says. An empty field was not found.
type Report struct {
	Letter      string `json:"letter,omitempty"`      // information letter, "A".."Z"
	TimeZ       string `json:"time_z,omitempty"`      // observation time "HHMM" (UTC)
	Runway      string `json:"runway,omitempty"`      // "27", "09L"
	WindDir     string `json:"wind_dir,omitempty"`    // degrees, "270"; "calm" for calm wind
	WindSpeed   string `json:"wind_speed,omitempty"`  // knots
	Visibility  string `json:"visibility,omitempty"`  // as spoken, "9999", "10"
	QNH         string `json:"qnh,omitempty"`         // hPa ("1013") or inHg times 100 ("2992", with QNHUnit "inhg")
	QNHUnit     string `json:"qnh_unit,omitempty"`    // "hpa" or "inhg"
	Temperature string `json:"temperature,omitempty"` // degrees Celsius, "-3"
	DewPoint    string `json:"dew_point,omitempty"`
	Fields      int    `json:"fields"` // how many of the above were found
}

var digitWords = map[string]string{
	"zero": "0", "one": "1", "two": "2", "three": "3", "tree": "3", "four": "4", "five": "5", "fife": "5",
	"six": "6", "seven": "7", "eight": "8", "nine": "9", "niner": "9",
	"um": "1", "uma": "1", "dois": "2", "duas": "2", "tres": "3", "quatro": "4", "cinco": "5", "seis": "6",
	"meia": "6", "sete": "7", "oito": "8", "nove": "9",
}

var phonetic = map[string]string{
	"alpha": "A", "alfa": "A", "bravo": "B", "charlie": "C", "delta": "D", "echo": "E", "eco": "E",
	"foxtrot": "F", "foxtrote": "F", "golf": "G", "golfe": "G", "hotel": "H", "india": "I", "juliet": "J",
	"juliett": "J", "julieta": "J", "kilo": "K", "lima": "L", "mike": "M", "november": "N", "novembro": "N",
	"oscar": "O", "papa": "P", "quebec": "Q", "romeo": "R", "romeu": "R", "sierra": "S", "serra": "S",
	"tango": "T", "uniform": "U", "uniforme": "U", "victor": "V", "whiskey": "W", "xray": "X", "yankee": "Y",
	"zulu": "Z",
}

// tokens lower-cases text, drops accents and punctuation (keeping the minus sign before a digit) and joins every
// run of spoken digits or digit groups that follow each other into one token of digits ("one zero one three" and
// "1013" both give "1013").
func tokens(text string) []string {
	var raw []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			raw = append(raw, b.String())
			b.Reset()
		}
	}
	for _, r := range strings.ToLower(text) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(fold(r))
		case r == '-' && b.Len() == 0:
			b.WriteRune(r)
		default:
			flush()
		}
	}
	flush()
	var out []string
	run := ""
	endRun := func() {
		if run != "" {
			out = append(out, run)
			run = ""
		}
	}
	for _, t := range raw {
		if d, ok := digitWords[t]; ok {
			run += d
			continue
		}
		if isDigits(t) {
			run += t
			continue
		}
		endRun()
		out = append(out, t)
	}
	endRun()
	return out
}

func fold(r rune) rune {
	switch r {
	case 'á', 'à', 'ã', 'â', 'ä':
		return 'a'
	case 'é', 'ê', 'è':
		return 'e'
	case 'í', 'ì':
		return 'i'
	case 'ó', 'ô', 'õ', 'ò':
		return 'o'
	case 'ú', 'ù', 'ü':
		return 'u'
	case 'ç':
		return 'c'
	}
	return r
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isNumber(s string) bool { return isDigits(strings.TrimPrefix(s, "-")) }

// after returns the index of the first token past a keyword (any of keys) at or after from, or -1.
func after(t []string, from int, keys ...string) int {
	for i := from; i < len(t); i++ {
		for _, k := range keys {
			if t[i] == k {
				return i + 1
			}
		}
	}
	return -1
}

// Parse reads one transcript.
func Parse(text string) Report {
	t := tokens(text)
	var r Report

	// Information letter: the phonetic word after "information"/"informacao" (the last one wins: the broadcast
	// ends with "advise you have information X").
	for i := 0; i < len(t)-1; i++ {
		if t[i] == "information" || t[i] == "informacao" || t[i] == "atis" {
			if l, ok := phonetic[t[i+1]]; ok {
				r.Letter = l
			}
		}
	}
	// Observation time: four digits followed by zulu / z / utc.
	for i := 0; i+1 < len(t); i++ {
		if len(t[i]) == 4 && isDigits(t[i]) && (t[i+1] == "zulu" || t[i+1] == "z" || t[i+1] == "utc") && t[i][:2] < "24" && t[i][2:] < "60" {
			r.TimeZ = t[i]
			break
		}
	}
	// Runway in use: two digits (01..36) after "runway"/"pista", with the side.
	if i := after(t, 0, "runway", "pista", "runways", "pistas"); i >= 0 && i < len(t) {
		if n, err := strconv.Atoi(t[i]); err == nil && len(t[i]) <= 2 && n >= 1 && n <= 36 && isDigits(t[i]) {
			r.Runway = leftPad(t[i], 2)
			if i+1 < len(t) {
				switch t[i+1] {
				case "left", "esquerda":
					r.Runway += "L"
				case "right", "direita":
					r.Runway += "R"
				case "center", "centre", "centro":
					r.Runway += "C"
				}
			}
		}
	}
	// Wind: direction (3 digits) then speed; or calm.
	if i := after(t, 0, "wind", "vento"); i >= 0 && i < len(t) {
		switch {
		case t[i] == "calm" || t[i] == "calmo":
			r.WindDir, r.WindSpeed = "calm", "0"
		case isDigits(t[i]) && len(t[i]) == 3:
			r.WindDir = t[i]
			for j := i + 1; j < len(t) && j <= i+4; j++ {
				if isDigits(t[j]) && len(t[j]) <= 2 {
					r.WindSpeed = strings.TrimLeft(t[j], "0")
					if r.WindSpeed == "" {
						r.WindSpeed = "0"
					}
					break
				}
			}
		case isDigits(t[i]) && len(t[i]) == 5: // "27015" spoken as one group
			r.WindDir, r.WindSpeed = t[i][:3], strings.TrimLeft(t[i][3:], "0")
			if r.WindSpeed == "" {
				r.WindSpeed = "0"
			}
		}
	}
	if i := after(t, 0, "visibility", "visibilidade"); i >= 0 && i < len(t) && isDigits(t[i]) {
		r.Visibility = t[i]
	}
	if i := after(t, 0, "qnh"); i >= 0 && i < len(t) && isDigits(t[i]) && len(t[i]) == 4 {
		r.QNH, r.QNHUnit = t[i], "hpa"
	} else if i := after(t, 0, "altimeter", "altimetro"); i >= 0 && i < len(t) && isDigits(t[i]) && len(t[i]) == 4 {
		r.QNH, r.QNHUnit = t[i], "inhg"
		if t[i][0] == '9' || t[i][0] == '1' {
			r.QNHUnit = "hpa"
		}
	}
	r.Temperature = signed(t, "temperature", "temperatura")
	r.DewPoint = dew(t)
	r.Fields = count(r)
	return r
}

// dew finds "dew point"/"dewpoint"/"ponto de orvalho".
func dew(t []string) string {
	for i := 0; i < len(t); i++ {
		switch {
		case t[i] == "dewpoint", t[i] == "orvalho":
			return signedAt(t, i+1)
		case t[i] == "dew" && i+1 < len(t) && t[i+1] == "point":
			return signedAt(t, i+2)
		}
	}
	return ""
}

func signed(t []string, keys ...string) string {
	if i := after(t, 0, keys...); i >= 0 {
		return signedAt(t, i)
	}
	return ""
}

// signedAt reads a temperature at i: an optional "minus"/"menos", then one or two digits.
func signedAt(t []string, i int) string {
	neg := false
	if i < len(t) && (t[i] == "minus" || t[i] == "menos" || t[i] == "negativo") {
		neg = true
		i++
	}
	if i < len(t) && isNumber(t[i]) {
		v := strings.TrimPrefix(t[i], "-")
		if len(v) > 2 {
			return ""
		}
		if strings.HasPrefix(t[i], "-") {
			neg = true
		}
		n, _ := strconv.Atoi(v)
		if neg && n != 0 {
			return "-" + strconv.Itoa(n)
		}
		return strconv.Itoa(n)
	}
	return ""
}

func leftPad(s string, n int) string {
	for len(s) < n {
		s = "0" + s
	}
	return s
}

func count(r Report) int {
	n := 0
	for _, v := range []string{r.Letter, r.TimeZ, r.Runway, r.WindDir, r.Visibility, r.QNH, r.Temperature, r.DewPoint} {
		if v != "" {
			n++
		}
	}
	return n
}
