package transcribe

import (
	"strings"
	"unicode"
)

// maxPromptChars keeps the prompt under ~200 Whisper tokens (English text runs about 4 characters a token; ICAO
// words and callsigns are shorter, so the bound is conservative).
const maxPromptChars = 600

// header opens the prompt per language; it is not editable.
var header = map[string]string{
	"en": "Air traffic control radio.",
	"pt": "Rádio do controle de tráfego aéreo.",
	"es": "Radio del control de tránsito aéreo.",
	"fr": "Radio du contrôle de la circulation aérienne.",
	"de": "Flugfunk der Flugverkehrskontrolle.",
	"it": "Radio del controllo del traffico aereo.",
}

const natoAlphabet = "Alfa Bravo Charlie Delta Echo Foxtrot Golf Hotel India Juliett Kilo Lima Mike November Oscar Papa Quebec Romeo Sierra Tango Uniform Victor Whiskey X-ray Yankee Zulu"

// defaultGroups is the radiotelephony a prompt carries when the operator did not write a list of his own, per
// language, as groups (a group is a sentence of the prompt: commas separate its words, a group without commas is a
// run of words such as the alphabet), most useful first: the end is what a long prompt loses. The form matters:
// measured on real clips, a prompt of sentences like these beat the same words as one long comma list (word error
// rate 0.59 against 0.74 on the medium model). Brazilian Portuguese follows the official phraseology manual: 1 is
// "uno" and 6 is "meia".
var defaultGroups = map[string][]string{
	"en": {
		"Tower, ground, approach, departure, center",
		"Runway, taxi, hold short, line up and wait, cleared to land, cleared for takeoff, climb, descend, maintain, flight level, heading, squawk, roger, wilco, affirm, negative",
		"Alfa Bravo Charlie Delta Echo Foxtrot Golf Hotel India Juliett Kilo Lima Mike November Oscar Papa Quebec Romeo Sierra Tango Uniform Victor Whiskey X-ray Yankee Zulu",
		"One two tree four fife six seven eight niner zero",
	},
	"pt": {
		"Torre, solo, controle, aproximação, centro",
		"Pista, táxi, livre pouso, livre decolagem, mantenha, nível de voo, proa, suba, desça, transponder, ciente, afirmo, negativo, prossiga, chame",
		"Alfa Bravo Charlie Delta Echo Foxtrot Golf Hotel India Juliett Kilo Lima Mike November Oscar Papa Quebec Romeu Sierra Tango Uniform Victor Whiskey X-ray Yankee Zulu",
		"Uno dois três quatro cinco meia sete oito nove zero",
	},
	"es": {
		"Torre, tierra, control, aproximación, salidas, centro",
		"Pista, rodaje, mantenga posición, alinee y espere, autorizado a aterrizar, autorizado a despegar, ascienda, descienda, mantenga, nivel de vuelo, rumbo, transpondedor, recibido, afirmativo, negativo",
		natoAlphabet,
		"Uno dos tres cuatro cinco seis siete ocho nueve cero",
	},
	"fr": {
		"Tour, sol, approche, départ, centre",
		"Piste, roulage, point d'arrêt, alignez-vous et attendez, autorisé à atterrir, autorisé au décollage, montez, descendez, maintenez, niveau de vol, cap, transpondeur, bien reçu, affirmatif, négatif",
		natoAlphabet,
		"Un deux trois quatre cinq six sept huit neuf zéro",
	},
	"de": {
		"Turm, Rollkontrolle, Anflug, Abflug, Radar",
		"Piste, rollen, Rollhalt, einreihen und warten, Landung frei, Startfreigabe, steigen, sinken, halten, Flugfläche, Steuerkurs, Transponder, verstanden, bestätigt, negativ",
		natoAlphabet,
		"Eins zwei drei vier fünf sechs sieben acht neun null",
	},
	"it": {
		"Torre, terra, controllo, avvicinamento, partenze, centro",
		"Pista, rullaggio, attesa, allinearsi e attendere, autorizzato all'atterraggio, autorizzato al decollo, salire, scendere, mantenere, livello di volo, prua, transponder, ricevuto, affermativo, negativo",
		natoAlphabet,
		"Uno due tre quattro cinque sei sette otto nove zero",
	},
}

func langKey(language string) string {
	l := strings.ToLower(language)
	if _, ok := defaultGroups[l]; ok {
		return l
	}
	return "en" // "auto" and unknown languages use English, the ICAO language
}

// DefaultVocabulary returns the built-in groups a prompt carries for the language (a copy).
func DefaultVocabulary(language string) []string {
	return append([]string(nil), defaultGroups[langKey(language)]...)
}

// Prompt builds the initial prompt of a clip with the built-in vocabulary of the language.
func Prompt(label, language string, callsigns []string) string {
	return PromptWith(label, language, callsigns, nil)
}

// PromptWith builds the initial prompt of a clip: the channel's name, the callsigns of the aircraft that were
// near (most likely first), the language's header and the vocabulary groups (the operator's, or the built-in ones
// when there are none), each one a sentence, cut to stay under ~200 tokens. Callsigns go first after the label
// because the end of a long vocabulary would cut them otherwise; the group that does not fit is cut at a word.
func PromptWith(label, language string, callsigns, groups []string) string {
	key := langKey(language)
	var vocab []string
	for _, g := range groups {
		if g = cleanGroup(g); g != "" {
			vocab = append(vocab, g)
		}
	}
	if len(vocab) == 0 {
		vocab = defaultGroups[key]
	}
	var b strings.Builder
	if l := clean(label); l != "" {
		if len(l) > 60 {
			l = strings.TrimSpace(l[:60])
		}
		b.WriteString(l)
		b.WriteString(". ")
	}
	seen := map[string]bool{}
	var calls []string
	for _, c := range callsigns {
		c = strings.ToUpper(clean(c))
		if c == "" || seen[c] || len(c) > 10 {
			continue
		}
		seen[c] = true
		calls = append(calls, c)
	}
	if len(calls) > 0 {
		b.WriteString("Aircraft: ")
		for i, c := range calls {
			if b.Len()+len(c)+2 > maxPromptChars/2 {
				break
			}
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(c)
		}
		b.WriteString(". ")
	}
	b.WriteString(header[key])
	for _, g := range vocab {
		rest := maxPromptChars - b.Len() - 2 // the space before the group and the full stop after it
		if rest < 8 {
			break
		}
		cut := false
		if len(g) > rest {
			g = g[:rest]
			if i := strings.LastIndexAny(g, ", "); i > 0 {
				g = g[:i]
			}
			g = strings.TrimRight(g, ", ")
			cut = true
		}
		b.WriteString(" ")
		b.WriteString(g)
		b.WriteString(".")
		if cut {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// cleanGroup is clean that also keeps the commas of a vocabulary group.
func cleanGroup(s string) string {
	parts := strings.Split(s, ",")
	for i, p := range parts {
		parts[i] = clean(p)
	}
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, ", ")
}

// clean keeps letters, digits, spaces and a few separators of a label or callsign.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == ' ', r == '-', r == '/':
			return r
		case unicode.IsSpace(r):
			return ' '
		}
		return -1
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
