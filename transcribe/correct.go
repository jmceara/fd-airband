package transcribe

import (
	"strings"
	"unicode"
)

// Correct tidies the words a recogniser got right but wrote the way people say them on the radio, and fixes a
// callsign that differs from an aircraft heard near the channel by one character:
//
//   - the code numbers of radiotelephony become digits when they come in a run ("quatro meia nove cinco" is
//     4695, "uno três três decimal sete cinco" is 133.75; a lone "um" or "meia" stays a word);
//   - a run of three or more words of the phonetic alphabet becomes the letters ("Papa Romeu Fox Victor Charlie"
//     is PR-FVC for a Brazilian registration);
//   - an airline name followed by a flight number, or a registration, that is one character away from exactly
//     one of callsigns (the aircraft near the channel, "TAM4695", "PRFVC") takes that callsign's characters.
//
// Anything else is left as the recogniser wrote it. changes counts what was rewritten.
func Correct(text string, callsigns []string) (out string, changes int) {
	toks := tokenize(text)
	toks, n := joinNumbers(toks)
	changes += n
	toks, n = joinLetters(toks)
	changes += n
	toks, n = matchCallsigns(toks, callsigns)
	changes += n
	return untokenize(toks), changes
}

type token struct {
	word bool   // a run of letters and digits (a hyphen inside a word joins it); false = separators
	s    string // the text
}

func tokenize(s string) []token {
	var out []token
	var cur []rune
	isWord := false
	flush := func() {
		if len(cur) > 0 {
			out = append(out, token{word: isWord, s: string(cur)})
			cur = cur[:0]
		}
	}
	rs := []rune(s)
	for i, r := range rs {
		w := unicode.IsLetter(r) || unicode.IsDigit(r)
		// "X-ray" and "PR-FVC" stay one word: a hyphen between two letters or digits
		if r == '-' && i > 0 && i+1 < len(rs) && (unicode.IsLetter(rs[i-1]) || unicode.IsDigit(rs[i-1])) && (unicode.IsLetter(rs[i+1]) || unicode.IsDigit(rs[i+1])) && isWord {
			w = true
		}
		if w != isWord {
			flush()
			isWord = w
		}
		cur = append(cur, r)
	}
	flush()
	return out
}

func untokenize(toks []token) string {
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.s)
	}
	return b.String()
}

// fold lower-cases a word and drops its accents, for lookups.
func fold(s string) string {
	s = strings.ToLower(s)
	r := strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "é", "e", "ê", "e", "í", "i", "ó", "o", "ô", "o", "õ", "o", "ú", "u", "ç", "c")
	return r.Replace(s)
}

// codeDigit maps the number words of the official phraseology (and the English ones) to a digit.
var codeDigit = map[string]string{
	"zero": "0", "uno": "1", "um": "1", "uma": "1", "dois": "2", "duas": "2", "tres": "3", "quatro": "4", "cinco": "5",
	"meia": "6", "sete": "7", "oito": "8", "nove": "9",
	"one": "1", "two": "2", "three": "3", "tree": "3", "four": "4", "five": "5", "fife": "5", "six": "6", "seven": "7",
	"eight": "8", "nine": "9", "niner": "9",
}

