package web

import (
	"io/fs"
	"strings"
	"testing"
)

// The Settings bar: a change only adds a step to the draft (nothing is written); Apply sends the document with
// ?persist=0, Save without it, Cancel after an Apply asks POST config/revert; a refused Apply keeps the draft.
const settingsBarScript = b5Stub + `
const comps = {}, listeners = {};
win.document.addEventListener = (k, f) => { listeners[k] = f; };
win.Alpine = { data: (n, f) => { comps[n] = f; } };
load("config.js", "settings.js");
listeners["alpine:init"]();
let doc = { audio: { stream_codec: "adpcm" }, channels: [], outputs: [], mixers: [], transcription: {}, watch: {} };
const puts = [], posts = [];
let fail = false;
AB.api = {
  get: p => Promise.resolve({ config: JSON.parse(JSON.stringify(doc)), unsaved: false }),
  put: (p, body) => { puts.push([p, body.listen_page || null, body.audio.stream_codec]);
    if (fail) return Promise.reject({ fields: [{ path: "listen_page.columns", msg: "bad" }] });
    return Promise.resolve({ config: body, unsaved: p.indexOf("persist=0") > 0 }); },
  post: p => { posts.push(p); return Promise.resolve({ config: doc, unsaved: false }); }
};
AB.channels = { reload: () => Promise.resolve(), cards: () => [], onChange() {} };
const c = comps.abSettings();
c.$store = { app: { i18n: 0 } };
const bars = [];
c.shell = { set: (d, a) => bars.push([d, a]), refresh() {} };
(async () => {
  c.show(JSON.parse(JSON.stringify(doc)));
  out.start = [c.lp.cols, c.lp.phone, c.dirty];
  c.lp = { cols: "2", phone: "list" };
  c.saveListen();
  c.codec = "pcm16"; c.saveCodec();
  out.draft = [c.draft.length, puts.length, bars[bars.length - 1]];
  fail = true;
  await c.commit(false);
  out.refused = [c.draft.length, !!c.err, bars[bars.length - 1]];
  fail = false;
  await c.commit(false);
  out.applied = [puts[puts.length - 1], c.draft.length, c.applied, bars[bars.length - 1]];
  await c.cancel();
  out.cancel = [posts, c.applied, c.draft.length, bars[bars.length - 1]];
  c.codec = "pcm16"; c.saveCodec();
  await c.commit(true);
  out.saved = [puts[puts.length - 1], c.applied, bars[bars.length - 1]];
  const S = AB.settings, d2 = { listen_page: { columns: 3 } };
  S.applyListen(d2, { cols: "0", phone: "cards" });
  out.defaults = d2;
  out.order = S.runDraft({ n: 0 }, [x => { x.n = 1; }, x => { x.n = 2; }]).n;
  console.log(JSON.stringify(out));
})();
`

func TestSettingsBarDraftApplySaveCancel(t *testing.T) {
	got := runNode(t, settingsBarScript)
	expect(t, got, map[string]any{
		"start":    []any{"0", "cards", false},
		"draft":    []any{float64(2), float64(0), []any{true, false}},
		"refused":  []any{float64(2), true, []any{true, false}},
		"applied":  []any{[]any{"config?persist=0", map[string]any{"columns": float64(2), "phone": "list"}, "pcm16"}, float64(0), true, []any{false, true}},
		"cancel":   []any{[]any{"config/revert"}, false, float64(0), []any{false, false}},
		"saved":    []any{[]any{"config", nil, "pcm16"}, false, []any{false, false}},
		"defaults": map[string]any{},
		"order":    float64(2),
	})
}

// The phone's compact list (layout B) opens one channel in the bottom sheet and closes it again.
const sheetScript = b5Stub + `
const comps = {}, listeners = {};
win.document.addEventListener = (k, f) => { listeners[k] = f; };
win.Alpine = { data: (n, f) => { comps[n] = f; } };
load("scanner.js");
listeners["alpine:init"]();
const s = comps.abScanner();
s.items = [{ id: "twr", name: "Tower" }, { id: "app", name: "Approach" }];
out.none = s.sheetCh;
s.openSheet(s.items[1]);
out.open = s.sheetCh && s.sheetCh.name;
s.closeSheet();
out.closed = s.sheetCh;
console.log(JSON.stringify(out));
`

func TestPhoneListOpensTheBottomSheet(t *testing.T) {
	got := runNode(t, sheetScript)
	expect(t, got, map[string]any{"none": nil, "open": "Approach", "closed": nil})
}

// The Listen page: channel cards in a container-query box (3 / 2 / 1 columns, 2 or 3 forced by Settings), the phone
// layouts A (cards) and B (list + sheet), and Settings as panels with the shell's frame and a Data and danger zone.
func TestListenColumnsPhoneLayoutsAndSettingsPanels(t *testing.T) {
	b, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	c, err := fs.ReadFile(assets, "css/airband.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(c)
	for _, want := range []string{`'ph-list': $store.app.phoneList`, `'cols-2': $store.app.listenCols === 2`, `class="clist"`, `class="sheet"`,
		`x-ref="shell"`, `class="set-content"`, `data-sec="listen"`, `data-sec="data"`, `data-reset-fam="totals"`, `data-reset-fam="all"`,
		`id="lpPhone"`, `id="lpCols"`, `js/setshell.js`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	for _, want := range []string{".listen-cards{container:listen / inline-size}", "@container listen (max-width:980px)", "@container listen (max-width:520px)",
		"#p-listen.ph-list .listen-cards{display:none}", ".grid-ch.cols-3"} {
		if !strings.Contains(css, want) {
			t.Errorf("airband.css lacks %s", want)
		}
	}
	// the counter dialog lives outside the tabs, so Settings can open it
	if i, j := strings.Index(html, `id="cntDlg"`), strings.Index(html, "</main>"); i < j {
		t.Error("the counter reset dialog is still inside a tab")
	}
	if i := strings.Index(html, `id="p-settings"`); i < 0 || strings.Contains(html[i:], `<div class="dev">`) {
		t.Error("Settings still uses the loose grid of cards")
	}
}
