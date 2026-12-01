/* Airband UI: the Outputs tab: one card per output, "New output", and the "Who goes where" matrix.
 *
 * Data is GET outputs (configuration plus the router's live status; the password is never sent back, only password_set), the
 * channel list of the Channels tab (AB.channels) and the mixers of GET config. GET outputs is polled every 3 s while the tab is
 * shown (it is served from memory); the poll never touches a card that is being edited and waits while a write is on
 * its way. Every write goes through the outputs routes: POST outputs (new), PUT outputs/{id} (edit, "On" switch, matrix) and
 * DELETE outputs/{id}. A write is "read the output, change it, send it back" (the stored Icecast password stays when the field
 * is left empty) and writes run one after the other.
 *
 * The matrix writes outputs[].sources: a channel id, or "mix:<mixer id>" for a mixer. "External program" (type pipe) is offered
 * only with Advanced on; an existing one stays visible.
 *
 *   AB.outputs.view(item, names)        the card: title, pill, rows, chips, last error
 *   AB.outputs.formOf(item) / defaults(type) / check(type, f) / build(type, f, existing, used, ref)
 *   AB.outputs.sourceRows(channels, mixers) / toggleSource(sources, id, on) / body(item)
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var POLL_MS = 3000;
  var TYPES = ["file", "icecast", "soundcard", "udp", "pipe"];
  var TYPE_KEY = { file: "out.t_file", icecast: "out.t_icecast", soundcard: "out.t_sound", udp: "out.t_udp", pipe: "out.t_pipe" };
  var BITRATES = [16, 24, 32, 48, 64, 96, 128];

  function plural(n, one, many, p) { return AB.t(n === 1 ? one : many, p); }

  /* ---------- the card ---------- */
  function title(it) { return it.label || it.id; }

  // status says what the pill shows (text, class) from the router's live status; without one (no router) the switch is all we know.
  function status(it) {
    var st = it.status, dt = (st && st.detail) || {};
    if (it.enabled === false || (st && st.state === "disabled")) return { text: AB.t("out.st_off"), cls: "" };
    if (!st) return { text: AB.t("out.st_idle"), cls: "" };
    switch (st.state) {
      case "starting": return { text: AB.t("out.st_starting"), cls: "warn" };
      case "backoff": return { text: AB.t("out.st_backoff"), cls: "bad" };
      case "unsupported": return { text: AB.t("out.st_unsupported"), cls: "warn" };
      case "stopped": return { text: AB.t("out.st_stopped"), cls: "" };
    }
    if (dt.disk_low) return { text: AB.t("out.st_disk"), cls: "warn" };
    if (it.type === "icecast") {
      if (!dt.connected) return { text: AB.t("out.st_waiting"), cls: "warn" };
      if (dt.listeners == null) return { text: AB.t("out.st_stream_unknown"), cls: "ok" };
      return { text: plural(dt.listeners, "out.st_stream_one", "out.st_stream", { n: dt.listeners }), cls: "ok" };
    }
    if (it.type === "file") {
      var n = dt.files || 0;
      if (dt.active > 0) return { text: AB.t("out.st_rec_now") + (n ? " · " + plural(n, "out.st_n_one", "out.st_n", { n: n }) : ""), cls: "ok" };
      return { text: AB.t("out.st_on") + (n ? " · " + plural(n, "out.st_n_one", "out.st_n", { n: n }) : ""), cls: "ok" };
    }
    return { text: AB.t("out.st_on"), cls: "ok" };
  }

  // bytes: 1536 -> "1,5 KB"
  function bytes(n) {
    var u = ["B", "KB", "MB", "GB", "TB"], i = 0, v = +n || 0;
    while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
    var s = i === 0 ? String(Math.round(v)) : (Math.round(v * 10) / 10).toFixed(1);
    return (AB.i18n && AB.i18n.lang && AB.i18n.lang() === "en" ? s : s.replace(".", ",")) + " " + u[i];
  }

  // rows: the key/value list of the card (the type-specific part is what the design shows)
  function rows(it) {
    var r = [{ k: AB.t("out.k_kind"), v: AB.t(TYPE_KEY[it.type] || "out.t_other") }];
    var f = it.file, ic = it.icecast, sc = it.soundcard, u = it.udp, p = it.pipe;
    if (it.type === "file" && f) {
      r.push({ k: AB.t("out.k_dir"), v: /[\\/]$/.test(f.dir || "") ? f.dir : (f.dir || "") + "/", mono: true });
      r.push({ k: AB.t("out.k_format"), v: codecName(f.format || "wav") + " · " + AB.t(f.per_transmission ? "out.fmt_file_tx" : "out.fmt_file_cont") });
    } else if (it.type === "icecast" && ic) {
      r.push({ k: AB.t("out.k_server"), v: String(ic.url || "").replace(/^[a-z]+:\/\//i, ""), mono: true });
      r.push({ k: AB.t("out.k_quality"), v: codecName(ic.format || "opus") + " · " + AB.t("out.fmt_ice", { n: ic.bitrate_kbps || 32 }) });
    } else if (it.type === "soundcard" && sc) {
      r.push({ k: AB.t("out.k_output"), v: !sc.device || sc.device === "default" ? AB.t("out.dev_default") : sc.device });
    } else if (it.type === "udp" && u) {
      r.push({ k: AB.t("out.k_dest"), v: u.addr, mono: true });
      r.push({ k: AB.t("out.k_format"), v: AB.t("out.fmt_udp") });
    } else if (it.type === "pipe" && p) {
      r.push({ k: AB.t("out.k_cmd"), v: p.command, mono: true });
    }
    return r;
  }

  // counters: shown only with Advanced on (what the output has done since it started)
  function counters(it) {
    var st = it.status, r = [];
    if (!st) return r;
    r.push({ k: AB.t("out.k_sent"), v: bytes((st.detail || {}).bytes) });
    if (st.dropped) r.push({ k: AB.t("out.k_dropped"), v: String(st.dropped) });
    if (st.errors) r.push({ k: AB.t("out.k_errors"), v: String(st.errors) });
    if (st.restarts) r.push({ k: AB.t("out.k_restarts"), v: String(st.restarts) });
    return r;
  }

  // clock: an RFC 3339 time as the viewer reads it (date added when it is not today)
  function clock(s) {
    var d = new Date(s);
    if (!s || isNaN(d.getTime()) || d.getFullYear() < 2000) return "";
    return d.toDateString() === new Date().toDateString() ? d.toLocaleTimeString() : d.toLocaleString();
  }
  // connection is the line at the bottom of an Icecast card: connected since when, or why not.
  function connection(it) {
    var st = it.status;
    if (it.type !== "icecast" || it.enabled === false || !st || st.state === "disabled") return null;
    var dt = st.detail || {}, lines = [], cls = "warn";
    if (dt.connected && st.state === "running") {
      lines.push(AB.t("out.cn_up", { t: clock(dt.connected_at) })); cls = "ok";
    } else if (st.state === "backoff") {
      lines.push(AB.t("out.cn_down", { t: clock(st.since) })); cls = "bad";
    } else {
      lines.push(AB.t("out.cn_waiting"));
    }
    if (st.restarts) lines.push(AB.t("out.cn_restarts", { n: st.restarts }));
    if (st.last_err) lines.push(AB.t("out.cn_last_error", { e: st.last_err }));
    return { cls: cls, lines: lines };
  }

  // view is everything a card shows. names maps a source id to its label.
  function view(it, names) {
    var st = status(it), src = it.sources || [];
    return {
      title: title(it), typeText: AB.t(TYPE_KEY[it.type] || "out.t_other"), pillText: st.text, pillCls: st.cls,
      rows: rows(it), counters: counters(it), conn: connection(it),
      err: it.status && it.status.last_err && it.enabled !== false && it.status.state !== "running" ? it.status.last_err : "",
      chips: src.map(function (s) { return { k: s, text: (names && names[s]) || s }; })
    };
  }

  // codecName: the format as the card shows it (WAV, Opus, MP3)
  var CODEC_KEY = { wav: "out.codec_wav", opus: "out.codec_opus", mp3: "out.codec_mp3" };
  function codecName(f) { return AB.t(CODEC_KEY[f] || CODEC_KEY.wav); }
  // FILE_FORMATS / ICE_FORMATS: the choices of the format selector (Opus is native; MP3 runs ffmpeg)
  var FILE_FORMATS = ["wav", "opus", "mp3"], ICE_FORMATS = ["opus", "mp3"];

  /* ---------- the form ---------- */
  function defaults(type) {
    return { label: "", dir: "recordings", url: "", user: "source", password: "", bitrate: 32, send_tags: false, device: "default", addr: "", command: "",
      format: type === "icecast" ? "opus" : "wav" };
  }
  // formOf is the form state of an existing output (the password is write-only: empty means "keep")
  function formOf(it) {
    var f = defaults(it.type);
    f.label = it.label || "";
    if (it.file) { f.dir = it.file.dir || ""; f.format = it.file.format || "wav"; }
    if (it.icecast) {
      f.url = it.icecast.url || ""; f.user = it.icecast.user || ""; f.bitrate = it.icecast.bitrate_kbps || 32;
      f.format = it.icecast.format || "opus"; f.send_tags = !!it.icecast.send_tags;
    }
    if (it.soundcard) f.device = it.soundcard.device || "default";
    if (it.udp) f.addr = it.udp.addr || "";
    if (it.pipe) f.command = it.pipe.command || "";
    return f;
  }
  function bitrates(cur) {
    var l = BITRATES.slice();
    if (cur && l.indexOf(+cur) < 0) { l.push(+cur); l.sort(function (a, b) { return a - b; }); }
    return l;
  }
  // check returns the i18n key of what is missing, or "".
  function check(type, f) {
    var t = function (s) { return String(s || "").trim(); };
    if (type === "file" && !t(f.dir)) return "out.err_dir";
    if (type === "icecast" && !t(f.url)) return "out.err_url";
    if (type === "udp" && !/^.+:\d{1,5}$/.test(t(f.addr))) return "out.err_addr";
    if (type === "pipe" && !t(f.command)) return "out.err_cmd";
    return "";
  }
  function slug(s) {
    return String(s || "").toLowerCase().normalize("NFD").replace(/[̀-ͯ]/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 24).replace(/-+$/, "");
  }
  // build is the output the form describes. An existing output keeps its id, switch, sources and every setting the form does not
  // show (retention of a recording, the stored password); a new one starts on, with no channels, and a recording takes the
  // retention of the other recordings (Settings) or the usual 7 days / 2 GB. used = ids already taken.
  function build(type, f, existing, used, ref) {
    var o = existing ? JSON.parse(JSON.stringify(body(existing))) : { id: "", type: type, enabled: true, sources: [] };
    var T = function (s) { return String(s || "").trim(); };
    if (!existing) {
      var base = slug(T(f.label)) || { file: "rec", icecast: "icecast", soundcard: "speaker", udp: "udp", pipe: "pipe" }[type];
      o.id = AB.config.uniqueId(base, used || []);
    }
    o.label = T(f.label) || (existing ? "" : AB.t(TYPE_KEY[type]));
    if (type === "file") {
      var x = o.file || { per_transmission: ref ? !!ref.per_transmission : true, format: "wav", max_age_days: ref ? ref.max_age_days : 7, max_gb: ref ? ref.max_gb : 2 };
      x.dir = T(f.dir);
      x.format = FILE_FORMATS.indexOf(f.format) >= 0 ? f.format : "wav";
      o.file = x;
    } else if (type === "icecast") {
      var ic = o.icecast || {};
      ic.url = T(f.url);
      ic.user = T(f.user) || "source";
      ic.bitrate_kbps = +f.bitrate || 32;
      ic.format = ICE_FORMATS.indexOf(f.format) >= 0 ? f.format : "opus";
      if (f.send_tags) ic.send_tags = true; else delete ic.send_tags;
      if (f.password) ic.password = f.password; else delete ic.password;
      o.icecast = ic;
    } else if (type === "soundcard") {
      o.soundcard = { device: T(f.device) || "default" };
    } else if (type === "udp") {
      o.udp = { addr: T(f.addr) };
    } else if (type === "pipe") {
      o.pipe = { command: T(f.command) };
    }
    return o;
  }
  // body is what PUT/POST outputs accepts: the output as configured (the server's status and password_set are not fields).
  function body(it) {
    var o = {};
    Object.keys(it).forEach(function (k) { if (k !== "status" && k !== "password_set") o[k] = it[k]; });
    if (!o.sources) o.sources = [];
    return o;
  }

  /* ---------- the matrix ---------- */
  // sourceRows: the rows of the matrix, channels first, then the mixers ("mix:<id>").
  function sourceRows(channels, mixers) {
    var r = (channels || []).map(function (c) { return { id: c.id, name: c.name || c.id }; });
    (mixers || []).forEach(function (m) { r.push({ id: "mix:" + m.id, name: AB.t("out.mixer_row", { name: m.label || m.id }) }); });
    return r;
  }
  function toggleSource(sources, id, on) {
    var l = (sources || []).filter(function (s) { return s !== id; });
    if (on) l.push(id);
    return l;
  }

  AB.outputs = {
    TYPES: TYPES, TYPE_KEY: TYPE_KEY, status: status, rows: rows, counters: counters, view: view, bytes: bytes,
    defaults: defaults, formOf: formOf, bitrates: bitrates, codecName: codecName, CODEC_KEY: CODEC_KEY, FILE_FORMATS: FILE_FORMATS, ICE_FORMATS: ICE_FORMATS, check: check, build: build, body: body, slug: slug,
    sourceRows: sourceRows, toggleSource: toggleSource
  };

  /* ---------- Alpine component ---------- */
  d.addEventListener("alpine:init", function () {
    g.Alpine.data("abOutputs", function () {
      return {
        raw: [], cards: [], srcs: [], mixers: [], loaded: false, timer: 0, pending: 0, chain: null, err: "",
        newType: "file", nw: null, types: TYPES,
        init: function () {
          var self = this;
          AB.app.onTab(function (name) { if (name === "outputs") self.load(true); else self.stop(); });
          AB.channels.onChange(function () { self.syncSrcs(); });
        },
        stop: function () { if (this.timer) g.clearTimeout(this.timer); this.timer = 0; },
        schedule: function () {
          var self = this;
          if (self.timer || AB.app.tab() !== "outputs") return;
          self.timer = g.setTimeout(function () { self.timer = 0; if (!d.hidden) self.load(false); else self.schedule(); }, POLL_MS);
        },
        // load reads the outputs (and, on entry, the mixers); a poll that finds a write on its way leaves the screen alone
        load: function (withCfg) {
          var self = this;
          self.syncChans();
          return Promise.all([AB.api.get("outputs"), withCfg ? AB.config.get().then(function (c) { return c.mixers || []; }, function () { return self.mixers; }) : Promise.resolve(self.mixers)])
            .then(function (r) {
              if (self.pending) return;
              self.mixers = r[1];
              self.show(r[0].items || []);
              self.loaded = true;
            }, function () { /* the status pill already says the receiver cannot be reached */ })
            .then(function () { self.schedule(); });
        },
        syncChans: function () {
          this.chans = AB.channels.cards().map(function (c) { return { id: c.id, name: c.name }; });
          this.syncSrcs();
        },
        syncSrcs: function () {
          var chans = this.chans || AB.channels.cards().map(function (c) { return { id: c.id, name: c.name }; });
          var next = AB.outputs.sourceRows(chans, this.mixers);
          if (JSON.stringify(next) !== JSON.stringify(this.srcs)) { this.srcs = next; this.rebuild(); }
        },
        names: function () { var n = {}; this.srcs.forEach(function (s) { n[s.id] = s.name; }); return n; },
        // show merges the outputs into the cards, keeping what the operator is typing
        show: function (items) {
          var names = this.names(), old = {};
          this.raw = items;
          this.cards.forEach(function (c) { old[c.id] = c; });
          this.cards = items.map(function (it) {
            var c = old[it.id] || { id: it.id, editing: false, f: null, err: "", busy: false, confirm: false };
            c.it = it;
            c.view = view(it, names);
            return c;
          });
        },
        rebuild: function () {
          var names = this.names();
          this.cards.forEach(function (c) { c.view = view(c.it, names); });
        },
        // the cards on screen: the "New output" form first, then the outputs
        get list() { return this.nw ? [this.nw].concat(this.cards) : this.cards; },
        get empty() { return this.loaded && !this.cards.length && !this.nw; },
        has: function (o, sid) { return (o.sources || []).indexOf(sid) >= 0; },
        typeOf: function (c) { return c.isNew ? c.type : c.it.type; },
        typeName: function (type) { return AB.t(TYPE_KEY[type]); },
        bitrateList: function (c) { return bitrates(c.f && c.f.bitrate); },

        /* new output */
        startNew: function () {
          var type = this.newType;
          if (type === "pipe" && !AB.app.advanced()) type = this.newType = "file";
          if (this.nw) { this.nw.type = type; return; }
          this.nw = { id: "", isNew: true, type: type, editing: true, f: defaults(type), err: "", busy: false, confirm: false, view: null };
        },
        pickType: function () {
          if (this.nw) this.startNew();
        },
        cancel: function (c) {
          if (c.isNew) { this.nw = null; return; }
          c.editing = false; c.f = null; c.err = ""; c.confirm = false;
        },
        edit: function (c) { c.f = formOf(c.it); c.editing = true; c.err = ""; c.confirm = false; },

        // run serialises the writes; fn returns the request
        run: function (fn) {
          var self = this, step;
          self.pending++;
          step = function () { return fn(); };
          self.chain = (self.chain || Promise.resolve()).then(step, step).then(function (r) { self.pending--; return r; }, function (e) { self.pending--; throw e; });
          return self.chain;
        },
        // current is the output as the server has it now (a write never works from a stale copy)
        current: function (id) {
          return AB.api.get("outputs").then(function (r) {
            var it = (r.items || []).filter(function (x) { return x.id === id; })[0];
            if (!it) throw new Error(AB.t("out.gone"));
            return it;
          });
        },
        reload: function () {
          var self = this;
          return AB.api.get("outputs").then(function (r) { if (!self.pending) self.show(r.items || []); }, function () { /* next poll */ });
        },
        save: function (c) {
          var self = this, type = self.typeOf(c), k = check(type, c.f);
          if (k) { c.err = AB.t(k); return; }
          c.busy = true; c.err = "";
          var f = JSON.parse(JSON.stringify(c.f));
          var used = self.raw.map(function (x) { return x.id; });
          var ref = (self.raw.filter(function (x) { return x.type === "file" && x.file; })[0] || {}).file;
          self.run(function () {
            if (c.isNew) return AB.api.post("outputs", build(type, f, null, used, ref));
            return self.current(c.id).then(function (it) { return AB.api.put("outputs/" + c.id, build(type, f, it)); });
          }).then(function () {
            c.busy = false;
            if (c.isNew) self.nw = null; else { c.editing = false; c.f = null; }
            return self.reload();
          }, function (e) { c.busy = false; c.err = AB.t("out.err_save", { msg: AB.config.message(e) }); });
        },
        remove: function (c) {
          var self = this;
          if (!c.confirm) { c.confirm = true; return; }
          c.busy = true; c.err = "";
          self.run(function () { return AB.api.del("outputs/" + c.id); }).then(function () {
            c.busy = false;
            return self.reload();
          }, function (e) { c.busy = false; c.confirm = false; c.err = AB.t("out.err_save", { msg: AB.config.message(e) }); });
        },
        // change writes one change to an output (the "On" switch, a matrix box) and shows the server's answer
        change: function (id, fn, undo) {
          var self = this;
          self.err = "";
          return self.run(function () {
            return self.current(id).then(function (it) {
              var o = body(it);
              fn(o);
              return AB.api.put("outputs/" + id, o);
            });
          }).then(function () { return self.reload(); }, function (e) {
            self.err = AB.t("out.err_save", { msg: AB.config.message(e) });
            if (undo) undo();
            return self.reload();
          });
        },
        setEnabled: function (c, on) {
          var self = this, was = c.it.enabled;
          c.it.enabled = on;
          c.view = view(c.it, self.names());
          self.change(c.id, function (o) { o.enabled = on; }, function () { c.it.enabled = was; });
        },
        route: function (c, sid, on) {
          var self = this, was = (c.it.sources || []).slice();
          c.it.sources = toggleSource(c.it.sources, sid, on);
          c.view = view(c.it, self.names());
          self.change(c.id, function (o) { o.sources = toggleSource(o.sources, sid, on); }, function () { c.it.sources = was; });
        },
        ariaOf: function (s, c) { void this.$store.app.i18n; return AB.t("out.mx_aria", { src: s.name, out: c.view.title }); }
      };
    });
  });
})(window);