// digitOf returns the digits a word stands for: a code number word, or a word made only of digits.
func digitOf(w string) (string, bool) {
	if d, ok := codeDigit[fold(w)]; ok {
		return d, true
	}
	for _, r := range w {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return w, w != ""
}

// joiner reports whether the separator between two words of a number may be skipped: spaces, a hyphen, and a comma
// when allowComma (the recogniser often writes "quatro, meia, nove, cinco").
func joiner(sep string, allowComma bool) bool {
	for _, r := range sep {
		switch {
		case r == ' ' || r == '-':
		case r == ',' && allowComma:
		default:
			return false
		}
	}
	return sep != ""
}

func joinNumbers(toks []token) ([]token, int) {
	var out []token
	changes := 0
	for i := 0; i < len(toks); {
		if !toks[i].word {
			out = append(out, toks[i])
			i++
			continue
		}
		d, ok := digitOf(toks[i].s)
		if !ok {
			out = append(out, toks[i])
			i++
			continue
		}
		// a run of digit words: collect while the next word is one too and the separator joins them
		end, digits, words := i, d, 1
		var seps []string
		for j := i + 2; j < len(toks); j += 2 {
			nd, nok := digitOf(toks[j].s)
			if !toks[j-1].word && toks[j].word && nok && joiner(toks[j-1].s, true) {
				seps = append(seps, toks[j-1].s)
				digits += nd
				words++
				end = j
				continue
			}
			break
		}
		commas := false
		for _, s := range seps {
			commas = commas || strings.Contains(s, ",")
		}
		// a run joined across commas needs three words; "dois, três pistas" stays as it was written
		if words < 2 || (commas && words < 3) {
			out = append(out, toks[i])
			i++
			continue
		}
		// "… decimal …" between two runs: 133.75
		if end+2 < len(toks) && !toks[end+1].word && strings.TrimSpace(toks[end+1].s) == "" && fold(toks[end+2].s) == "decimal" {
			if k := end + 4; k < len(toks) && toks[k].word {
				if _, nok := digitOf(toks[k].s); nok {
					frac, kend := "", k
					for j := k; j < len(toks); j += 2 {
						nd, nok := digitOf(toks[j].s)
						if !toks[j].word || !nok || (j > k && !joiner(toks[j-1].s, true)) {
							break
						}
						frac += nd
						kend = j
					}
					out = append(out, token{word: true, s: digits + "." + frac})
					changes++
					i = kend + 1
					continue
				}
			}
		}
		out = append(out, token{word: true, s: digits})
		changes++
		i = end + 1
	}
	return out, changes
}

// nato maps the phonetic alphabet words (Portuguese manual spelling and the usual variants) to letters.
var nato = map[string]string{
	"alfa": "A", "alpha": "A", "bravo": "B", "charlie": "C", "delta": "D", "echo": "E", "foxtrot": "F", "fox": "F",
	"golf": "G", "hotel": "H", "india": "I", "juliett": "J", "juliet": "J", "juliete": "J", "kilo": "K", "lima": "L",
	"mike": "M", "november": "N", "oscar": "O", "papa": "P", "quebec": "Q", "romeu": "R", "romeo": "R", "sierra": "S",
	"tango": "T", "uniform": "U", "victor": "V", "whiskey": "W", "x-ray": "X", "xray": "X", "yankee": "Y", "zulu": "Z",
}

func joinLetters(toks []token) ([]token, int) {
	var out []token
	changes := 0
	for i := 0; i < len(toks); {
		l, ok := "", false
		if toks[i].word {
			l, ok = nato[fold(toks[i].s)]
		}
		if !ok {
			out = append(out, toks[i])
			i++
			continue
		}
		letters, end, words := l, i, 1
		for j := i + 2; j < len(toks); j += 2 {
			nl, nok := "", false
			if toks[j].word {
				nl, nok = nato[fold(toks[j].s)]
			}
			if !nok || toks[j-1].word || !joiner(toks[j-1].s, true) {
				break
			}
			letters += nl
			end = j
			words++
		}
		if words < 3 {
			out = append(out, toks[i])
			i++
			continue
		}
		if len(letters) == 5 && letters[0] == 'P' && strings.ContainsRune("PRTSUH", rune(letters[1])) {
			letters = letters[:2] + "-" + letters[2:] // Brazilian registration PR-FVC
		}
		out = append(out, token{word: true, s: letters})
		changes++
		i = end + 1
	}
	return out, changes
}

// telephony maps the radio name of a Brazilian airline to its callsign prefix.
var telephony = map[string]string{"gol": "GLO", "azul": "AZU", "tam": "TAM", "latam": "TAM", "tamcargo": "LTG"}

func matchCallsigns(toks []token, callsigns []string) ([]token, int) {
	var known []string
	for _, c := range callsigns {
		if c = strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(c), " ", ""), "-", "")); c != "" {
			known = append(known, c)
		}
	}
	if len(known) == 0 {
		return toks, 0
	}
	changes := 0
	for i := 0; i < len(toks); i++ {
		if !toks[i].word {
			continue
		}
		// an airline name followed by digits: TAM 4195
		if icao, ok := telephony[fold(toks[i].s)]; ok && i+2 < len(toks) && !toks[i+1].word && joiner(toks[i+1].s, true) && toks[i+2].word {
			if d, isNum := digitOf(toks[i+2].s); isNum && toks[i+2].s == d && len(d) >= 2 {
				if fixed, found := nearest(icao+d, known); found && fixed != icao+d {
					toks[i+2].s = fixed[len(icao):]
					changes++
				}
			}
			continue
		}
		// a registration: PR-FVC
		if w := strings.ToUpper(strings.ReplaceAll(toks[i].s, "-", "")); len(w) == 5 && w[0] == 'P' && strings.ContainsRune("PRTSUH", rune(w[1])) && isLetters(w) {
			if fixed, found := nearest(w, known); found && fixed != w {
				toks[i].s = fixed[:2] + "-" + fixed[2:]
				changes++
			}
		}
	}
	return toks, changes
}

func isLetters(s string) bool {
	for _, r := range s {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

// nearest returns the one callsign of known that is c itself or differs from it in exactly one character (same
// length); ok is false when none does or when two do (a guess between two aircraft is not a correction).
func nearest(c string, known []string) (string, bool) {
	found := ""
	for _, k := range known {
		if k == c {
			return k, true
		}
		if len(k) != len(c) {
			continue
		}
		diff := 0
		for i := 0; i < len(c); i++ {
			if c[i] != k[i] {
				diff++
			}
		}
		if diff == 1 {
			if found != "" && found != k {
				return "", false
			}
			found = k
		}
	}
	return found, found != ""
}
