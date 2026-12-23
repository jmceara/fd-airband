/* Airband UI: the Settings tab, one panel per area (the plot kit's settings shell: navigation, search and the sticky
 * Cancel / Apply / Save bar): Listen page, Recordings, Audio in the browser, Waterfall, Alerts, Noise floor, Voice
 * transcription, Mixers, Copy to another machine, Data and danger zone.
 *
 * A changed setting is not written at once: each change adds a step to a draft (a function that edits the document), and
 * the bar says "Changed, not applied yet". Apply runs the draft on the current document and puts it in force without
 * writing the file (AB.config.update(fn, {persist: false})); Save does the same and writes it; Cancel drops the draft and,
 * after an Apply, goes back to the saved document (AB.config.revert()). Actions rather than settings act at once: the
 * mixers, the waterfall options, the file export/import, the counter resets and the two switches kept in this browser
 * (background audio, priority ducking). The tab reads GET config on entry and after every write, never on a timer.
 *
 *   Listen page  listen_page.{columns (0 = by width, 2, 3), phone ("cards" default, "list")}
 *   Recordings   the file outputs: one file per transmission, retention (days), maximum size (GB)  [Outputs tab: where each channel goes]
 *   Audio        audio.stream_codec (adpcm = economical, 32 kbit/s; pcm16 = high, local network) and, in this browser only, the
 *                priority ducking of the live mixer (ab-duck)
 *   Waterfall    two switches of this browser: channel bands over the waterfall (ab-wf-bands) and the level bar (ab-wf-level)
 *   Alerts       "Watch emergency 121.500 MHz" = a priority channel on 121.500 MHz that is always recorded (config: channels + outputs);
 *                in Advanced the switches of the automatic watches (watch.emergency, watch.aircraft + radius_km, watch.iq_snippet),
 *                each with its default (on, on + 50 km, off) left out of the file
 *   Transcription  transcription.{mode (local, remote, auto = by device), model, language, channels, url, keywords, keywords_builtin, vocabulary, correct} and the engine's state
 *                from GET status (transcription:
 *                off / idle / working / paused because reception needs the CPU / unavailable with the reason, counters, RTF)
 *   Mixers       the server-side mixers (mixers[]): input volume (gain_db), balance shown, "+ New mixer", delete
 *
 * Other planned controls have no field in airband.json yet and are not drawn: minimum transmission length, "Automatic"
 * quality, alert words, the transcription queue. MQTT/webhook alerts of the emergency watch belong to the host application.
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;

  var DAYS = [1, 7, 30];
  var GBS = [0.5, 2, 10];
  var MODELS = ["auto", "tiny", "base", "small"];
  var LANGS = ["auto", "pt", "en", "es", "fr", "de", "it"];

  // trState: the transcription line of Settings from GET status (absent = the host runs no engine)
  function trState(st) {
    if (!st || !st.mode || st.mode === "off") return null;
    var s = st.state, cls = s === "unavailable" || s === "paused" ? "warn" : "ok", key;
    var local = (st.engine || st.mode) === "local";
    if (s === "unavailable") key = local && !st.binary_found ? "set.tr_no_binary" : local && !st.model_found ? "set.tr_no_model" : "set.tr_unavailable";
    else if (s === "paused") key = st.reason === "cpu" ? "set.tr_paused_cpu" : "set.tr_paused_drops";
    else if (s === "working") key = "set.tr_working";
    else key = local ? "set.tr_idle" : "set.tr_idle_remote";
    var counts = AB.t("set.tr_counts", { done: st.done || 0, queue: st.queue || 0 });
    if (st.rtf) counts += " · " + AB.t("set.tr_rtf", { rtf: String(st.rtf).replace(".", ",") });
    return { cls: cls, text: AB.t(key, { model: st.model || "", error: st.last_error || "" }), counts: counts,
      suggest: st.mode === "local" && st.suggest === "remote", auto: st.mode === "auto" ? AB.t(local ? "set.tr_auto_local" : "set.tr_auto_remote") : "" };
  }
  var OUT_CHIP = { file: "set.chip_rec", icecast: "set.chip_icecast", soundcard: "set.chip_sound", udp: "set.chip_udp", pipe: "set.chip_pipe" };

  function num1(v) {
    var s = (Math.round(v * 10) / 10).toFixed(1);
    return AB.i18n && AB.i18n.lang && AB.i18n.lang() === "en" ? s : s.replace(".", ",");
  }
  function signed(v) { return (v < 0 ? "−" : v > 0 ? "+" : "") + num1(Math.abs(v)); }
  function gbLabel(gb) { return gb < 1 ? Math.round(gb * 1000) + " MB" : (gb === Math.round(gb) ? gb : num1(gb)) + " GB"; }
  function daysLabel(n) { return AB.t(n === 1 ? "set.days_one" : "set.days", { n: n }); }

  // options: the fixed choices plus the configured value when it is not one of them (a hand-edited file)
  function options(list, cur) {
    var l = list.slice();
    if (cur != null && l.indexOf(cur) < 0) { l.push(cur); l.sort(function (a, b) { return a - b; }); }
    return l;
  }

  // mixerViews: the cards' rows. names maps channel id to label.
  function mixerViews(cfg, names) {
    return (cfg.mixers || []).map(function (m) {
      var chips = [], seen = {};
      (cfg.outputs || []).forEach(function (o) {
        if (o.enabled === false || (o.sources || []).indexOf("mix:" + m.id) < 0 || seen[o.type]) return;
        seen[o.type] = true;
        chips.push({ k: o.type, text: AB.t(OUT_CHIP[o.type] || "set.chip_out"), adv: o.type !== "file" });
      });
      return {
        id: m.id, label: m.label || m.id, chips: chips,
        inputs: (m.inputs || []).map(function (i) {
          return { ch: i.ch, name: names[i.ch] || i.ch, vol: AB.config.sliderOfGain(i.gain_db), pan: i.pan || 0, panText: signed(i.pan || 0) };
        })
      };
    });
  }

  // newMixer is the config entry "+ New mixer" creates from the picked channels (balance centred, default ducking).
  function newMixer(name, picks, names, used) {
    var label = String(name || "").trim() || picks.map(function (id) { return names[id] || id; }).join(" + ");
    var base = label.toLowerCase().normalize("NFD").replace(/[̀-ͯ]/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 24).replace(/-+$/, "") || "mix";
    return { id: AB.config.uniqueId(base, used), label: label, inputs: picks.map(function (id) { return { ch: id, gain_db: 0, pan: 0 }; }) };
  }

  // dropMixer removes a mixer and the routes that named it (a route to a mixer that is gone would not validate).
  function dropMixer(cfg, id) {
    cfg.mixers = (cfg.mixers || []).filter(function (m) { return m.id !== id; });
    (cfg.outputs || []).forEach(function (o) { o.sources = (o.sources || []).filter(function (s) { return s !== "mix:" + id; }); });
  }

  // runDraft applies the steps of a draft to a document, in the order they were made (the last change of a setting wins).
  function runDraft(cfg, steps) { steps.forEach(function (fn) { fn(cfg); }); return cfg; }
  // listenPage / applyListen: the Listen page panel's state and its write-back (only what differs from the default is kept)
  function listenPage(cfg) {
    var lp = cfg.listen_page || {};
    return { cols: String(lp.columns === 2 || lp.columns === 3 ? lp.columns : 0), phone: lp.phone === "list" ? "list" : "cards" };
  }
  function applyListen(cfg, v) {
    var lp = {}, n = Number(v.cols);
    if (n === 2 || n === 3) lp.columns = n;
    if (v.phone === "list") lp.phone = "list";
    if (Object.keys(lp).length) cfg.listen_page = lp; else delete cfg.listen_page;
  }

  AB.settings = { mixerViews: mixerViews, newMixer: newMixer, dropMixer: dropMixer, options: options, gbLabel: gbLabel, signed: signed, DAYS: DAYS, GBS: GBS, MODELS: MODELS, LANGS: LANGS, trState: trState,
    runDraft: runDraft, listenPage: listenPage, applyListen: applyListen };

  d.addEventListener("alpine:init", function () {
    g.Alpine.data("abSettings", function () {
      return {
        cfg: null, loaded: false, err: "", msg: "", pending: 0, chain: null, draft: [], applied: false, shell: null, lp: { cols: "0", phone: "cards" },
        rec: { has: false, perTx: true, days: 7, gb: 2 }, days: DAYS, gbs: GBS,
        codec: "adpcm", duck: true, bg: false, emg: false, wfBands: false, wfLevel: false,
        watch: { emergency: true, aircraft: true, radius: 50, snippet: false, discovery: true, vad: false, vadMin: 0.24, vadShort: 1.5, rf: true, rise: 6, minutes: 10 },
        radii: AB.config.RADII, rises: AB.config.RISES, minutesList: AB.config.MINUTES, acSource: false,
        tr: { mode: "off", model: "auto", language: "auto", url: "", scope: "all", channels: [], kw: "", builtin: true, vocab: "", correct: true }, vocabDefault: [], presets: [], sv: { rtl: "", spy: "", device: "", allow: "", max: 2 }, vocabPreset: "", kwPreset: "", models: MODELS, langs: LANGS, trSt: null,
        mixers: [], chans: [], nm: { open: false, name: "", picks: [], err: "" }, delId: "",
        init: function () {
          var self = this;
          AB.app.onTab(function (name) { if (name === "settings") self.load(); });
          d.addEventListener("ab:config-changed", function () { self.load(); }); // a configuration imported from a file
          AB.channels.onChange(function () { self.syncChans(); });
          AB.app.onStatus(function (s) { self.acSource = !!(s && s.watch && s.watch.aircraft_source); self.trSt = trState(s && s.transcription);
            var vd = s && s.transcription && s.transcription.vocabulary_default;
            if (vd && vd.length) { self.vocabDefault = vd; if (!self.tr.vocab) self.tr.vocab = vd.join("\n"); } });
          AB.api.get("transcription/presets").then(function (b) { if (b && b.presets) self.presets = b.presets; }).catch(function () {});
          this.duck = AB.mixer.ducking();
          this.bg = AB.mixer.background();
          this.wfBands = AB.waterfall.bands();
          this.wfLevel = AB.waterfall.levelControl();
          this.$nextTick(function () {
            if (!AB.setshell || !self.$refs.shell) return;
            self.shell = AB.setshell.mount(self.$refs.shell, { key: "ab-set-sec",
              apply: function () { return self.commit(false); }, save: function () { return self.commit(true); }, cancel: function () { return self.cancel(); } });
            self.bar();
          });
          this.$watch("$store.app.i18n", function () { if (self.shell) { self.shell.refresh(); self.bar(); } });
        },
        get dirty() { return this.draft.length > 0; },
        bar: function () { if (this.shell) this.shell.set(this.dirty, this.applied); },
        syncChans: function () {
          var next = AB.channels.cards().map(function (c) { return { id: c.id, name: c.name }; });
          if (JSON.stringify(next) !== JSON.stringify(this.chans)) { this.chans = next; if (this.cfg) this.drawMixers(); }
        },
        // load redraws the form from the server, unless it holds changes not applied yet (they stay on screen)
        load: function () {
          var self = this;
          self.syncChans();
          if (self.shell) self.shell.refresh();
          return AB.config.get().then(function (cfg) {
            self.applied = AB.config.unsaved();
            if (self.dirty) { self.cfg = cfg; self.drawMixers(); } else self.show(cfg);
            self.loaded = true;
            self.bar();
          }, function () { /* offline: the pill says so */ });
        },
        names: function () { var n = {}; this.chans.forEach(function (c) { n[c.id] = c.name; }); return n; },
        // show copies the document into the form state (a card that was edited and not yet written keeps its edit: every control writes at once)
        show: function (cfg) {
          this.cfg = cfg;
          this.rec = AB.config.recordings(cfg);
          this.days = options(DAYS, this.rec.days);
          this.gbs = options(GBS, this.rec.gb);
          this.codec = cfg.audio.stream_codec;
          this.emg = AB.config.emergencyOn(cfg);
          this.watch = AB.config.watchState(cfg);
          this.radii = options(AB.config.RADII, this.watch.radius);
          this.rises = options(AB.config.RISES, this.watch.rise);
          this.minutesList = options(AB.config.MINUTES, this.watch.minutes);
          var t = AB.config.transcription(cfg);
          if (this.tr.scope === "some" && !t.channels.length) t.scope = "some"; // "Choose…" with nothing ticked yet stays open
          if (!t.vocab && this.vocabDefault.length) t.vocab = this.vocabDefault.join("\n"); // the field shows the built-in list until the operator writes his own
          this.tr = t;
          this.sv = AB.config.serveState(cfg);
          this.lp = listenPage(cfg);
          this.drawMixers();
        },
        drawMixers: function () { this.mixers = mixerViews(this.cfg, this.names()); },
        daysLabel: function (n) { void this.$store.app.i18n; return daysLabel(n); },
        gbLabel: gbLabel,
        // write adds a step to the draft: nothing reaches the receiver before Apply or Save
        write: function (fn) {
          this.err = ""; this.msg = "";
          this.draft.push(fn);
          this.bar();
        },
        // commit runs the draft on the current document: persist = Save (written), else Apply (in force until a restart)
        commit: function (persist) {
          var self = this, steps = self.draft.slice();
          self.err = ""; self.msg = "";
          return AB.config.update(function (cfg) { runDraft(cfg, steps); }, { persist: persist }).then(function (cfg) {
            self.draft.splice(0, steps.length);
            self.applied = AB.config.unsaved();
            if (!self.dirty) self.show(cfg);
            self.msg = AB.t(persist ? "set.saved" : "set.applied");
            self.bar();
            return AB.channels.reload();
          }, function (e) {
            self.err = AB.t("set.err", { msg: AB.config.message(e) });
            self.bar();
          });
        },
        // cancel drops the draft and goes back to the saved document (also after an Apply)
        cancel: function () {
          var self = this, was = self.applied;
          self.draft = []; self.err = ""; self.msg = "";
          return (was ? AB.config.revert() : AB.config.get()).then(function (cfg) {
            self.applied = AB.config.unsaved();
            self.show(cfg);
            self.msg = was ? AB.t("set.reverted") : "";
            self.bar();
            return AB.channels.reload();
          }, function (e) { self.err = AB.t("set.err", { msg: AB.config.message(e) }); self.bar(); });
        },
        // writeNow applies fn to the document at once and shows the result (the actions: mixers). Writes run one after the
        // other (a second change made while the first is on its way waits for it), and the form is redrawn from the server
        // only when the last one has finished.
        writeNow: function (fn, ok) {
          var self = this, run;
          self.err = ""; self.msg = "";
          self.pending++;
          run = function () {
            return AB.config.update(fn).then(function (cfg) {
              if (self.pending === 1 && !self.dirty) self.show(cfg);
              self.cfg = cfg;
              self.msg = AB.t(ok || "set.saved");
            }, function (e) {
              self.err = AB.t("set.err", { msg: AB.config.message(e) });
              return self.pending === 1 ? self.load() : null;
            }).then(function () {
              self.pending--;
              return AB.channels.reload();
            });
          };
          self.chain = (self.chain || Promise.resolve()).then(run);
          return self.chain;
        },
        saveListen: function () {
          var v = { cols: this.lp.cols, phone: this.lp.phone };
          this.write(function (cfg) { applyListen(cfg, v); });
        },
        resetCounters: function (fam) { if (AB.counters && AB.counters.ask) AB.counters.ask(fam); },
        saveRec: function () {
          var v = { perTx: this.rec.perTx, days: this.rec.days, gb: this.rec.gb };
          this.write(function (cfg) { AB.config.applyRecordings(cfg, v); });
        },
        saveCodec: function () {
          var codec = this.codec;
          this.write(function (cfg) { cfg.audio.stream_codec = codec; });
        },
        saveDuck: function () { AB.mixer.setDucking(this.duck); },
        saveBg: function () { AB.mixer.setBackground(this.bg); },
        // the Waterfall card: the channel bands are kept in this browser (ab-wf-bands); manual levels go to the configuration (AB.levels)
        saveWfBands: function () { AB.waterfall.setBands(this.wfBands); },
        saveWfLevel: function () { AB.levels.setManual(this.wfLevel); },
        saveEmergency: function () {
          var on = this.emg;
          this.write(function (cfg) { AB.config.setEmergency(cfg, on, AB.t("set.emg_label")); });
        },
        saveWatch: function () {
          var w = this.watch;
          var v = { emergency: w.emergency, aircraft: w.aircraft, radius: w.radius, snippet: w.snippet, discovery: w.discovery, vad: w.vad, vadMin: w.vadMin, vadShort: w.vadShort,
            rf: w.rf, rise: w.rise, minutes: w.minutes };
          this.write(function (cfg) { AB.config.applyWatch(cfg, v); });
        },
        svDevices: function () { return ((this.cfg && this.cfg.devices) || []).map(function (d) { return d.id; }); },
        saveServe: function () {
          var v = { rtl: this.sv.rtl, spy: this.sv.spy, device: this.sv.device, allow: this.sv.allow, max: this.sv.max };
          this.write(function (cfg) { AB.config.applyServe(cfg, v); });
        },
        saveTranscription: function () {
          var self = this;
          if (self.tr.mode === "remote" && !String(self.tr.url || "").trim()) { self.err = AB.t("set.tr_url_needed"); return; }
          var v = { mode: self.tr.mode, model: self.tr.model, language: self.tr.language, url: self.tr.url, scope: self.tr.scope,
            channels: self.tr.channels.slice(), kw: self.tr.kw, builtin: self.tr.builtin, vocab: self.tr.vocab, vocabDefault: self.vocabDefault, correct: self.tr.correct };
          this.write(function (cfg) { AB.config.applyTranscription(cfg, v); });
        },
        presetOf: function (lang) { for (var i = 0; i < this.presets.length; i++) if (this.presets[i].language === lang) return this.presets[i]; return null; },
        // loadVocabPreset replaces the vocabulary field with the ready-made list of the chosen language
        loadVocabPreset: function () { var p = this.presetOf(this.vocabPreset); this.vocabPreset = ""; if (p) { this.tr.vocab = p.vocabulary.join("\n"); this.saveTranscription(); } },
        // addKwPreset adds the suggested alert words of the chosen language to the ones already typed (no duplicates)
        addKwPreset: function () {
          var p = this.presetOf(this.kwPreset); this.kwPreset = ""; if (!p) return;
          var have = AB.config.parseKeywords(this.tr.kw), low = have.map(function (x) { return x.toLowerCase(); });
          p.keywords.forEach(function (w) { if (low.indexOf(w.toLowerCase()) < 0) have.push(w); });
          this.tr.kw = have.join(", "); this.saveTranscription();
        },
        resetVocab: function () { this.tr.vocab = this.vocabDefault.join("\n"); this.saveTranscription(); },
        toggleTrChannel: function (id) {
          var i = this.tr.channels.indexOf(id);
          if (i < 0) this.tr.channels.push(id); else this.tr.channels.splice(i, 1);
          this.saveTranscription();
        },
        // mixers
        saveVolume: function (m, inp) {
          var id = m.id, ch = inp.ch, db = AB.config.gainOfSlider(inp.vol);
          this.writeNow(function (cfg) {
            var x = (cfg.mixers || []).filter(function (k) { return k.id === id; })[0];
            if (!x) return false;
            x.inputs.forEach(function (i) { if (i.ch === ch) i.gain_db = db; });
          });
        },
        openNew: function () { this.nm = { open: true, name: "", picks: [], err: "" }; },
        pick: function (id) { var i = this.nm.picks.indexOf(id); if (i < 0) this.nm.picks.push(id); else this.nm.picks.splice(i, 1); },
        createMixer: function () {
          var self = this;
          if (!self.nm.picks.length) { self.nm.err = AB.t("set.mix_pick"); return; }
          var names = self.names(), nm = { name: self.nm.name, picks: self.nm.picks.slice() };
          this.writeNow(function (cfg) { cfg.mixers.push(newMixer(nm.name, nm.picks, names, cfg.mixers.map(function (m) { return m.id; }))); }).then(function () {
            if (!self.err) self.nm = { open: false, name: "", picks: [], err: "" };
          });
        },
        removeMixer: function (m) {
          var self = this;
          if (self.delId !== m.id) { self.delId = m.id; return; }
          self.delId = "";
          this.writeNow(function (cfg) { dropMixer(cfg, m.id); });
        },
        get trUrlShown() { return this.tr.mode === "remote" || this.tr.mode === "auto"; },
        langName: function (l) {
          void this.$store.app.i18n;
          return AB.t({ auto: "set.tr_lang_auto", pt: "set.tr_lang_pt", en: "set.tr_lang_en", es: "set.tr_lang_es", fr: "set.tr_lang_fr", de: "set.tr_lang_de", it: "set.tr_lang_it" }[l] || "set.tr_lang_auto");
        }
      };
    });
  });
})(window);
