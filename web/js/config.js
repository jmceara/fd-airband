/* Airband UI: read-modify-write of the whole configuration (GET config, PUT config), and the pure helpers the Devices,
 * Settings and wizard screens use to turn the document into form state and back.
 *
 * There is no route per setting: PUT config replaces the document (the server keeps the secrets an empty field leaves out and
 * the admin password hash). So every change is "read the current document, change one thing, write it back": a change made
 * somewhere else a second ago is not lost, only the field being edited is touched. A failed save answers with the server's
 * per-field messages.
 *
 *   AB.config.update(fn, o) GET config -> fn(cfg) (mutates; return false to skip the write) -> PUT config; resolves with the saved cfg.
 *                           o.persist === false applies the document without writing the file (PUT config?persist=0: the
 *                           settings page's Apply; a restart, AB.config.revert() or the next saving update ends it)
 *   AB.config.revert()      POST config/revert: back to the saved document (Cancel after Apply); resolves with it
 *   AB.config.unsaved()     true while the document in force was applied and not saved (the last answer's "unsaved")
 *   AB.config.get()         GET config; resolves with the document
 *   AB.config.message(err)  one line with the server's field messages (or the error text)
 *   AB.config.*             pure helpers (tested in web_test.go): recordings, emergency, watches, transcription, mixers, claim, remote URL
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});

  var EMERGENCY_HZ = 121500000;
  var REMOTE = { "rtl_tcp": "rtltcp", "spyserver": "spyserver", "soapy": "soapy", "sdrpp": "sdrpp" };

  var unsavedNow = false;
  // took: every answer of the config routes says whether the document in force is saved, and carries the Listen layout
  function took(r) {
    unsavedNow = !!r.unsaved;
    if (AB.app && AB.app.listenPage) AB.app.listenPage(r.config && r.config.listen_page);
    return r.config;
  }
  function get() {
    return AB.api.get("config").then(took);
  }
  function update(fn, o) {
    return get().then(function (c) {
      if (fn(c) === false) return c;
      return AB.api.put(o && o.persist === false ? "config?persist=0" : "config", c).then(took);
    });
  }
  function revert() { return AB.api.post("config/revert").then(took); }
  function message(e) {
    if (e && e.fields && e.fields.length) return e.fields.map(function (x) { return x.path + ": " + x.msg; }).join("; ");
    return (e && e.message) || "";
  }

  /* ---------- devices ---------- */
  // remoteDevice turns "rtl_tcp://host:1234" (also spyserver://, soapy://remote=host, sdrpp://) into the config entry;
  // null when the scheme is not one of them. used = ids already in the configuration.
  function remoteDevice(url, used) {
    var m = /^([a-z_]+):\/\/(.+)$/i.exec(String(url || "").trim());
    if (!m) return null;
    var drv = REMOTE[m[1].toLowerCase()];
    var rest = m[2].trim();
    if (!drv || !rest) return null;
    var host = rest.replace(/^remote=/i, "");
    var base = (drv + "-" + host).toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 28).replace(/-+$/, "") || drv;
    var id = base, n = 2;
    while (used && used.indexOf(id) >= 0) id = base + "-" + n++;
    return { id: id, driver: drv, url: String(url).trim(), enabled: true, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false };
  }

  // configId turns a driver id ("rtl-00000001", "soapy:driver=hackrf,serial=ab") into a valid,
  // unused config id (^[a-z0-9][a-z0-9_-]{0,31}$).
  function configId(det, used) {
    var base = String(det.id || det.driver || "sdr").toLowerCase().replace(/^soapy:/, "soapy-").replace(/(^|,)(driver|serial)=/g, "$1")
      .replace(/[^a-z0-9_-]+/g, "-").replace(/^[-_]+|-+$/g, "").slice(0, 28).replace(/-+$/, "") || "sdr";
    return uniqueId(base, used || []);
  }
  // claimDevice is the config entry for a detected unit the operator wants to use (bias-tee off by default).
  // used = ids already in the configuration. A SoapySDR unit keeps its driver id in url (that id cannot be a config id).
  function claimDevice(det, used) {
    var d = { id: configId(det, used), driver: det.driver, enabled: true, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false };
    if (det.serial) d.serial = det.serial;
    if (det.driver === "soapy" && det.id) d.url = det.id;
    return d;
  }

  // sameUnit: a detected unit is the one a configured device names (the engine's own rule: serial, then id, key or url).
  function sameUnit(cfg, det) {
    if (cfg.driver && det.driver && cfg.driver !== det.driver) return false;
    return (cfg.serial && det.serial === cfg.serial) || det.id === cfg.id || det.key === cfg.id || (cfg.url && det.id === cfg.url);
  }

  /* ---------- recordings (file outputs) ---------- */
  function fileOutputs(cfg) {
    return (cfg.outputs || []).filter(function (o) { return o.type === "file" && o.file; });
  }
  // recordings: the state of the "Recordings" card; has = false when no file output exists yet.
  function recordings(cfg) {
    var f = fileOutputs(cfg);
    if (!f.length) return { has: false, perTx: true, days: 7, gb: 2 };
    var o = f[0].file;
    return { has: true, perTx: !!o.per_transmission, days: o.max_age_days, gb: o.max_gb };
  }
  // applyRecordings writes the card's values to every file output.
  function applyRecordings(cfg, v) {
    fileOutputs(cfg).forEach(function (o) {
      o.file.per_transmission = !!v.perTx;
      o.file.max_age_days = Number(v.days);
      o.file.max_gb = Number(v.gb);
    });
  }
  // setRecorded puts a channel in (or takes it out of) the sources of the file outputs; with no file output the usual one is created.
  function setRecorded(cfg, id, on) {
    var f = fileOutputs(cfg);
    if (on) {
      if (!f.length) {
        cfg.outputs.push({ id: uniqueId("rec", cfg.outputs.map(function (o) { return o.id; })), label: AB.t("out.rec_label"), type: "file", enabled: true, sources: [id],
          file: { dir: "recordings", per_transmission: true, format: "wav", max_age_days: 7, max_gb: 2 } });
      } else if (!f.some(function (o) { return (o.sources || []).indexOf(id) >= 0; })) {
        f[0].sources = (f[0].sources || []).concat([id]);
      }
    } else {
      f.forEach(function (o) { o.sources = (o.sources || []).filter(function (s) { return s !== id; }); });
    }
  }
  function uniqueId(base, used) {
    var id = base, n = 2;
    while (used.indexOf(id) >= 0) id = base + "-" + n++;
    return id;
  }

  /* ---------- emergency watch ---------- */
  // emergency is the channel that keeps 121.500 MHz as a priority channel, or null.
  function emergencyChannel(cfg) {
    var l = cfg.channels || [];
    for (var i = 0; i < l.length; i++) if (l[i].freq_hz === EMERGENCY_HZ) return l[i];
    return null;
  }
  function emergencyOn(cfg) {
    var c = emergencyChannel(cfg);
    return !!(c && c.enabled !== false && c.priority);
  }
  // setEmergency: on = 121.500 MHz is a priority channel and always recorded; off = the channel stays but is switched off.
  function setEmergency(cfg, on, label) {
    var c = emergencyChannel(cfg);
    if (!c) {
      if (!on) return;
      c = { id: uniqueId("emg", cfg.channels.map(function (x) { return x.id; })), label: label, freq_hz: EMERGENCY_HZ, spacing: "25k", mode: "am",
        priority: true, enabled: true, squelch: { mode: "auto" } };
      cfg.channels.push(c);
    }
    c.enabled = !!on;
    if (on) { c.priority = true; setRecorded(cfg, c.id, true); }
  }

  /* ---------- automatic watches (watch.*) ---------- */
  // Every switch keeps its documented default when absent: emergency and aircraft on, IQ snippets off, radius 50 km;
  // discovery and RF health on, voice-activity detection off, an RF alarm on a 6 dB rise within 10 minutes.
  // Only a value that differs from the default is written.
  var RADII = [10, 25, 50, 100];
  var RISES = [3, 6, 10, 15];
  var MINUTES = [5, 10, 30, 60];
  var GUARDS = [121500000, 243000000];
  var VAD_MIN_MS = 240, VAD_SHORT_MS = 1500, VAD_MIN_MAX_S = 60; // config.DefaultVADMinVoiceMs, DefaultVADShortOpenMs and their limit
  function watchState(cfg) {
    var w = cfg.watch || {};
    return { emergency: w.emergency !== false, aircraft: w.aircraft !== false, radius: w.radius_km || 50, snippet: !!w.iq_snippet,
      discovery: w.discovery !== false, vad: !!w.vad, rf: w.rf_health !== false, rise: w.rf_health_rise_db || 6,
      minutes: w.rf_health_minutes || 10,
      // the least audio (s) that makes an opening a voice while the VAD is on; absent = the default, 0 = none
      vadMin: (w.vad_min_voice_ms != null ? w.vad_min_voice_ms : VAD_MIN_MS) / 1000,
      // the length (s) under which an opening is short and needs the stronger rhythm; absent = the default, 0 = rule off
      vadShort: (w.vad_short_open_ms != null ? w.vad_short_open_ms : VAD_SHORT_MS) / 1000 };
  }
  function applyWatch(cfg, v) {
    var w = cfg.watch || (cfg.watch = {});
    if (v.emergency === false) w.emergency = false; else delete w.emergency;
    if (v.aircraft === false) w.aircraft = false; else delete w.aircraft;
    var r = Number(v.radius);
    if (r > 0 && r !== 50) w.radius_km = r; else delete w.radius_km;
    if (v.snippet) w.iq_snippet = true; else delete w.iq_snippet;
    if (v.discovery === false) w.discovery = false; else delete w.discovery;
    if (v.vad) w.vad = true; else delete w.vad;
    var vm = Math.round(Number(v.vadMin) * 1000); // seconds typed, milliseconds kept; empty or bad = the default
    if (isFinite(vm) && v.vadMin !== "" && v.vadMin != null && vm >= 0 && vm <= VAD_MIN_MAX_S * 1000 && vm !== VAD_MIN_MS) w.vad_min_voice_ms = vm; else delete w.vad_min_voice_ms;
    var vs = Math.round(Number(v.vadShort) * 1000);
    if (isFinite(vs) && v.vadShort !== "" && v.vadShort != null && vs >= 0 && vs <= VAD_MIN_MAX_S * 1000 && vs !== VAD_SHORT_MS) w.vad_short_open_ms = vs; else delete w.vad_short_open_ms;
    if (v.rf === false) w.rf_health = false; else delete w.rf_health;
    var db = Number(v.rise), mn = Number(v.minutes);
    if (db > 0 && db !== 6) w.rf_health_rise_db = db; else delete w.rf_health_rise_db;
    if (mn > 0 && mn !== 10) w.rf_health_minutes = mn; else delete w.rf_health_minutes;
  }
  // isGuard: a frequency that is an emergency watch channel unless the channel says otherwise
  function isGuard(hz) { return GUARDS.indexOf(Number(hz)) >= 0; }

  /* ---------- transcription ---------- */
  // transcription: the card's state; scope "all" when no channel is listed.
  function transcription(cfg) {
    var t = cfg.transcription || {};
    var ch = t.channels || [];
    return { mode: t.mode || "off", model: t.model || "auto", language: t.language || "auto", url: t.url || "", scope: ch.length ? "some" : "all",
      channels: ch.slice(), kw: (t.keywords || []).join(", "), builtin: t.keywords_builtin !== false, vocab: (t.vocabulary || []).join("\n"), correct: t.correct !== false };
  }
  // parseKeywords turns the alert words the operator typed (separated by commas, semicolons or lines) into the list the
  // configuration keeps: trimmed, without repeats (any case), at most 50 words of 40 characters.
  function parseKeywords(text) {
    var seen = {}, out = [];
    String(text || "").split(/[,;\n]+/).forEach(function (w) {
      w = w.trim().slice(0, 40).trim();
      if (!w || seen[w.toLowerCase()] || out.length >= 50) return;
      seen[w.toLowerCase()] = true;
      out.push(w);
    });
    return out;
  }
  // parseVocabulary turns the recognition vocabulary the operator typed (one group per line; commas separate the words of
  // a group) into the list the configuration keeps: trimmed, in the order written, without repeats (any case), at most 20
  // groups of 300 characters.
  function parseVocabulary(text) {
    var seen = {}, out = [];
    String(text || "").split(/\n+/).forEach(function (w) {
      w = w.trim().slice(0, 300).trim();
      if (!w || seen[w.toLowerCase()] || out.length >= 20) return;
      seen[w.toLowerCase()] = true;
      out.push(w);
    });
    return out;
  }
  // serveState / applyServe: the "Share the dongle" card (cfg.serve): rtl_tcp and SpyServer addresses, the device, who may connect.
  function serveState(cfg) {
    var s = cfg.serve || {};
    return { rtl: s.rtl_tcp || "", spy: s.spyserver || "", device: s.device || "", allow: (s.allow || []).join("\n"), max: s.max_clients || 2 };
  }
  function applyServe(cfg, v) {
    var allow = String(v.allow || "").split(/[\s,;]+/).filter(function (x) { return x; });
    var s = { rtl_tcp: String(v.rtl || "").trim(), spyserver: String(v.spy || "").trim(), device: v.device || "", allow: allow, max_clients: Number(v.max) || 2 };
    if (!s.rtl_tcp && !s.spyserver) s = {};
    cfg.serve = s;
  }
  function applyTranscription(cfg, v) {
    var t = cfg.transcription;
    t.mode = v.mode;
    t.model = v.model || "auto";
    if (v.language) t.language = v.language;
    t.channels = v.scope === "some" ? v.channels.slice() : [];
    t.url = String(v.url || "").trim();
    if (v.kw !== undefined) {
      var kw = parseKeywords(v.kw);
      if (kw.length) t.keywords = kw; else delete t.keywords;
    }
    if (v.vocab !== undefined) {
      // the built-in list is not stored: the field shows it, and a list equal to it (or an empty one) means "use the built-in"
      var vo = parseVocabulary(v.vocab), df = (v.vocabDefault || []).join("|").toLowerCase();
      if (vo.length && vo.join("|").toLowerCase() !== df) t.vocabulary = vo; else delete t.vocabulary;
    }
    if (v.correct === false) t.correct = false; else if (v.correct !== undefined) delete t.correct;
    if (v.builtin === false) t.keywords_builtin = false; else if (v.builtin !== undefined) delete t.keywords_builtin;
  }

  /* ---------- mixers ---------- */
  // sliderOfGain / gainOfSlider: the mixer input volume as the 0..100 slider the cards use (100 = 0 dB, 0.3 dB per step);
  // the config keeps dB (-60..30).
  function sliderOfGain(db) { return Math.max(0, Math.min(100, Math.round(100 + (+db || 0) / 0.3))); }
  function gainOfSlider(v) { return Math.round((Math.max(0, Math.min(100, +v || 0)) - 100) * 0.3 * 10) / 10; }

  AB.config = {
    get: get, update: update, revert: revert, unsaved: function () { return unsavedNow; }, message: message,
    remoteDevice: remoteDevice, claimDevice: claimDevice, sameUnit: sameUnit,
    fileOutputs: fileOutputs, recordings: recordings, applyRecordings: applyRecordings, setRecorded: setRecorded,
    emergencyOn: emergencyOn, setEmergency: setEmergency, EMERGENCY_HZ: EMERGENCY_HZ,
    watchState: watchState, applyWatch: applyWatch, isGuard: isGuard, RADII: RADII, RISES: RISES, MINUTES: MINUTES,
    serveState: serveState, applyServe: applyServe,
    transcription: transcription, applyTranscription: applyTranscription, parseKeywords: parseKeywords, parseVocabulary: parseVocabulary,
    sliderOfGain: sliderOfGain, gainOfSlider: gainOfSlider, uniqueId: uniqueId
  };
})(window);
