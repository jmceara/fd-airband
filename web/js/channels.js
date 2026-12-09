/* Airband UI: the channels: the data module, the channel cards of the Listen tab, and the Channels tab
 * (list + frequency editor + per-channel advanced panel).
 *
 * Data is plain code: AB.channels loads GET channels and GET outputs, follows GET status (every 2 s) and ws/events
 * (levels and squelch, ~10 Hz), and calls its subscribers (throttled to 10 per second). The Alpine components below only
 * keep the local view state (filter, form drafts, toggles) and render what the module hands them.
 *
 *   AB.channels.cards()          the card view models (name, frequency, chips, meter, status, last heard, advanced lines)
 *   AB.channels.get(id)          the configured channel (the API's object) or null
 *   AB.channels.onChange(fn)     fn() when anything shown changed
 *   AB.channels.reload()         GET channels + outputs again
 *   AB.channels.save(draft, id)  POST (id null) or PUT channels/{id}; resolves with the saved channel
 *   AB.channels.remove(id)       DELETE
 *   AB.channels.loaded()         true once GET channels has answered
 *   AB.channels.buildChannel / draftOf / slugId / relTime   pure helpers (tested in web_test.go)
 *
 * The editor reads AB.channelDraft = {hz, dev, channel}, set by a click on the spectrum or the waterfall (B3) or by the
 * "+ Add channel" button: a channel id opens that channel, an hz fills the frequency of a new one.
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var NOTIFY_MS = 100;
  var BW_CHOICES = [6000, 8000, 10000, 16000];
  var SQ_SHORT = { auto: "sq.short_auto", snr: "sq.short_snr", level: "sq.short_level", off: "sq.short_off" };
  var NR_KEY = { light: "nr.light", off: "nr.off", medium: "nr.medium", strong: "nr.strong" };
  var SQ_HINT = { auto: "edit.sq_hint_auto", snr: "edit.sq_hint_snr", level: "edit.sq_hint_level", off: "edit.sq_hint_off" };
  var EXAMPLES = ["118,1", "118.100 MHz", "118100k", "118100000", "118.005", "132,815", "145,5", "abc"];

  var S = {
    raw: [], byId: {}, outputs: [], devNum: {}, live: {}, last: {}, rec: {}, plan: null,
    sig: "", loadedAt: 0, loading: null, hooks: [], timer: 0, eventsUp: false, once: false
  };

  /* ---------- pure helpers ---------- */
  function num1(v) {
    var s = (Math.round(v * 10) / 10).toFixed(1);
    return AB.i18n && AB.i18n.lang && AB.i18n.lang() === "en" ? s : s.replace(".", ",");
  }
  function minus(s) { return String(s).replace("-", "−"); }

  // relTime: "now", "5 s ago", "2 min ago", ... from a Unix ms timestamp; "" when never heard.
  function relTime(at, now) {
    if (!at) return "";
    var s = Math.max(0, Math.round((now - at) / 1000));
    if (s < 5) return AB.t("time.just_now");
    if (s < 60) return AB.t("time.ago_s", { n: s });
    if (s < 3600) return AB.t("time.ago_min", { n: Math.floor(s / 60) });
    if (s < 86400) return AB.t("time.ago_h", { n: Math.floor(s / 3600) });
    return AB.t("time.ago_d", { n: Math.floor(s / 86400) });
  }

  // slugId: an id the API accepts (^[a-z0-9][a-z0-9_-]{0,31}$) from the label, else from the frequency; never one in use.
  function slugId(label, hz, used) {
    var s = String(label || "").normalize ? String(label || "").normalize("NFD").replace(/[̀-ͯ]/g, "") : String(label || "");
    s = s.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
    if (!s) s = "f" + Math.round(hz / 1000);
    s = s.slice(0, 28).replace(/-+$/, "") || "ch";
    var id = s, n = 2;
    while (used && used.indexOf(id) >= 0) id = s + "-" + n++;
    return id;
  }

  function advancedOf(draft) {
    var a = {};
    if (draft.bw && draft.bw !== "auto" && draft.bw !== "custom") a.bandwidth_hz = Number(draft.bw);
    if (draft.bw === "custom" && draft.bwCustom) a.bandwidth_hz = Number(draft.bwCustom);
    if (draft.mode === "sync") a.sync_am = true;
    if (draft.notch && draft.notch !== "auto") a.notch = draft.notch;
    if (draft.nr && draft.nr !== "light") a.nr = draft.nr;
    if (draft.nb) a.nb = true;
    if (draft.limiter === false) a.limiter = false;
    if (draft.eq) a.eq = true;
    return Object.keys(a).length ? a : undefined;
  }

  // buildChannel turns the editor's draft into the API's channel object; base is the channel being edited (or null).
  // Advanced keys are written only when they differ from the automatic behaviour, as the file format says.
  function buildChannel(draft, base, used) {
    var p = AB.freq.parse(draft.freq);
    if (p.err) return null;
    var ch = {
      id: base ? base.id : slugId(draft.name, p.hz, used),
      label: String(draft.name || "").trim() || (AB.freq.mhz(p.hz, p.d833 ? 4 : 3) + " MHz"),
      freq_hz: p.hz,
      spacing: p.d833 ? "8.33k" : (base && base.freq_hz === p.hz && base.spacing ? base.spacing : "25k"),
      mode: draft.mode === "nfm" ? "nfm" : "am",
      priority: !!draft.prio,
      enabled: base ? base.enabled !== false : true,
      squelch: { mode: draft.sq || "auto" }
    };
    if ((ch.squelch.mode === "snr" || ch.squelch.mode === "level") && draft.sqLevel !== "" && draft.sqLevel != null &&
        isFinite(Number(draft.sqLevel))) ch.squelch.level_db = Number(draft.sqLevel);
    var adv = advancedOf(draft);
    if (adv) ch.advanced = adv;
    // the emergency watch follows the frequency (121.500 / 243.000 MHz) unless the operator says otherwise
    if (draft.watch != null && !!draft.watch !== isGuard(p.hz)) ch.watch = !!draft.watch;
    var area = areaOf(draft);
    if (area) ch.area = area;
    if (draft.div) ch.diversity = true; // a spare dongle (another antenna) also receives it; written only when on
    // voice-activity detection: "default" follows Settings (watch.vad) and writes nothing
    if (draft.vad === "on") ch.vad = true;
    else if (draft.vad === "off") ch.vad = false;
    return ch;
  }

  // isGuard: 121.500 and 243.000 MHz are emergency watch channels unless the channel says otherwise (config.Channel.WatchOn)
  function isGuard(hz) { return hz === 121500000 || hz === 243000000; }

  // areaOf: the channel's position for "aircraft nearby" (decimal degrees, "," or "."), or undefined when not both given
  function areaOf(draft) {
    var n = function (v) { var s = String(v == null ? "" : v).trim().replace(",", "."); return s === "" ? NaN : Number(s); };
    var lat = n(draft.lat), lon = n(draft.lon), r = n(draft.radius);
    if (!isFinite(lat) || !isFinite(lon) || lat < -90 || lat > 90 || lon < -180 || lon > 180) return undefined;
    var a = { lat: lat, lon: lon };
    if (isFinite(r) && r > 0) a.radius_km = r;
    return a;
  }

  // draftOf is the inverse: the editor's fields for a configured channel.
  function draftOf(c) {
    var a = c.advanced || {}, bw = a.bandwidth_hz || 0, sq = c.squelch || {};
    var freq;
    if (c.spacing === "8.33k" && AB.freq.designator833(c.freq_hz)) freq = AB.freq.designator833(c.freq_hz);
    else freq = AB.freq.mhz(c.freq_hz, 3);
    return {
      freq: freq, name: c.label || "", prio: !!c.priority,
      mode: c.mode === "nfm" ? "nfm" : (a.sync_am ? "sync" : "am"),
      sq: sq.mode || "auto", sqLevel: sq.level_db != null ? String(sq.level_db) : "",
      bw: !bw ? "auto" : (BW_CHOICES.indexOf(bw) >= 0 ? String(bw) : "custom"), bwCustom: bw && BW_CHOICES.indexOf(bw) < 0 ? bw : 0,
      notch: a.notch || "auto", nr: a.nr || "light", nb: !!a.nb, limiter: a.limiter !== false, eq: !!a.eq,
      watch: c.watch != null ? !!c.watch : isGuard(c.freq_hz), div: !!c.diversity,
      vad: c.vad == null ? "default" : (c.vad ? "on" : "off"),
      lat: c.area ? String(c.area.lat) : "", lon: c.area ? String(c.area.lon) : "", radius: c.area && c.area.radius_km ? String(c.area.radius_km) : ""
    };
  }

  /* ---------- data ---------- */
  function notify() {
    if (S.timer) return;
    S.timer = g.setTimeout(function () {
      S.timer = 0;
      for (var i = 0; i < S.hooks.length; i++) {
        try { S.hooks[i](); } catch (e) { /* a view's error must not stop the others */ }
      }
    }, NOTIFY_MS);
  }

  function recordingSet(outs) {
    var r = {};
    (outs || []).forEach(function (o) {
      if (o.type === "file" && o.enabled) (o.sources || []).forEach(function (s) { r[s] = true; });
    });
    return r;
  }

  // sortChannels: the order every list shows: frequency, then name (the label, else the id; case ignored), then id.
  // Two channels on one frequency (another mode, say) therefore sit side by side, by name. A new array.
  function sortChannels(list) {
    return (list || []).slice().sort(function (a, b) {
      if (a.freq_hz !== b.freq_hz) return a.freq_hz - b.freq_hz;
      var n = String(a.label || a.id).localeCompare(String(b.label || b.id), undefined, { sensitivity: "accent" });
      if (n) return n;
      return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
    });
  }
  // dupNames: the names of the other channels on the same frequency (not the channel id itself), as text; "" when none.
  function dupNames(list, hz, id) {
    return (list || []).filter(function (c) { return c.freq_hz === hz && c.id !== id; })
      .map(function (c) { return c.label || c.id; }).join(", ");
  }

  function reload() {
    if (S.loading) return S.loading;
    S.loadedAt = Date.now();
    S.loading = Promise.all([
      AB.api.get("channels"),
      AB.api.get("outputs").then(null, function () { return { items: [] }; }),
      AB.api.get("plan").then(null, function () { return null; })
    ]).then(function (r) {
      S.plan = r[2];
      S.raw = sortChannels((r[0] && r[0].items) || []);
      S.byId = {};
      S.raw.forEach(function (c) {
        S.byId[c.id] = c;
        if (c.live) mergeLive(c.id, c.live, true);
      });
      S.outputs = (r[1] && r[1].items) || [];
      S.rec = recordingSet(S.outputs);
      S.loading = null;
      S.once = true;
      notify();
    }, function () { S.loading = null; });
    return S.loading;
  }

  function loadLast() {
    // the last transmission of each channel: one page of the log, newest first (not polled)
    AB.api.get("activity?limit=200").then(function (r) {
      ((r && r.items) || []).forEach(function (e) {
        var at = Date.parse(e.start) + (e.duration_ms || 0);
        if (isFinite(at) && (!S.last[e.channel] || at > S.last[e.channel])) S.last[e.channel] = at;
      });
      notify();
    }, function () { /* no log: "last heard" stays empty until a transmission is seen */ });
  }

  function mergeLive(id, m, fromStatus) {
    var l = S.live[id] || (S.live[id] = {});
    if (m.state !== undefined) l.state = m.state;
    if (m.device !== undefined) l.device = m.device;
    if (m.noise_db !== undefined) l.noise = m.noise_db;
    if (m.threshold_db !== undefined) l.thr = m.threshold_db;
    if (fromStatus) l.branch = m.branch || ""; // diversity: the dongle heard now
    if (!fromStatus || !S.eventsUp) { // the polled copy of these is older than the socket's
      if (m.open !== undefined) setOpen(id, !!m.open);
      if (m.level_db !== undefined) l.level = m.level_db;
      if (m.snr_db !== undefined) l.snr = m.snr_db;
    }
  }
  function setOpen(id, open) {
    var l = S.live[id] || (S.live[id] = {});
    if (open) S.last[id] = Date.now();
    else if (l.open) S.last[id] = Date.now();
    l.open = open;
  }

  function onStatus(s) {
    var eng = (s && s.engine) || {}, devs = eng.devices || [], chs = eng.channels || [];
    S.devNum = {};
    devs.forEach(function (x, i) { S.devNum[x.id] = i + 1; });
    var sig = chs.map(function (c) { return c.id + ":" + c.device + ":" + c.state; }).join("|");
    chs.forEach(function (m) { mergeLive(m.id, m, true); });
    if (sig !== S.sig || Date.now() - S.loadedAt > 10000) { S.sig = sig; reload(); }
    notify();
  }
  function onEvent(f) {
    var id;
    if (f.t === "opened") { S.eventsUp = true; return; }
    if (f.t === "closed") { S.eventsUp = false; notify(); return; }
    if (f.t === "lvl" && f.ch) {
      for (id in f.ch) {
        var l = S.live[id] || (S.live[id] = {});
        l.level = f.ch[id][0];
        l.snr = f.ch[id][1];
        setOpen(id, f.ch[id][2] === 1);
      }
      notify();
    } else if ((f.t === "sq" || f.t === "emg") && f.ch) {
      var lv = S.live[f.ch] || (S.live[f.ch] = {});
      if (f.open) { lv.level = f.lvl != null ? f.lvl : lv.level; lv.snr = f.snr != null ? f.snr : lv.snr; }
      setOpen(f.ch, !!f.open);
      notify();
    } else if (f.t === "div" && f.ch) {
      (S.live[f.ch] || (S.live[f.ch] = {})).branch = f.dev || "";
      notify();
    } else if (f.t === "plan") {
      if (f.plan) S.plan = f.plan;
      S.loadedAt = 0;
      notify();
    }
  }

  /* ---------- view models ---------- */
  function stateOf(c, l) {
    if (c.enabled === false) return "off";
    return l.state === "live" || l.state === "scan" || l.state === "uncovered" ? l.state : (l.state ? "live" : "wait");
  }
  function viewOf(c, now) {
    var l = S.live[c.id] || {}, a = c.advanced || {}, sq = c.squelch || {};
    var st = stateOf(c, l), dn = S.devNum[l.device];
    var is833 = c.spacing === "8.33k" && AB.freq.designator833(c.freq_hz);
    var mode = c.mode === "nfm" ? "NFM" : (a.sync_am ? AB.t("card.mode_sync") : "AM");
    var open = !!l.open && st !== "off";
    var lvl = l.level != null ? l.level : -120;
    var meter = open ? Math.min(100, Math.max(6, (lvl + 80) * 1.8)) : Math.min(14, Math.max(4, (lvl + 80) * 1.8 * 0.25));
    var bw = a.bandwidth_hz ? Math.round(a.bandwidth_hz / 100) / 10 : (is833 ? 6 : 8);
    var squelchTxt = AB.t(SQ_SHORT[sq.mode || "auto"] || SQ_SHORT.auto);
    if (l.thr != null && (sq.mode || "auto") !== "off") squelchTxt += " · " + num1(l.thr) + " dB";
    return {
      id: c.id, name: c.label || c.id, prio: !!c.priority, hz: c.freq_hz, emg: !!c.emergency, dup: dupNames(S.raw, c.freq_hz, c.id),
      branch: l.branch && st !== "off" ? AB.t("card.branch", { n: S.devNum[l.branch] || l.branch }) : "",
      freq: is833 ? is833 : AB.freq.mhz(c.freq_hz, 3), unit: is833 ? "MHz · 8.33" : "MHz",
      state: st, enabled: c.enabled !== false, open: open,
      chip: st === "live" ? AB.t("card.live") : st === "scan" ? AB.t("card.scan") : st === "off" ? AB.t("card.off") :
        st === "uncovered" ? AB.t("card.uncovered") : AB.t("card.wait"),
      chipCls: st === "live" ? "live" : st === "scan" ? "scan" : "",
      mode: mode, rec: !!S.rec[c.id], meter: Math.round(meter),
      status: open ? AB.t("card.talking") : AB.t("card.silent"),
      last: open ? AB.t("time.now") : (relTime(S.last[c.id], now) || "—"),
      sqText: squelchTxt,
      noise: l.noise != null ? minus(num1(l.noise)) + " dBFS" : "—",
      snr: open && l.snr != null ? num1(l.snr) + " dB" : "—",
      filter: num1(bw) + " kHz · NR " + AB.t(NR_KEY[a.nr || "light"] || NR_KEY.light).toLowerCase(),
      table: {
        freq: is833 ? is833 + " MHz (8.33)" : AB.freq.mhz(c.freq_hz, 3) + " MHz", mode: mode,
        where: (st === "scan" ? AB.t("tbl.scan") : st === "off" ? AB.t("card.off") : AB.t("tbl.live")) +
          (dn && st !== "off" ? " · " + AB.t("tbl.dongle", { n: dn }) : "")
      }
    };
  }
  function cards() {
    var now = Date.now();
    return S.raw.map(function (c) { return viewOf(c, now); });
  }

  // planItems: the banner over the spectrum: what each dongle is doing, from GET plan (the planner explains itself).
  function planItems() {
    var p = S.plan, out = [];
    if (!p || !p.devices) return out;
    p.devices.forEach(function (dp, i) {
      var n = S.devNum[dp.device] || i + 1, wins = (dp.windows || []).map(function (w) { return p.windows[w]; }).filter(Boolean);
      var chs = wins.reduce(function (a, w) { return a + (w.channels || []).length; }, 0);
      if (dp.mode === "fixed" && wins.length && dp.diversity) {
        out.push({ key: dp.device, kind: "live", title: AB.t("plan.div_title", { n: n }),
          text: AB.t("plan.div_text", { lo: AB.freq.mhz(wins[0].lo_hz, 2), hi: AB.freq.mhz(wins[0].hi_hz, 2) }) });
      } else if (dp.mode === "fixed" && wins.length) {
        out.push({ key: dp.device, kind: "live", title: AB.t("plan.live_title", { n: n }),
          text: AB.t(chs === 1 ? "plan.live_text_one" : "plan.live_text", { lo: AB.freq.mhz(wins[0].lo_hz, 2), hi: AB.freq.mhz(wins[0].hi_hz, 2), n: chs }) });
      } else if (dp.mode === "scan" && wins.length) {
        out.push({ key: dp.device, kind: "scan", title: AB.t("plan.scan_title", { n: n }),
          text: AB.t(chs === 1 ? "plan.scan_text_one" : "plan.scan_text", { n: chs, w: wins.length, cycle: num1((dp.cycle_ms || 0) / 1000) }) });
      }
    });
    return out;
  }

  /* ---------- writes ---------- */
  function usedIds() { return S.raw.map(function (c) { return c.id; }); }

  function fileOutputs() { return S.outputs.filter(function (o) { return o.type === "file"; }); }
  function plainOutput(o) {
    var x = {}, k;
    for (k in o) if (k !== "status" && k !== "password_set") x[k] = o[k];
    return x;
  }
  // setRecording puts a channel in (or takes it out of) the recording files: "Record transmissions" is membership in the
  // sources of the file outputs; with no file output yet, the first one is created with the usual folder and limits.
  function setRecording(id, on) {
    var files = fileOutputs(), jobs = [];
    if (on) {
      if (!files.length) {
        jobs.push(AB.api.post("outputs", { id: "rec", type: "file", enabled: true, sources: [id],
          file: { dir: "recordings", per_transmission: true, format: "wav", max_age_days: 7, max_gb: 2 } }));
      } else if (!files.some(function (o) { return (o.sources || []).indexOf(id) >= 0; })) {
        var o = plainOutput(files[0]);
        o.sources = (o.sources || []).concat([id]);
        jobs.push(AB.api.put("outputs/" + encodeURIComponent(o.id), o));
      }
    } else {
      files.forEach(function (f) {
        if ((f.sources || []).indexOf(id) < 0) return;
        var o = plainOutput(f);
        o.sources = o.sources.filter(function (s) { return s !== id; });
        jobs.push(AB.api.put("outputs/" + encodeURIComponent(o.id), o));
      });
    }
    return Promise.all(jobs);
  }

  function save(draft, id) {
    var base = id ? S.byId[id] : null;
    var ch = buildChannel(draft, base, usedIds());
    if (!ch) return Promise.reject(new Error("bad frequency"));
    var req = id ? AB.api.put("channels/" + encodeURIComponent(id), ch) : AB.api.post("channels", ch);
    return req.then(function (saved) {
      var cid = (saved && saved.id) || ch.id;
      return setRecording(cid, !!draft.rec).then(null, function () { /* the channel is saved; Outputs shows the rest */ }).then(function () {
        return reload();
      }).then(function () { return S.byId[cid] || saved; });
    });
  }
  function remove(id) {
    return AB.api.del("channels/" + encodeURIComponent(id)).then(function () {
      if (AB.mixer) AB.mixer.forget(id);
      return reload();
    });
  }

  // edit opens the channel's form on the Channels tab (the pencil on every card, row and tile).
  function editChannel(id) {
    if (!S.byId[id]) return;
    AB.channelDraft = { hz: null, dev: null, channel: id };
    AB.app.show("channels");
    draftHooks.forEach(function (fn) { fn(); });
  }

  // askRemove is the bin on every channel: the dialog names the channel, and only its "Delete" answer calls the API.
  // Resolves true when the channel was deleted, false in every other case (cancelled, no dialog, failed).
  function askRemove(id) {
    var c = S.byId[id];
    if (!c) return Promise.resolve(false);
    var name = c.label || c.id;
    return AB.ask({ title: AB.t("ask.del_title", { name: name }), body: AB.t("ask.del_text", { name: name, mhz: AB.freq.mhz(c.freq_hz, 3) }), yes: AB.t("ask.delete"), danger: true }).then(function (a) {
      if (a !== "yes") return false;
      return remove(id).then(function () { toast(AB.t("edit.deleted")); return true; }, function (e) {
        toast(AB.t("edit.err_save", { msg: (e && e.message) || "" }));
        return false;
      });
    });
  }

  // draft opens the channel form with hz filled in (a discovery suggestion's Add), on the Channels tab.
  var draftHooks = [];
  function draft(hz) {
    AB.channelDraft = { hz: hz, dev: null, channel: null };
    if (AB.app.tab() !== "channels") { AB.app.show("channels"); return; } // the tab change consumes it
    draftHooks.forEach(function (fn) { fn(); });
  }

  // discoveryRows: the suggestions of GET discovery as the card's rows (8.33 kHz channels with four decimals).
  function discoveryRows(items) {
    return (items || []).map(function (x) {
      return { hz: x.freq_hz, mhz: AB.freq.mhz(x.freq_hz, x.freq_hz % 25000 ? 4 : 3), n: x.hits_today,
        text: AB.t("disc.heard", { n: x.hits_today }) };
    });
  }

  AB.channels = {
    draft: draft, onDraft: function (fn) { draftHooks.push(fn); }, discoveryRows: discoveryRows,
    cards: cards, planItems: planItems, get: function (id) { return S.byId[id] || null; }, onChange: function (fn) { S.hooks.push(fn); },
    reload: reload, save: save, remove: remove, edit: editChannel, askRemove: askRemove, recording: function (id) { return !!S.rec[id]; },
    buildChannel: buildChannel, draftOf: draftOf, slugId: slugId, sortChannels: sortChannels, dupNames: dupNames, relTime: relTime, EXAMPLES: EXAMPLES, BW_CHOICES: BW_CHOICES,
    liveOf: function (id) { return S.live[id] || {}; }, list: function () { return S.raw; },
    // loaded: GET channels has answered at least once (before that an empty list does not mean "no channels")
    loaded: function () { return S.once; }
  };

  // toast: a short confirmation that stays visible whatever tab is shown.
  function toast(text) {
    if (!d.body || !d.createElement) return;
    var el = d.createElement("div");
    el.className = "toast";
    el.setAttribute("role", "status");
    el.textContent = text;
    d.body.appendChild(el);
    g.setTimeout(function () { d.body.removeChild(el); }, 4000);
  }

  /* ---------- Alpine components (local view state only) ---------- */
  // mergeInto updates the reactive list in place, so a 10 Hz level change touches only the bindings that changed.
  function mergeInto(list, next) {
    var i, k;
    for (i = 0; i < next.length; i++) {
      if (list[i] && list[i].id === next[i].id) {
        for (k in next[i]) if (list[i][k] !== next[i][k] && typeof next[i][k] !== "object") list[i][k] = next[i][k];
        if (JSON.stringify(list[i].table) !== JSON.stringify(next[i].table)) list[i].table = next[i].table;
      } else {
        list.splice(i, 1, next[i]);
      }
    }
    if (list.length > next.length) list.splice(next.length);
  }

  function register(Alpine) {
    Alpine.data("abCards", function () {
      return {
        items: [], filter: "all", mix: 0, tickAt: 0,
        init: function () {
          var self = this;
          AB.channels.onChange(function () { self.sync(); });
          AB.mixer.onChange(function () { self.sync(); });
          g.setInterval(function () { if (AB.app.tab() === "listen") self.sync(); }, 5000); // "2 min ago" ages by itself
          this.sync();
          reload();
          loadLast();
        },
        sync: function () {
          var next = cards();
          next.forEach(function (c) {
            c.listening = AB.mixer.listening(c.id);
            c.solo = AB.mixer.solo(c.id);
            c.vol = AB.mixer.volume(c.id);
            AB.mixer.setPriority(c.id, c.prio);
          });
          mergeInto(this.items, next);
          this.mix++;
        },
        get visible() {
          var f = this.filter;
          return this.items.filter(function (c) { return f === "all" || (f === "talking" && c.open) || (f === "priority" && c.prio); });
        },
        get allLabel() { void this.$store.app.i18n; return AB.t("filter.all", { n: this.items.length }); },
        get listeningNames() {
          void this.mix;
          return this.items.filter(function (c) { return c.listening; }).map(function (c) { return c.name; }).join(", ");
        },
        get listenText() {
          void this.$store.app.i18n;
          void this.mix;
          var n = this.listeningNames, st = AB.mixer.state();
          if (!n) return AB.t("listen.none");
          if (AB.mixer.problem()) return AB.mixer.problemText();
          if (st === "error") return AB.t("listen.error", { names: n });
          return AB.t("listen.now", { names: n });
        },
        get listenCls() {
          void this.mix;
          if (!this.listeningNames) return "";
          return AB.mixer.state() === "error" || AB.mixer.problem() ? "bad" : "ok";
        },
        toggleListen: function (c) { AB.mixer.toggle(c.id); },
        toggleSolo: function (c) { AB.mixer.setSolo(c.id, !AB.mixer.solo(c.id)); },
        setVol: function (c, v) { AB.mixer.setVolume(c.id, v); },
        muteAll: function () { AB.mixer.stopAll(); },
        add: function () { AB.channelDraft = { hz: null, dev: null, channel: null }; AB.app.show("channels"); }
      };
    });

    // abDiscover: the "Heard here, not in your list" part of the Channels card (GET discovery, from memory, every 15 s
    // while the tab is shown).
    Alpine.data("abDiscover", function () {
      return {
        on: false, items: [], busy: 0, timer: 0,
        init: function () {
          var self = this;
          AB.app.onTab(function (name) { if (name === "channels") self.load(); else self.stop(); });
          if (AB.app.tab() === "channels") this.load();
        },
        stop: function () { if (this.timer) g.clearTimeout(this.timer); this.timer = 0; },
        load: function () {
          var self = this;
          self.stop();
          return AB.api.get("discovery").then(function (b) {
            void self.$store.app.i18n;
            self.on = !!(b && b.on);
            self.items = discoveryRows(b && b.items);
          }, function () { /* offline: the pill says so */ }).then(function () {
            if (AB.app.tab() === "channels" && !self.timer) self.timer = g.setTimeout(function () { self.timer = 0; self.load(); }, 15000);
          });
        },
        add: function (r) { AB.channels.draft(r.hz); },
        dismiss: function (r) {
          var self = this;
          self.busy = r.hz;
          AB.api.del("discovery/" + r.hz).then(function () { self.busy = 0; return self.load(); }, function () { self.busy = 0; });
        }
      };
    });

    Alpine.data("abPlan", function () {
      return {
        items: [],
        init: function () {
          var self = this;
          AB.channels.onChange(function () { self.sync(); });
          this.sync();
        },
        sync: function () {
          void this.$store.app.i18n;
          var next = planItems();
          if (JSON.stringify(next) !== JSON.stringify(this.items)) this.items = next;
        }
      };
    });

    Alpine.data("abChannelsTab", function () {
      return {
        rows: [], open: false, editing: null, busy: false, err: "", msg: "", confirmDel: false, ex: EXAMPLES,
        f: { freq: "118,1", name: "", prio: false, rec: true, mode: "am", sq: "auto", sqLevel: "", bw: "auto", bwCustom: 0,
          notch: "auto", nr: "light", nb: false, limiter: true, eq: false, watch: null, div: false, vad: "default", lat: "", lon: "", radius: "" },
        init: function () {
          var self = this;
          AB.channels.onChange(function () { self.syncRows(); });
          AB.channels.onDraft(function () { self.consume(); });
          // the form is shown only on request; leaving the tab closes it and drops the "Saved" line and any error
          AB.app.onTab(function (name) { if (name === "channels") self.consume(); else self.close(); });
          this.syncRows();
          this.reset();
        },
        syncRows: function () { mergeInto(this.rows, cards()); },
        // consume reads AB.channelDraft once (the spectrum click or the "+ Add channel" button)
        consume: function () {
          var dr = AB.channelDraft;
          if (!dr) return;
          AB.channelDraft = null;
          if (dr.channel && AB.channels.get(dr.channel)) { this.edit(dr.channel); return; }
          this.reset();
          if (dr.hz) this.f.freq = AB.freq.mhz(dr.hz, 3);
          this.open = true;
          this.reveal();
        },
        // reveal brings the form into view and puts the cursor in its first field (on a phone the form is far below the list)
        reveal: function () {
          var self = this;
          g.setTimeout(function () {
            var box = self.$refs.form, first = d.getElementById("freqIn");
            if (!box || box.offsetParent === null) return; // the tab is not shown
            try { box.scrollIntoView({ behavior: "smooth", block: "start" }); } catch (e) { box.scrollIntoView(true); }
            if (first) { try { first.focus({ preventScroll: true }); } catch (e) { first.focus(); } }
          }, 80);
        },

        newChannel: function () { this.reset(); this.open = true; this.reveal(); },
        close: function () { this.reset(); this.open = false; },
        reset: function () {
          this.editing = null; this.err = ""; this.msg = ""; this.confirmDel = false;
          this.f = { freq: "118,1", name: "", prio: false, rec: true, mode: "am", sq: "auto", sqLevel: "", bw: "auto", bwCustom: 0,
            notch: "auto", nr: "light", nb: false, limiter: true, eq: false, watch: null, div: false, vad: "default", lat: "", lon: "", radius: "" };
          if (AB.i18n.lang() === "en") this.f.freq = "118.1";
        },
        edit: function (id) {
          var c = AB.channels.get(id);
          if (!c) return;
          this.reset();
          this.editing = id;
          var dr = AB.channels.draftOf(c);
          dr.rec = AB.channels.recording(id);
          this.f = dr;
          this.open = true;
          this.reveal();
        },
        // the Emergency watch switch: the operator's choice, else what the frequency implies
        get watchChecked() {
          if (this.f.watch != null) return !!this.f.watch;
          var p = AB.freq.parse(this.f.freq);
          return !p.err && isGuard(p.hz);
        },
        restoreAdvanced: function () {
          var f = this.f;
          f.sq = "auto"; f.sqLevel = ""; f.bw = "auto"; f.bwCustom = 0; f.notch = "auto"; f.nr = "light";
          f.nb = false; f.limiter = true; f.eq = false; f.watch = null; f.div = false; f.vad = "default";
          if (f.mode === "sync") f.mode = "am";
        },
        pick: function (text) { this.f.freq = text; this.msg = ""; },
        // the parse line under the frequency box (the design's "parse" element)
        get parse() {
          void this.$store.app.i18n;
          var r = AB.freq.parse(this.f.freq), cls, text;
          if (r.err === "range") { cls = "err"; text = AB.t("edit.parse_range"); }
          else if (r.err) { cls = "err"; text = AB.t("edit.parse_err"); }
          else if (AB.freq.gridProblem(this.f.freq)) { cls = "err"; text = AB.t("edit.parse_grid"); }
          else {
            cls = AB.freq.inAirband(r.hz) ? "ok" : "wrn";
            text = r.d833 ? AB.t("edit.parse_833", { typed: String(this.f.freq).trim(), mhz: AB.freq.mhz(r.hz, 4) })
              : AB.t("edit.parse_ok", { mhz: AB.freq.mhz(r.hz, 3) });
            if (cls === "wrn") text += AB.t("edit.parse_out");
            var dup = AB.channels.dupNames(AB.channels.list(), r.hz, this.editing);
            if (dup) { cls = "wrn"; text += AB.t("edit.parse_dup", { names: dup }); } // a warning, never a block
          }
          return { cls: cls, text: text, bad: cls === "err" };
        },
        get sqHint() {
          void this.$store.app.i18n;
          var t = AB.t(SQ_HINT[this.f.sq] || SQ_HINT.auto);
          if (this.f.sq === "auto" && this.editing) {
            var l = AB.channels.liveOf(this.editing);
            if (l.noise != null && l.thr != null) t += AB.t("edit.sq_today", { noise: minus(num1(l.noise)), thr: num1(l.thr) });
          }
          return t;
        },
        // "Editing: Tower" / "New channel": the first line of the form, so it is clear what the fields belong to
        get title() {
          void this.$store.app.i18n;
          if (!this.editing) return AB.t("edit.title_new");
          var c = AB.channels.get(this.editing);
          return AB.t("edit.title_edit", { name: (c && (c.label || c.id)) || this.editing });
        },
        get customBw() { return this.f.bwCustom ? AB.t("edit.bw_custom", { n: num1(this.f.bwCustom / 1000) }) : ""; },
        fail: function (e) {
          var m = e && e.fields && e.fields.length ? e.fields.map(function (x) { return x.msg; }).join("; ") : (e && e.message) || "";
          this.err = AB.t("edit.err_save", { msg: m });
        },
        submit: function (listen) {
          var self = this, id = this.editing;
          if (self.busy) return;
          self.err = ""; self.msg = "";
          if (self.parse.bad) { self.err = self.parse.text; return; }
          self.busy = true;
          AB.channels.save(self.f, id).then(function (saved) {
            self.busy = false;
            var name = (saved && saved.label) || "";
            var done = AB.t("edit.saved", { name: name });
            self.close();
            if (listen && saved) { // the view moves to the spectrum: the confirmation floats over it
              AB.mixer.setListening(saved.id, true);
              AB.app.show("listen");
              toast(done);
            } else self.msg = done;
          }, function (e) { self.busy = false; self.fail(e); });
        },
        remove: function () {
          var self = this, id = self.editing;
          if (!id || self.busy) return;
          AB.channels.askRemove(id).then(function (done) { if (done) { self.close(); self.msg = AB.t("edit.deleted"); } });
        },
        // "Import rtl_airband.conf": a dry run first, then the user's confirmation, then the real import
        pickConf: function () { this.$refs.conf.click(); },
        importConf: function (ev) {
          var self = this, file = ev.target.files && ev.target.files[0];
          ev.target.value = "";
          if (!file) return;
          self.err = ""; self.msg = "";
          file.text().then(function (text) {
            return AB.api.post("import/rtl-airband", { conf: text, apply: false }).then(function (r) {
              var rep = r.report || {};
              var sum = AB.t("import.summary", { ch: (rep.channels || []).length, out: (rep.outputs || []).length, dev: (rep.devices || []).length });
              if (!g.confirm(sum)) return null;
              return AB.api.post("import/rtl-airband", { conf: text, apply: true }).then(function () {
                return reload();
              }).then(function () { self.msg = AB.t("import.done"); });
            });
          }).then(null, function (e) { self.err = e && e.status === 409 ? AB.t("import.nothing") : AB.t("import.err", { msg: (e && e.message) || "" }); });
        }
      };
    });
  }

  if (AB.app) AB.app.onStatus(onStatus);
  if (AB.events) AB.events.on(onEvent);
  d.addEventListener("alpine:init", function () { register(g.Alpine); });
})(window);
