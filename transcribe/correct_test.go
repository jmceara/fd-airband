package transcribe

import "testing"

func TestCorrect(t *testing.T) {
	calls := []string{"TAM4695", "GLO1749", "PRFVC"}
	cases := []struct {
		name, in, want string
		n              int
	}{
		// the code numbers of the official phraseology, as the recogniser wrote them on real clips
		{"commas", "TAM, quatro, meia, nove, cinco, reporte, passando nível, uno, três, zero.", "TAM, 4695, reporte, passando nível, 130.", 2},
		{"spaces", "TAM quatro meia nove cinco", "TAM 4695", 1},
		{"digits apart", "Gol 1 7 4 9 prossiga", "Gol 1749 prossiga", 1},
		{"level", "nível de voo uno quatro cinco", "nível de voo 145", 1},
		{"frequency", "chame na frequência uno três três decimal sete cinco", "chame na frequência 133.75", 1},
		{"hyphen", "San 4-5", "San 4-5", 0},
		// a lone word is a word
		{"lone um", "aguarde um minuto", "aguarde um minuto", 0},
		{"lone meia", "meia dúzia de milhas", "meia dúzia de milhas", 0},
		{"two words over a comma", "dois, três pistas", "dois, três pistas", 0},
		{"sentence break", "pista dois. Três aeronaves", "pista dois. Três aeronaves", 0},
		// the phonetic alphabet
		{"registration", "Papa Romeu Fox Victor Charlie, autorizado", "PR-FVC, autorizado", 1},
		{"two letters", "Alfa Bravo", "Alfa Bravo", 0},
		{"spelled word", "Sierra Delta Bravo Bravo", "SDBB", 1},
		// callsigns near the channel
		{"one digit off", "TAM 4195 reporte", "TAM 4695 reporte", 1},
		{"one digit off after words", "Tam, quatro, um, nove, cinco, reporte", "Tam, 4695, reporte", 2},
		{"exact", "Gol 1749 prossiga", "Gol 1749 prossiga", 0},
		{"two digits off", "TAM 4105 reporte", "TAM 4105 reporte", 0},
		{"other airline", "Azul 4195 reporte", "Azul 4195 reporte", 0},
		{"registration one letter off", "PR-FVD autorizado", "PR-FVC autorizado", 1},
		{"nothing to say", "", "", 0},
	}
	for _, c := range cases {
		got, n := Correct(c.in, calls)
		if got != c.want || n != c.n {
			t.Errorf("%s: %q -> %q (%d changes), want %q (%d)", c.name, c.in, got, n, c.want, c.n)
		}
	}
}

func TestCorrectNeverGuessesBetweenTwoAircraft(t *testing.T) {
	// 4195 is one digit from both 4695 and 4165: not a correction
	if got, _ := Correct("TAM 4195", []string{"TAM4695", "TAM4165"}); got != "TAM 4195" {
		t.Errorf("guessed: %q", got)
	}
	// no aircraft known: the numbers are still written as digits, no callsign is touched
	if got, _ := Correct("TAM quatro um nove cinco", nil); got != "TAM 4195" {
		t.Errorf("without aircraft: %q", got)
	}
}

func TestCorrectKeepsEverythingElse(t *testing.T) {
	in := "O Fox, as mensagens estão sendo sobremoduladas. Mantenha ainda o nível — ok?"
	if got, n := Correct(in, []string{"TAM4695"}); got != in || n != 0 {
		t.Errorf("%q (%d)", got, n)
	}
}
