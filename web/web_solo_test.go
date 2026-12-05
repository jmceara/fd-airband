package web

import "testing"

// Solo is exclusive: one channel listening, every other solo and listening choice dropped.
const soloScript = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
const win = { AB: { lsGet: () => null, lsSet() {}, t: k => k, api: { wsUrl: u => u } },
  document: { addEventListener() {} }, setTimeout: () => 0, clearTimeout() {}, setInterval: () => 0,
  WebSocket: function () { this.readyState = 0; this.send = () => {}; this.close = () => {}; } };
win.window = win;
vm.createContext(win);
vm.runInContext(fs.readFileSync(path.join(root, "js", "mixer.js"), "utf8"), win);
const M = win.AB.mixer, out = {};
const state = () => [M.ids().join(","), ["a", "b", "c"].filter(M.solo).join(",")];
M.setListening("a", true);
M.setListening("b", true);
M.setSolo("c", true);
out.solo = state();
M.setSolo("a", true);
out.other = state();
M.setSolo("a", false);
out.off = state();
M.setSolo("a", true);
M.setListening("b", true);
out.listenOther = state();
M.setSolo("b", true);
M.setListening("b", false);
out.mute = state();
console.log(JSON.stringify(out));
`

func TestSoloIsExclusive(t *testing.T) {
	expect(t, runNode(t, soloScript), map[string]any{
		"solo":        []any{"c", "c"},
		"other":       []any{"a", "a"},
		"off":         []any{"a", ""},
		"listenOther": []any{"a,b", ""},
		"mute":        []any{"", ""},
	})
}
