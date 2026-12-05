package web

import "testing"

// Background playback: one tap on "all channels" opens one audio element on live/stream; later changes go by POST, so the
// sound is not restarted; muting everything closes it; a browser that cannot play it falls back to the page's own audio.
const bgAudioScript = b9Stub + `
const log = { src: [], plays: 0, posts: [], handlers: {} };
class Aud {
  constructor() { log.el = this; this.paused = true; }
  setAttribute() {} removeAttribute() { this._src = ""; } load() {}
  addEventListener(n, f) { log.handlers[n] = f; }
  set src(v) { this._src = v; log.src.push(v); }
  play() { log.plays++; this.paused = false; return Promise.resolve(); }
  pause() { this.paused = true; }
}
const win = mkWin({ Audio: Aud, matchMedia: () => ({ matches: true }) });
win.AB.api.mediaUrl = p => "http://x/" + p;
win.AB.api.post = (p, b) => { log.posts.push([p, b.sub.map(x => x.id)]); return Promise.resolve(); };
run(win, "audio-worklet.js", "bgaudio.js", "mixer.js");
const M = win.AB.mixer;
out.on = M.background();
M.setMany(["a", "b"]);
out.opened = [log.src.length, log.plays, /live\/stream\?sid=/.test(log.src[0]), decodeURIComponent(log.src[0]).includes('"id":"b"')];
M.setListening("a", false);
win.timers.filter(x => x.ms === 60).forEach(x => x.fn());
out.updated = [log.src.length, log.posts.length, log.posts[0][1].join()];
M.stopAll();
out.stopped = [log.el.paused, log.el._src];
M.setListening("a", true);
for (let i = 0; i < 3; i++) { log.handlers.error(); win.timers.splice(0).forEach(x => { if (x.ms >= 1000 && x.ms <= 10000 && x.ms !== 1200) x.fn(); }); }
out.fallback = M.background();
console.log(JSON.stringify(out));
`

func TestBackgroundPlaybackUsesOneStream(t *testing.T) {
	got := runNode(t, bgAudioScript)
	expect(t, got, map[string]any{
		"on":       true,
		"opened":   []any{1, 1, true, true},
		"updated":  []any{1, 1, "b"},
		"stopped":  []any{true, ""},
		"fallback": false,
	})
}
