package transcribe

// Preset is the ready-made lists of one language: the vocabulary the recogniser is told to expect and suggested alert
// words. The operator picks one in Settings and edits it freely.
type Preset struct {
	Language   string   `json:"language"`
	Vocabulary []string `json:"vocabulary"`
	Keywords   []string `json:"keywords"`
}

// presetOrder is the order Presets returns them in (the interface lists them like this).
var presetOrder = []string{"pt", "en", "es", "fr", "de", "it"}

// alertWords are the urgent words worth an alert beyond the built-in MAYDAY and PAN PAN (which every language uses).
var alertWords = map[string][]string{
	"en": {"emergency", "fuel emergency", "minimum fuel", "fire", "medical", "hijack"},
	"pt": {"emergência", "emergência de combustível", "combustível mínimo", "incêndio", "fogo", "médica", "sequestro"},
	"es": {"emergencia", "combustible mínimo", "fuego", "incendio", "médica", "secuestro"},
	"fr": {"urgence", "détresse", "carburant minimum", "feu", "incendie", "médical", "détournement"},
	"de": {"Notfall", "Treibstoff Minimum", "Feuer", "medizinisch", "Entführung"},
	"it": {"emergenza", "carburante minimo", "fuoco", "incendio", "medica", "dirottamento"},
}

// Presets returns the ready-made lists of every language (copies).
func Presets() []Preset {
	out := make([]Preset, 0, len(presetOrder))
	for _, l := range presetOrder {
		out = append(out, Preset{Language: l, Vocabulary: DefaultVocabulary(l), Keywords: append([]string(nil), alertWords[l]...)})
	}
	return out
}
