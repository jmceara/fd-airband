package web

import (
	"strings"
	"testing"
)

// One band at a time: tabs for the bands of a scanning dongle; Follow moves to a band where somebody
// talks, never leaves a band whose channel is open, and never changes twice within FOLLOW_MIN_MS, so a busy scan
// cannot make the picture jump back and forth; choosing a tab turns Follow off.
func followScript() string {
	head := bandPanelsScript[:strings.Index(bandPanelsScript, "const A = 118000000")]
	return head + `
const out = {};
const step = () => { now += 16; SP.step(now); };
const A = 118000000, B = 124000000, C = 131000000;
win.AB.api.get = () => Promise.resolve({ items: [{ id: "a", freq_hz: A + 100000 }, { id: "b", freq_hz: B + 100000 }, { id: "c", freq_hz: C + 100000 }] });
const status = open => statusHook({ engine: { devices: [{ id: "d1", state: "running", mode: "scan" }],
  channels: ["a", "b", "c"].map(id => ({ id, device: "d1", open: open.indexOf(id) >= 0 })) } });
(async () => {
  status([]);
  await new Promise(r => setImmediate(r));
  SP.feed(buf(A, 30, 1)); SP.feed(buf(B, 30, 2)); SP.feed(buf(C, 30, 3));
  step();
  const tabs = () => els.bandTabs.children.filter(b => b.className === "band-tab").slice(-3); // the stub DOM keeps old children
  SP.select(SP.panels()[0].key); SP.setFollow(true); now += 20000; step();
  out.start = [SP.selected(), els.bandTabs.hidden, tabs().length, SP.follow()];

  // the dot is where the dongle is: one band at a time, the one of the newest frame, on the same buttons
  const dots = () => tabs().map(b => b.classList.contains("live"));
  const first = tabs()[0];
  SP.feed(buf(A, 30, 4)); step();
  out.onA = dots();
  SP.feed(buf(B, 30, 5)); step();
  out.onB = dots();
  out.sameButtons = tabs()[0] === first;
  now += 20000; step();
  out.silent = dots();

  // somebody talks on C: Follow goes there (the last change was 20 s ago)
  status(["c"]); step();
  out.toC = [SP.selected(), tabs()[2].classList.contains("talk"), tabs()[2].attrs["aria-selected"]];

  // C stops and B starts 2 s later: too soon (C talked 2 s ago), it stays on C; and C talking again keeps it there
  now += 2000; status(["b"]); step();
  out.tooSoon = SP.selected();
  status(["b", "c"]); now += 20000; step();
  out.staysWhileOpen = SP.selected();

  // C closes, B still talks, more than 10 s since the last change: one move to B, and no move back while B is open
  status(["b"]); step(); now += 11000; step();
  out.toB = SP.selected();
  status(["b", "a"]); now += 30000; step();
  out.noFlap = SP.selected();

  // choosing a tab turns Follow off; talk elsewhere no longer moves the picture
  tabs()[0].fire("click");
  status(["c"]); now += 60000; step();
  out.manual = [SP.selected(), SP.follow()];
  console.log(JSON.stringify(out));
})();
`
}

func TestFollowTalkDoesNotFlap(t *testing.T) {
	got := runNode(t, followScript())
	expect(t, got, map[string]any{
		"start":          []any{"118000/2048", false, 3, true},
		"onA":            []any{true, false, false},
		"onB":            []any{false, true, false},
		"sameButtons":    true,
		"silent":         []any{false, false, false},
		"toC":            []any{"131000/2048", true, "true"},
		"tooSoon":        "131000/2048",
		"staysWhileOpen": "131000/2048",
		"toB":            "124000/2048",
		"noFlap":         "124000/2048",
		"manual":         []any{"118000/2048", false},
	})
}

// TestLocalesHaveNoDuplicateKeys: a key written twice in a locale file silently replaces the first one (JSON keeps the
// last), which once relabelled the section tabs with the band tabs' name.
func TestLocalesHaveNoDuplicateKeys(t *testing.T) {
	files := readAll(t)
	for _, lang := range []string{"en", "pt", "es"} {
		seen := map[string]int{}
		for i, line := range strings.Split(files["locales/"+lang+".json"], "\n") {
			s := strings.TrimSpace(line)
			if !strings.HasPrefix(s, `"`) {
				continue
			}
			k := s[1 : 1+strings.Index(s[1:], `"`)]
			if prev, ok := seen[k]; ok {
				t.Errorf("%s.json: %q on lines %d and %d", lang, k, prev, i+1)
			}
			seen[k] = i + 1
		}
	}
}
