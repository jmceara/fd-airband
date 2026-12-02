package web

import (
	"strings"
	"testing"
)

// Nearby-airport suggestions: GET suggest becomes rows with the nearest airport's main frequencies checked (never one a
// channel already has), the checked rows become channels with the airport's position as their area (one per
// frequency, 8.33 kHz designators kept), and a typed position is parsed in both decimal styles.

const suggestScript = b5Stub + `
load("freq.js", "config.js", "channels.js", "suggest.js");
const S = AB.suggest;
const body = { located: true, from: "station", lat: -23.43, lon: -46.47, km: 50, date: "2026-12-02",
  default_groups: ["twr", "gnd", "del", "atis", "app", "info"],
  airports: [
    { ident: "SBGR", name: "Guarulhos", lat: -23.43127, lon: -46.46995, dist_km: 0.44, freqs: [
      { kind: "APP", group: "app", label: "SAO PAULO APP", mhz: "119.800", freq_hz: 119800000, spacing: "25k" },
      { kind: "OPS", group: "other", mhz: "122.500", freq_hz: 122500000, spacing: "25k" },
      { kind: "TWR", group: "twr", label: "GUARULHOS TWR", mhz: "132.750", freq_hz: 132750000, spacing: "25k", channel: "gru" },
      { kind: "A/D", group: "twr", mhz: "118.005", freq_hz: 118000000, spacing: "8.33k" },
      { kind: "TWR", group: "twr", mhz: "118.005", freq_hz: 118000000, spacing: "8.33k" } ] },
    { ident: "SBSP", name: "Congonhas", lat: -23.6261, lon: -46.6564, dist_km: 27.95, freqs: [
      { kind: "TWR", group: "twr", mhz: "127.150", freq_hz: 127150000, spacing: "25k" } ] } ] };
const v = S.view(body);
out.rows = v.airports.map(a => a.rows.map(r => [r.kind, r.on, r.mhzText, r.channel]));
out.dist = v.airports.map(a => a.dist);
out.count = v.count;
out.checked = S.checked(v).map(x => x.a.ident + " " + x.r.kind);
out.channels = S.channels(v, ["sbgr-app"]).map(c => [c.id, c.label, c.freq_hz, c.spacing, c.area]);
v.airports[1].rows[0].on = true;
out.withSecond = S.channels(v, []).map(c => c.id);
out.empty = [S.view(undefined).located, S.view({ located: false }).airports.length, S.channels(null, []).length];
out.pos = ["-23.4356, -46.4731", "-23,4356 -46,4731", "-23.4356 -46.4731", "-23,4356; -46,4731", "91, 0", "abc", "", "1, 2, 3"].map(S.parsePos);
console.log(JSON.stringify(out));
`

func TestSuggestRuntime(t *testing.T) {
	got := runNode(t, suggestScript)
	area := map[string]any{"lat": -23.43127, "lon": -46.46995}
	expect(t, got, map[string]any{
		"rows": []any{
			[]any{[]any{"APP", true, "119,800", ""}, []any{"OPS", false, "122,500", ""}, []any{"TWR", false, "132,750", "gru"},
				[]any{"A/D", true, "118,0000", ""}, []any{"TWR", true, "118,0000", ""}},
			[]any{[]any{"TWR", false, "127,150", ""}}},
		"dist":    []any{"0,4 km", "28 km"},
		"count":   3,
		"checked": []any{"SBGR APP", "SBGR A/D", "SBGR TWR"},
		"channels": []any{
			[]any{"sbgr-app-2", "SBGR APP", 119800000, "25k", area},
			[]any{"sbgr-a-d", "SBGR A/D", 118000000, "8.33k", area}},
		"withSecond": []any{"sbgr-app", "sbgr-a-d", "sbsp-twr"},
		"empty":      []any{false, 0, 0},
		"pos": []any{map[string]any{"lat": -23.4356, "lon": -46.4731}, map[string]any{"lat": -23.4356, "lon": -46.4731},
			map[string]any{"lat": -23.4356, "lon": -46.4731}, map[string]any{"lat": -23.4356, "lon": -46.4731}, nil, nil, nil, nil},
	})
}

func TestSuggestMarkup(t *testing.T) {
	files := readAll(t)
	html := files["index.html"]
	for _, want := range []string{`<script src="js/suggest.js" defer></script>`, `x-data="abSuggest"`, `@ab:suggest.window="show()"`,
		`id="suggBtn" @click="$dispatch('ab:suggest')"`, `data-i18n="wiz.s2_button">Suggest nearby airports</button>`,
		`x-model="r.on"`, `@click="add()"`, `@click="usePos()"`, `x-model="pos"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	if strings.Contains(html, `id="suggBtn" disabled`) || strings.Contains(html, `disabled data-i18n="wiz.s2_button"`) {
		t.Error("the suggestion buttons are still disabled")
	}
	if _, ok := files["js/suggest.js"]; !ok {
		t.Error("js/suggest.js is not embedded")
	}
}
