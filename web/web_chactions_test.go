package web

import (
	"io/fs"
	"strings"
	"testing"
)

// The bin of a channel never deletes by itself: the dialog names the channel and only its "Delete" answer calls the
// API; Cancel (or a closed dialog) changes nothing. The pencil opens the channel's form.
const chActionsScript = b5Stub + `
win.setTimeout = () => 0; win.clearTimeout = () => {};
load("freq.js", "channels.js");
let asked = null, answer = "", dels = [], shown = [];
AB.ask = o => { asked = o; return Promise.resolve(answer); };
AB.api = {
  get: p => Promise.resolve(p === "channels" ? { items: [{ id: "tower", label: "Tower", freq_hz: 118100000 }] } : { items: [] }),
  del: p => { dels.push(p); return Promise.resolve({}); }
};
AB.mixer = { forget() {} };
AB.app = { onTab() {}, onStatus() {}, show: t => shown.push(t) };
(async () => {
  const C = AB.channels;
  await C.reload();
  answer = "";
  out.cancel = [await C.askRemove("tower"), dels.length, !!C.get("tower")];
  out.named = [asked.title, asked.body, asked.danger, asked.yes];
  answer = "alt";
  out.other = [await C.askRemove("tower"), dels.length];
  out.unknown = [await C.askRemove("nope"), dels.length];
  answer = "yes";
  out.confirm = [await C.askRemove("tower"), dels];
  C.edit("tower");
  out.edit = [win.AB.channelDraft && win.AB.channelDraft.channel, shown];
  console.log(JSON.stringify(out));
})();
`

func TestChannelDeleteAsksAndCancelChangesNothing(t *testing.T) {
	got := runNode(t, chActionsScript)
	expect(t, got, map[string]any{
		"cancel":  []any{false, 0, true},
		"named":   []any{`ask.del_title{"name":"Tower"}`, `ask.del_text{"name":"Tower","mhz":"118,100"}`, true, "ask.delete"},
		"other":   []any{false, 0},
		"unknown": []any{false, 0},
		"confirm": []any{true, []any{"channels/tower"}},
		"edit":    []any{"tower", []any{"channels"}},
	})
}

// Every place a channel is listed carries the pencil and the bin: the cards, the phone tiles and the table rows.
func TestChannelListsHaveEditAndDeleteIcons(t *testing.T) {
	b, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	if n := strings.Count(html, `data-act="delete"`); n < 3 {
		t.Errorf("%d delete icons, want one on the cards, the phone tiles and the table", n)
	}
	if n := strings.Count(html, `data-act="edit"`); n < 3 {
		t.Errorf("%d edit icons, want one on the cards, the phone tiles and the table", n)
	}
	if strings.Contains(html, `@click="AB.channels.remove(`) {
		t.Error("a bin calls the API without the dialog")
	}
}
