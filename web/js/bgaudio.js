/* Airband UI: background playback: the sound as an ordinary endless audio file.
 *
 * A phone stops a page's own audio (Web Audio, sockets, timers) when the browser leaves the screen, but keeps playing a
 * media element that loads a file. GET live/stream is that file: the receiver mixes the listened channels (silence
 * included) and this component keeps one <audio> element on it, changing what it plays with POST live/stream/{sid}, so
 * the sound never restarts for a volume or a channel. It reconnects by itself, and the notification bar gets play/pause.
 *
 *   AB.bgAudio.enabled() / setEnabled(on)   this browser's choice (ab-bg); on by default with a touch screen
 *   AB.bgAudio.sync(spec)                   spec = {duck, sub:[{id, gain, pan, prio}]}; an empty sub stops. The first call
 *                                           must come from a tap (browsers only start audio after a user gesture)
 *   AB.bgAudio.wake()                       start again what the browser or a pause stopped (from a tap)
 *   AB.bgAudio.on({state(st, problem), fail()})   fail(): this browser cannot play the stream
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var STUCK_MS = 15000; // no progress for this long while it should play: open it again

  var S = { el: null, spec: null, sid: "", hooks: {}, paused: false, played: false, fails: 0, retry: 0, send: 0, tries: 0,
    watch: 0, at: -1, moved: 0, hiddenPause: false };

  function enabled() {
    if (!g.Audio) return false;
    var v = AB.lsGet("ab-bg");
    if (v === "1" || v === "0") return v === "1";
    return !!(g.matchMedia && g.matchMedia("(pointer: coarse)").matches);
  }
  function wanted() { return !!(S.spec && S.spec.sub.length); }
  function report(st, problem) { if (S.hooks.state) S.hooks.state(st, problem || ""); }
  function session(state) {
    var ms = g.navigator && g.navigator.mediaSession;
    if (!ms) return;
    try { ms.playbackState = state; } catch (e) { /* partial support */ }
  }

  function element() {
    if (S.el) return S.el;
    var el = new g.Audio();
    el.preload = "none";
    el.setAttribute("playsinline", "");
    el.addEventListener("playing", function () {
      S.played = true; S.fails = 0; S.paused = false;
      session("playing");
      report("live");
    });
    el.addEventListener("error", function () { if (wanted()) again(); });
    el.addEventListener("ended", function () { if (wanted()) again(); });
    // a pause this component did not ask for: headphones pulled, a call, the notification's button
    el.addEventListener("pause", function () {
      if (!wanted() || el.ended || el.error || !el.paused) return;
      S.paused = true;
      session("paused");
      report("error", "blocked");
    });
    // catch up, gently, when the browser has buffered too far behind the air
    el.addEventListener("timeupdate", function () {
      var b = el.buffered;
      if (!b || !b.length) return;
      var lag = b.end(b.length - 1) - el.currentTime;
      if (lag > 3) el.playbackRate = 1.06;
      else if (lag < 1.5) el.playbackRate = 1;
    });
    S.el = el;
    return el;
  }

  function mediaSession() {
    var ms = g.navigator && g.navigator.mediaSession;
    if (!ms) return;
    try {
      if (g.MediaMetadata) ms.metadata = new g.MediaMetadata({ title: "Airband", artist: AB.t("mixer.media_artist") });
      ms.setActionHandler("play", wake);
      ms.setActionHandler("pause", function () { if (S.el) S.el.pause(); });
    } catch (e) { /* partial support */ }
  }

  // open starts a new stream (always at the live edge)
  function open() {
    if (S.retry) g.clearTimeout(S.retry);
    S.retry = 0;
    var el = element();
    S.sid = "s" + Date.now().toString(36) + Math.random().toString(36).slice(2, 10);
    var ogg = el.canPlayType && el.canPlayType('audio/ogg; codecs="opus"') === "probably";
    S.paused = false; S.at = -1; S.moved = Date.now();
    el.src = AB.api.mediaUrl("live/stream?sid=" + S.sid + (ogg ? "&fmt=ogg" : "") + "&s=" + encodeURIComponent(JSON.stringify(S.spec)));
    report("connecting");
    var p = el.play();
    if (p && p.then) p.then(null, function (e) {
      if (!wanted() || !e || e.name !== "NotAllowedError") return; // other failures arrive as an "error" event
      S.paused = true;
      report("error", "blocked");
    });
    mediaSession();
    if (!S.watch) S.watch = g.setInterval(watchdog, 5000);
  }
  function again() {
    if (S.retry) return;
    S.fails++;
    if (!S.played && S.fails >= 3) { stop(); if (S.hooks.fail) S.hooks.fail(); return; }
    report(S.fails >= 3 ? "error" : "connecting");
    S.retry = g.setTimeout(function () { S.retry = 0; if (wanted()) open(); }, Math.min(1000 * Math.pow(2, S.fails - 1), 10000));
  }
  function watchdog() {
    if (!wanted() || S.paused || S.retry) return;
    var t = S.el.currentTime;
    if (t !== S.at) { S.at = t; S.moved = Date.now(); return; }
    if (Date.now() - S.moved > STUCK_MS) open();
  }
  function stop() {
    if (S.retry) g.clearTimeout(S.retry);
    if (S.send) g.clearTimeout(S.send);
    if (S.watch) g.clearInterval(S.watch);
    S.retry = S.send = S.watch = S.fails = S.tries = 0;
    S.sid = ""; S.paused = false;
    var el = S.el;
    if (!el) return;
    try { el.pause(); el.removeAttribute("src"); el.load(); } catch (e) { /* gone */ }
    session("none");
  }
  // update tells the running stream what to play; a stream the server does not know yet is tried again, then replaced
  function update() {
    S.send = 0;
    var sid = S.sid;
    if (!sid || !wanted()) return;
    AB.api.post("live/stream/" + sid, S.spec).then(function () { S.tries = 0; }, function (e) {
      if (sid !== S.sid || !e || e.status !== 404) return;
      if (++S.tries <= 5) later(400);
      else { S.tries = 0; if (!S.paused) open(); }
    });
  }
  function later(ms) { if (!S.send) S.send = g.setTimeout(update, ms); }

  function sync(spec) {
    var same = S.spec && JSON.stringify(S.spec) === JSON.stringify(spec);
    S.spec = spec;
    if (!wanted()) { stop(); return; }
    if (!S.sid) open();
    else if (!same) later(60);
  }
  function wake() {
    if (wanted() && (S.paused || !S.sid)) open();
  }

  // back on screen: whatever stopped meanwhile starts again
  d.addEventListener("visibilitychange", function () {
    if (d.hidden) { S.hiddenPause = S.paused; return; }
    if (wanted() && !S.hiddenPause && (S.paused || (S.el && (S.el.error || S.el.ended)))) open();
  });

  AB.bgAudio = {
    enabled: enabled,
    setEnabled: function (on) { AB.lsSet("ab-bg", on ? "1" : "0"); },
    sync: sync,
    wake: wake,
    on: function (h) { S.hooks = h; }
  };
})(window);
