/* Airband UI: live listening in the browser: the client mixer.
 *
 * One or several channels are heard at once, with no recording and no Icecast: the page opens ws/audio, subscribes to the
 * listened channel ids ({"sub":[...]}), and plays what comes back through the audio core (audio-worklet.js: ADPCM decoder,
 * resampler, balance, solo, priority ducking). On a browser without AudioWorklet (a page served over plain http) the same
 * core runs on the main thread behind a ScriptProcessor (also when the worklet fails to load).
 *
 *   AB.mixer.toggle(id) / setListening(id, on)   start or stop hearing a channel (the first call must come from a click:
 *                                                browsers only start audio after a user gesture)
 *   AB.mixer.listening(id)  AB.mixer.ids()       who is being heard
 *   AB.mixer.stopAll()                           the "Mute all" button
 *   AB.mixer.setVolume(id, 0..100) / volume(id)  default 70
 *   AB.mixer.setSolo(id, on) / solo(id)          solo is exclusive: it leaves only that channel listening
 *   AB.mixer.setPan(id, -1..1) / pan(id)         balance, default 0
 *   AB.mixer.setDucking(on) / ducking()          priority ducking on or off for this browser (Settings), remembered
 *   AB.mixer.setPriority(id, on)                 a priority channel ducks the others while it is heard (from the config)
 *   AB.mixer.onChange(fn)                        fn() after any change of the above or of the connection
 *   AB.mixer.state()                             "idle" | "connecting" | "live" | "error"
 *   AB.mixer.problem() / problemText()           why no sound can play: "" | "unsupported" | "blocked" | "failed" (and the text)
 *   AB.mixer.wake()                              un-mute a suspended audio context (from a tap)
 *
 * On a phone (and wherever Settings turns it on) the sound does not go through this page's audio core: the server mixes
 * the channels and bgaudio.js plays that as an ordinary audio file, which goes on with the screen off.
 *
 *   AB.mixer.setMany(ids)                        start hearing several channels at once (one tap)
 *   AB.mixer.setBackground(on) / background()    that way of playing, remembered in this browser
 *
 * volumeGain(v) maps the 0..100 slider to dB: 100 is 0 dB, every point below is 0.3 dB less, 0 is silence.
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var DEFAULT_VOL = 70;
  var PROBLEM_KEY = { unsupported: "audio.unsupported", blocked: "audio.blocked", failed: "audio.failed" };
  var DUCK_DB = 12; // config.DefaultDuckDB: what a server-side mixer does too

  function volumeGain(v) {
    v = Math.max(0, Math.min(100, +v || 0));
    return v <= 0 ? 0 : Math.pow(10, (v - 100) * 0.3 / 20);
  }

  var S = {
    ids: [], vol: {}, pan: {}, solo: {}, prio: {}, duck: AB.lsGet("ab-duck") !== "0",
    ctx: null, node: null, core: null, ready: null, post: null,
    ws: null, mapped: false, retry: 0, delay: 1000, fails: 0, state: "idle", hooks: [], saveT: 0, problem: "", chk: 0,
    bg: !!(AB.bgAudio && AB.bgAudio.enabled()), hidden: false
  };

  function emit() {
    for (var i = 0; i < S.hooks.length; i++) {
      try { S.hooks[i](); } catch (e) { /* a view's error must not stop the others */ }
    }
  }

  /* ----- remembered volumes / balances (per browser) ----- */
  function load() {
    try {
      var o = JSON.parse(AB.lsGet("ab-mix") || "{}");
      S.vol = o.vol || {};
      S.pan = o.pan || {};
    } catch (e) { S.vol = {}; S.pan = {}; }
  }
  function save() {
    if (S.saveT) return;
    S.saveT = g.setTimeout(function () {
      S.saveT = 0;
      AB.lsSet("ab-mix", JSON.stringify({ vol: S.vol, pan: S.pan }));
    }, 400);
  }

  /* ----- audio output ----- */
  function post(m, transfer) {
    if (S.post) S.post(m, transfer);
    else (S.pending = S.pending || []).push([m, transfer]);
  }
  // fail records why the audio cannot start (shown to the listener) and lets the next tap try again from scratch.
  function fail(code) {
    S.problem = code;
    S.state = "error";
    S.ready = null;
    if (S.ctx) { try { S.ctx.close(); } catch (e) { /* already closed */ } }
    if (S.el) { try { S.el.pause(); S.el.srcObject = null; } catch (e) { /* gone */ } }
    S.ctx = S.node = S.core = S.post = S.el = S.out = null;
    emit();
    return Promise.reject(new Error(code));
  }
  // a Web Audio context starts muted until a user gesture and, on iOS, until something has been played in that gesture
  function unlock(ctx) {
    try {
      var src = ctx.createBufferSource();
      src.buffer = ctx.createBuffer(1, 1, 22050);
      src.connect(ctx.destination);
      src.start(0);
    } catch (e) { /* the real nodes follow */ }
  }
  // wake resumes a muted context; it must run inside a tap or a click (browsers refuse it elsewhere)
  function wake() {
    var c = S.ctx;
    if (!c || (c.state !== "suspended" && c.state !== "interrupted")) return;
    try {
      var r = c.resume();
      if (r && r.then) r.then(null, function () { /* still blocked: the check below says so */ });
    } catch (e) { /* closed context */ }
  }
  function checkRunning() {
    if (!S.ids.length || !S.ctx) return;
    var blocked = S.ctx.state !== "running";
    if (blocked !== (S.problem === "blocked")) { S.problem = blocked ? "blocked" : ""; emit(); }
  }
  // outputOf is where the mixer's node plays. On a browser that can (an http page too: nothing here needs a secure
  // context) the sound goes through a hidden <audio> element fed by a MediaStream: the browser then treats the page as
  // media, so the sound goes on with the screen off or the browser in the background, and the Media Session below
  // puts a player with play/pause in the notification bar. Without that support, or when the element is not allowed to
  // play, the node plays straight to the context's output like before.
  function outputOf(ctx) {
    try {
      if (!ctx.createMediaStreamDestination || !g.Audio || S.noMedia) return ctx.destination;
      var dest = ctx.createMediaStreamDestination();
      var el = new g.Audio();
      el.srcObject = dest.stream;
      el.setAttribute("playsinline", "");
      var p = el.play();
      if (p && p.then) p.then(null, function () { directOutput(); }); // not allowed to play: back to the plain output
      S.el = el;
      S.out = dest;
      mediaSession(ctx, el);
      return dest;
    } catch (e) { S.noMedia = true; return ctx.destination; }
  }
  // directOutput moves the mixer from the media element to the context's own output (the element could not play)
  function directOutput() {
    S.noMedia = true;
    try {
      if (S.node && S.ctx) { S.node.disconnect(); S.node.connect(S.ctx.destination); }
      if (S.el) { S.el.pause(); S.el.srcObject = null; }
    } catch (e) { /* the next start builds it again */ }
    S.el = S.out = null;
  }
  // mediaSession names the playback in the notification bar and gives it play and pause
  function mediaSession(ctx, el) {
    var ms = g.navigator && g.navigator.mediaSession;
    if (!ms) return;
    try {
      if (g.MediaMetadata) ms.metadata = new g.MediaMetadata({ title: "Airband", artist: AB.t("mixer.media_artist") });
      ms.playbackState = "playing";
      ms.setActionHandler("play", function () { try { ctx.resume(); el.play(); ms.playbackState = "playing"; } catch (e) { /* closed */ } });
      ms.setActionHandler("pause", function () { try { ctx.suspend(); el.pause(); ms.playbackState = "paused"; } catch (e) { /* closed */ } });
    } catch (e) { /* a browser with a partial Media Session */ }
  }
  // viaScriptProcessor: the same core on the main thread. A page served over plain http (an address like
  // http://192.168.x.x:2280) is not a secure context, so the browser has no AudioWorklet there.
  function viaScriptProcessor(ctx, attach) {
    var core = new g.ABAudioCore.Core(ctx.sampleRate);
    var sp = ctx.createScriptProcessor(2048, 0, 2);
    sp.onaudioprocess = function (e) { core.process(e.outputBuffer.getChannelData(0), e.outputBuffer.getChannelData(1)); };
    sp.connect(outputOf(ctx));
    S.node = sp;
    S.core = core;
    attach(function (m) { core.handle(m); });
  }
  function startAudio() {
    if (S.ready) return S.ready;
    var Ctx = g.AudioContext || g.webkitAudioContext;
    if (!Ctx || !g.ABAudioCore) return fail("unsupported");
    var ctx;
    try { ctx = new Ctx({ latencyHint: "interactive" }); } catch (e) {
      try { ctx = new Ctx(); } catch (e2) { return fail("failed"); }
    }
    S.ctx = ctx;
    S.problem = "";
    ctx.onstatechange = function () { checkRunning(); };
    unlock(ctx);
    var attach = function (post) {
      S.post = post;
      (S.pending || []).forEach(function (p) { post(p[0], p[1]); });
      S.pending = [];
      pushSettings();
    };
    try {
      if (ctx.audioWorklet && g.AudioWorkletNode) {
        S.ready = ctx.audioWorklet.addModule(AB.dir + "js/audio-worklet.js").then(function () {
          var node = new g.AudioWorkletNode(ctx, "ab-mixer", { numberOfInputs: 0, numberOfOutputs: 1, outputChannelCount: [2] });
          node.connect(outputOf(ctx));
          S.node = node;
          attach(function (m, tr) { node.port.postMessage(m, tr || []); });
        }).then(null, function () { viaScriptProcessor(ctx, attach); }); // the worklet could not load: main-thread core
      } else {
        viaScriptProcessor(ctx, attach);
        S.ready = Promise.resolve();
      }
    } catch (e) { return fail("unsupported"); }
    S.ready = S.ready.then(null, function (e) { return fail("failed"); });
    S.ready.then(null, function () { /* handled in fail() */ });
    return S.ready;
  }

  function effectiveGain(id) {
    var anySolo = false, k;
    for (k in S.solo) if (S.solo[k] && S.ids.indexOf(k) >= 0) anySolo = true;
    if (anySolo && !S.solo[id]) return 0;
    return volumeGain(S.vol[id] != null ? S.vol[id] : DEFAULT_VOL);
  }
  function pushSettings() {
    if (S.bg) {
      AB.bgAudio.sync({ duck: S.duck ? DUCK_DB : 0, sub: S.ids.map(function (id) {
        return { id: id, gain: effectiveGain(id), pan: S.pan[id] || 0, prio: !!S.prio[id] };
      }) });
      return;
    }
    S.ids.forEach(function (id) {
      post({ t: "set", id: id, gain: effectiveGain(id), pan: S.pan[id] || 0, prio: !!S.prio[id] });
    });
    post({ t: "duck", db: S.duck ? DUCK_DB : 0 });
  }

  /* ----- the audio socket ----- */
  function closeSocket() {
    if (S.retry) g.clearTimeout(S.retry);
    S.retry = 0;
    if (S.ws) {
      var w = S.ws;
      S.ws = null;
      w.onopen = w.onmessage = w.onclose = w.onerror = null;
      try { w.close(); } catch (e) { /* already closed */ }
    }
    S.mapped = false;
  }
  function sendSub() {
    if (S.ws && S.ws.readyState === 1) S.ws.send(JSON.stringify({ sub: S.ids }));
  }
  function connect() {
    S.retry = 0;
    if (S.bg || S.ws || !S.ids.length) return;
    S.state = "connecting";
    var w = new g.WebSocket(AB.api.wsUrl("ws/audio"));
    w.binaryType = "arraybuffer";
    S.ws = w;
    var opened = false;
    w.onopen = function () { opened = true; S.delay = 1000; S.fails = 0; sendSub(); };
    w.onmessage = function (e) {
      if (typeof e.data === "string") {
        var r;
        try { r = JSON.parse(e.data); } catch (x) { return; }
        if (r && r.t === "sub") {
          post({ t: "map", ch: r.ch || {} });
          S.state = "live";
          if (r.unknown && r.unknown.length) { // channels deleted meanwhile
            r.unknown.forEach(function (id) { drop(id); });
          }
          emit();
        }
        return;
      }
      post({ t: "frame", buf: e.data }, [e.data]);
    };
    w.onclose = function () {
      S.ws = null;
      S.mapped = false;
      if (!opened) S.fails++;
      S.state = S.ids.length ? (S.fails >= 3 ? "error" : "connecting") : "idle";
      emit();
      if (S.ids.length && !S.retry) {
        S.retry = g.setTimeout(connect, S.delay);
        S.delay = Math.min(S.delay * 2, 10000);
      }
    };
    w.onerror = function () { /* onclose follows */ };
  }

  /* ----- public API ----- */
  function drop(id) {
    var i = S.ids.indexOf(id);
    if (i < 0) return;
    S.ids.splice(i, 1);
    post({ t: "drop", id: id });
  }
  // add puts a channel in the listened set; false when it is full
  function add(id) {
    if (S.ids.length >= 16) return false; // the server follows 16 channels at most
    for (var other in S.solo) if (other !== id) delete S.solo[other]; // asking for another channel ends the solo
    S.ids.push(id);
    return true;
  }
  // startOutput gets the Web Audio path going; it runs inside the tap that asked for sound
  function startOutput() {
    startAudio().then(wake, function () { /* the reason is in problem() */ });
    wake(); // inside the tap: a context made by an earlier tap may be muted again (phone locked, tab in the background)
    if (S.chk) g.clearTimeout(S.chk);
    S.chk = g.setTimeout(function () { S.chk = 0; checkRunning(); }, 1200);
  }
  // apply brings the sound and the socket in line with the listened set
  function apply() {
    if (!S.ids.length) {
      if (S.ws) sendSub();
      closeSocket();
      S.state = "idle";
      S.problem = "";
    } else if (S.bg) {
      if (S.state === "idle") S.state = "connecting";
    } else if (S.ws) sendSub();
    else if (!S.retry) connect();
    pushSettings();
    emit();
  }
  function setListening(id, on) {
    var has = S.ids.indexOf(id) >= 0;
    if (on === has) return;
    if (on) {
      if (!add(id)) return;
      if (!S.bg) {
        startOutput();
        post({ t: "set", id: id, gain: effectiveGain(id), pan: S.pan[id] || 0, prio: !!S.prio[id] });
      }
    } else {
      delete S.solo[id];
      drop(id);
    }
    apply();
  }
  function setMany(ids) {
    var n = 0;
    ids.forEach(function (id) { if (S.ids.indexOf(id) < 0 && add(id)) n++; });
    if (!n) return;
    if (!S.bg) startOutput();
    apply();
  }
  // setSolo(id, true) is exclusive: this channel is heard (listening is switched on) and nothing else is, so every other
  // solo and every other listening choice is dropped. Switching it off keeps the channel playing.
  function setSolo(id, on) {
    if (!on) { delete S.solo[id]; pushSettings(); emit(); return; }
    S.solo = {};
    S.solo[id] = true;
    S.ids.slice().forEach(function (other) { if (other !== id) drop(other); });
    if (S.ids.indexOf(id) < 0) { setListening(id, true); return; }
    if (S.ws) sendSub();
    pushSettings();
    emit();
  }
  function stopAll() {
    S.solo = {};
    S.ids.slice().forEach(function (id) { drop(id); });
    closeSocket();
    S.state = "idle";
    S.problem = "";
    post({ t: "clear" });
    if (S.bg) pushSettings();
    emit();
  }

  /* ----- the two ways of playing ----- */
  function teardown() {
    closeSocket();
    if (S.ctx) { try { S.ctx.onstatechange = null; S.ctx.close(); } catch (e) { /* already closed */ } }
    if (S.el) { try { S.el.pause(); S.el.srcObject = null; } catch (e) { /* gone */ } }
    S.ctx = S.node = S.core = S.post = S.el = S.out = S.ready = null;
    S.pending = [];
  }
  // back on screen: a phone may have stopped the audio context, its element or the socket without telling the page, so
  // a stopped output is built again and the socket is always opened anew
  function resumeFromHidden() {
    if (S.bg || !S.ids.length) return;
    if (!S.ctx || S.ctx.state !== "running" || (S.el && S.el.paused)) {
      teardown();
      startOutput();
    } else closeSocket();
    apply();
  }
  function setBackground(on) {
    on = !!on;
    if (!AB.bgAudio) return;
    AB.bgAudio.setEnabled(on);
    if (on === S.bg) return;
    var ids = S.ids.slice(), solo = S.solo;
    stopAll();
    teardown();
    S.bg = on;
    S.solo = solo;
    if (ids.length) {
      S.ids = ids;
      if (!on) startOutput();
      apply();
    }
  }
  if (AB.bgAudio) AB.bgAudio.on({
    state: function (st, problem) {
      if (!S.bg || !S.ids.length) return;
      S.state = st;
      S.problem = problem;
      emit();
    },
    // this browser cannot play the stream: the page's own audio core takes over (not remembered)
    fail: function () {
      if (!S.bg) return;
      S.bg = false;
      S.problem = "";
      if (S.ids.length) { startOutput(); apply(); }
    }
  });

  AB.mixer = {
    volumeGain: volumeGain,
    setListening: setListening,
    setMany: setMany,
    setBackground: setBackground,
    background: function () { return S.bg; },
    toggle: function (id) { setListening(id, S.ids.indexOf(id) < 0); },
    listening: function (id) { return S.ids.indexOf(id) >= 0; },
    ids: function () { return S.ids.slice(); },
    stopAll: stopAll,
    setVolume: function (id, v) { S.vol[id] = Math.max(0, Math.min(100, Math.round(+v || 0))); save(); pushSettings(); emit(); },
    volume: function (id) { return S.vol[id] != null ? S.vol[id] : DEFAULT_VOL; },
    setSolo: setSolo,
    solo: function (id) { return !!S.solo[id]; },
    setPan: function (id, p) { S.pan[id] = Math.max(-1, Math.min(1, +p || 0)); save(); pushSettings(); emit(); },
    pan: function (id) { return S.pan[id] || 0; },
    // priority ducking in this browser (Settings > Audio in the browser), on by default, remembered in ab-duck
    setDucking: function (on) { S.duck = !!on; AB.lsSet("ab-duck", S.duck ? "1" : "0"); pushSettings(); },
    ducking: function () { return S.duck; },
    setPriority: function (id, on) {
      on = !!on;
      if (!!S.prio[id] === on) return;
      S.prio[id] = on;
      if (S.ids.indexOf(id) >= 0) pushSettings();
    },
    onChange: function (fn) { S.hooks.push(fn); },
    state: function () { return S.state; },
    // problem: why the sound cannot play: "" (nothing wrong), "unsupported" (no Web Audio), "blocked" (the browser keeps the
    // audio muted: tap again) or "failed" (the audio could not be set up)
    problem: function () { return S.problem; },
    problemText: function () { return S.problem ? AB.t(PROBLEM_KEY[S.problem] || "audio.failed") : ""; },
    wake: function () { if (S.bg) AB.bgAudio.wake(); else wake(); },
    // forget a deleted channel
    forget: function (id) { drop(id); delete S.solo[id]; apply(); }
  };

  load();
  // any tap on the page may be the one the browser needs to un-mute the audio (iOS mutes it again after a call or a lock)
  d.addEventListener("pointerdown", function () { if (S.ids.length) AB.mixer.wake(); }, true);
  d.addEventListener("visibilitychange", function () {
    if (d.hidden) { S.hidden = true; return; }
    if (S.hidden) { S.hidden = false; resumeFromHidden(); }
  });
  // the session ended (login screen): stop the audio and the socket
  d.addEventListener("ab:session", function () { if (S.ids.length || S.ws) stopAll(); });
})(window);
