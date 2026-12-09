/* Airband UI: shell (header, tabs, Advanced switch, theme), login and the live status line.
 *
 * Structure and behaviour:
 * tabs with aria-selected, "Advanced mode" as body.advanced remembered per browser, theme button. The local UI state
 * (tab, Advanced, login form, status pill) lives in the Alpine store "app" (Alpine for local state only); the
 * data (GET auth, GET status) is fetched here with plain code and pushed into that store.
 *
 *   AB.app.onTab(fn)      fn(name) runs whenever a tab is shown (also once for the first tab)
 *   AB.app.onStatus(fn)   fn(statusBody) runs after every successful poll of GET status
 *   AB.app.show(name)     switches tab
 *   AB.app.advanced()     true while Advanced mode is on
 *   AB.app.tab()          name of the tab shown (live sockets run only on "listen")
 *   AB.app.listenPage(lp) the Listen page layout of the configuration (listen_page): channel columns on a wide screen
 *                         (0 = by width, 2, 3) and the phone layout ("list" = compact list + bottom sheet, else cards)
 *   AB.app.signedIn()     true while the app (not the login screen) is shown; "ab:session" fires on the
 *                         document when the login screen takes over (live sockets close themselves)
 *   embed mode            ?embed=1 hides the header (the host page provides its own); ?theme=light|dark
 *                         and ?lang=en|pt|es follow the host dashboard
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var TABS = ["listen", "channels", "activity", "devices", "outputs", "settings"];
  var POLL_MS = 2000;

  var tabHooks = [];
  var statusHooks = [];
  var authState = null;
  var pollTimer = 0;
  var authRetry = 0;
  var inApp = false;
  var inflight = false;
  var lastPoll = 0;

  // st is the state the page binds to. Before Alpine starts it is a plain object; Alpine.store() then replaces it
  // with the reactive version, which is the one every later write must go through.
  var st = {
    tab: "listen", adv: false, embed: false, view: "boot", loginMode: "login",
    statusCls: "", statusText: "", shareNote: "", shareRed: false, cpuShown: false, cpuText: "", logoutShown: false, i18n: 0, wizard: false, phSpec: true,
    listenCols: 0, phoneList: false,
    show: function (name) { show(name); },
    tabKey: function (e) { tabKey(e); },
    togglePhSpec: function () { st.phSpec = !st.phSpec; AB.lsSet("ab-ph-spec", st.phSpec ? "1" : "0"); },
    saveAdv: function () { AB.lsSet("ab-adv", st.adv ? "1" : "0"); },
    toggleTheme: function () { toggleTheme(); },
    logout: function () { logout(); }
  };

  function applyTheme(v) {
    if (v === "light" || v === "dark") d.documentElement.setAttribute("data-theme", v);
  }
  function toggleTheme() {
    var r = d.documentElement, cur = r.getAttribute("data-theme");
    var dark = cur ? cur === "dark" : g.matchMedia("(prefers-color-scheme: dark)").matches;
    var next = dark ? "light" : "dark";
    r.setAttribute("data-theme", next);
    AB.lsSet("ab-theme", next);
  }

  // followHost: inside a host application (?embed=1, same origin) the panel wears the dashboard's theme, now and whenever the user
  // switches it. The host has more themes than light and dark: the one in use is classified by the luminance of its page
  // background. Nothing is remembered here; standalone keeps its own choice. The spectrum and the waterfall are dark in both.
  function followHost() {
    var p;
    try { p = g.parent; if (!p || p === g) return; void p.document.body; } catch (e) { return; }
    // lum: relative luminance (0..1) of a CSS colour written as #rgb, #rrggbb or rgb()/rgba(); null when it is not one of those
    function lum(css) {
      css = String(css || "").trim();
      var r, gr, b, m = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(css);
      if (m) {
        var h = m[1].length === 3 ? m[1].replace(/./g, "$&$&") : m[1];
        r = parseInt(h.slice(0, 2), 16); gr = parseInt(h.slice(2, 4), 16); b = parseInt(h.slice(4, 6), 16);
      } else {
        m = /^rgba?\(\s*(\d+)[ ,]+(\d+)[ ,]+(\d+)(?:[ ,/]+([\d.]+))?/.exec(css);
        if (!m || (m[4] !== undefined && +m[4] === 0)) return null;
        r = +m[1]; gr = +m[2]; b = +m[3];
      }
      return (0.2126 * r + 0.7152 * gr + 0.0722 * b) / 255;
    }
    function sync() {
      try {
        // the theme's --bg token is already the new colour when the attribute changes (the painted background may still be fading)
        var cs = p.getComputedStyle(p.document.body), l = lum(cs.getPropertyValue("--bg"));
        if (l === null) l = lum(cs.backgroundColor);
        if (l !== null) d.documentElement.setAttribute("data-theme", l < 0.5 ? "dark" : "light");
      } catch (e) { /* the parent went away */ }
    }
    sync();
    try {
      var mo = new g.MutationObserver(sync), o = { attributes: true, attributeFilter: ["data-theme", "class", "style"] };
      mo.observe(p.document.documentElement, o);
      mo.observe(p.document.body, o);
    } catch (e) { /* no observer: the theme is read once */ }
  }

  /* ---------- tabs ---------- */
  function show(name) {
    if (TABS.indexOf(name) < 0) name = "listen";
    st.tab = name;
    try { g.sessionStorage.setItem("ab-tab", name); } catch (e) { /* storage may be blocked */ }
    tabHooks.forEach(function (fn) { fn(name); });
  }
  function tabKey(e) {
    var i = TABS.indexOf(st.tab), step = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
    if (e.key === "Home") step = -i;
    if (e.key === "End") step = TABS.length - 1 - i;
    if (!step) return;
    e.preventDefault();
    var n = TABS[(i + step + TABS.length) % TABS.length];
    show(n);
    var b = d.getElementById("t-" + n);
    if (b) b.focus();
  }
  function firstTab() {
    var n = "listen";
    try { n = g.sessionStorage.getItem("ab-tab") || n; } catch (e) { /* storage may be blocked */ }
    return TABS.indexOf(n) >= 0 ? n : "listen";
  }

  /* ---------- status line (GET status, polled, served from memory) ---------- */
  function setPill(cls, text) {
    st.statusCls = cls;
    st.statusText = text;
  }
  // rfAlarm names the first dongle or channel whose noise floor rose (RF health), or "".
  function rfAlarm(devs, chs) {
    var i;
    for (i = 0; i < devs.length; i++) if (devs[i].rf && devs[i].rf.alarm) return devs[i].id;
    for (i = 0; i < chs.length; i++) if (chs[i].rf && chs[i].rf.alarm) return chs[i].id;
    return "";
  }
  function renderStatus(s) {
    var eng = (s && s.engine) || {};
    var devs = eng.devices || [], chs = eng.channels || [];
    var running = devs.some(function (x) { return x.state === "running"; });
    if (running) setPill("ok", chs.length === 1 ? AB.t("status.receiving_one") : AB.t("status.receiving", { n: chs.length }));
    else setPill("warn", AB.t(devs.length ? "status.waiting" : "status.no_device"));
    var noisy = rfAlarm(devs, chs);
    if (running && noisy) setPill("warn", AB.t("status.rf_alarm", { name: noisy }));
    var load = 0;
    devs.forEach(function (x) { load += (x.load && x.load.total) || 0; });
    var shared = (s && s.shared) || [];
    var turns = shared.filter(function (u) { return u.mode === "time-shared"; });
    st.shareRed = turns.length > 0; // taking turns costs the guest most of its messages: permanent and red
    var pct = Math.round(100 * Math.min.apply(null, turns.map(function (u) { return u.fraction || 0; })));
    var bands = Math.max.apply(null, [1].concat(turns.map(function (u) { return u.windows || 1; })));
    st.shareNote = turns.length
      ? AB.t("share.timeshared", { names: turns.map(function (u) { return u.name; }).join(", "), pct: pct }) +
        (bands > 1 ? " " + AB.t("share.timeshared_bands", { n: bands, each: Math.round(pct / bands) }) : "")
      : shared.length ? AB.t("share.notice", { names: shared.map(function (u) { return u.name; }).join(", ") }) : "";
    st.cpuShown = running;
    st.cpuText = AB.t("status.cpu", { n: Math.round(load * 100) });
    statusHooks.forEach(function (fn) {
      try { fn(s); } catch (e) { /* a view's error must not stop the others, nor the next poll */ }
    });
  }
  function poll() {
    pollTimer = 0;
    if (!inApp || inflight) return;
    if (d.hidden) { schedule(); return; }
    inflight = true;
    lastPoll = Date.now();
    var done = function () { inflight = false; schedule(); };
    // whatever happens (a view that throws, a network error) the next poll is scheduled: the live data never freezes
    AB.api.get("status").then(function (s) {
      try { renderStatus(s); } catch (e) { /* the status line keeps its last text */ }
    }, function (e) {
      if (e && e.status === 401) return; // the login screen takes over
      setPill("bad", AB.t("status.offline"));
      st.cpuShown = false;
    }).then(done, done);
  }
  function schedule() {
    if (inApp && !pollTimer) pollTimer = g.setTimeout(poll, POLL_MS);
  }
  // watchdog: a poll that never answered (a phone that slept, a socket that hung) must not stop the page for good
  function watchdog() {
    if (!inApp || d.hidden) return;
    var now = Date.now();
    if (inflight && now - lastPoll > 15000) inflight = false;
    if (!inflight && !pollTimer) poll();
  }
  function stopPolling() {
    inApp = false;
    inflight = false;
    if (pollTimer) g.clearTimeout(pollTimer);
    pollTimer = 0;
  }

  /* ---------- login (standalone) ---------- */
  function showLogin(m) {
    stopPolling();
    d.dispatchEvent(new g.CustomEvent("ab:session"));
    st.loginMode = m;
    st.view = "login";
    st.logoutShown = false;
    d.dispatchEvent(new g.CustomEvent("ab:login-shown"));
  }
  function logout() {
    AB.api.post("auth/logout").then(null, function () { /* the cookie is gone either way */ }).then(function () {
      return checkAuth();
    });
  }
  function byteLen(s) { return new g.TextEncoder().encode(s).length; }

  // login submits the form of the "abLogin" component; it resolves with an error text ("" = signed in).
  function login(pw, pw2) {
    var setup = st.loginMode === "setup";
    if (setup) {
      var n = byteLen(pw);
      if (n < 8 || n > 72) return Promise.resolve(AB.t("auth.err_weak"));
      if (pw !== pw2) return Promise.resolve(AB.t("auth.err_mismatch"));
    } else if (!pw) {
      return Promise.resolve(AB.t("auth.err_bad_password"));
    }
    return AB.api.post(setup ? "auth/setup" : "auth/login", { password: pw }).then(function () {
      return checkAuth().then(function () { return ""; });
    }, function (e) {
      var key = { bad_password: "auth.err_bad_password", too_many_attempts: "auth.err_throttled",
        weak_password: "auth.err_weak", already_set: "auth.err_already_set" }[e.code];
      if (e.code === "already_set") checkAuth();
      return key ? AB.t(key) : AB.t("auth.err_generic", { msg: e.message });
    });
  }

  /* ---------- boot ---------- */
  function enterApp() {
    st.view = "app";
    st.logoutShown = !!(authState && authState.enabled);
    if (!inApp) {
      inApp = true;
      setPill("", AB.t("status.connecting"));
      show(firstTab());
      poll();
      if (AB.config) AB.config.get().then(null, function () { /* offline: the default layout stays */ });
    }
  }
  function listenPage(lp) {
    lp = lp || {};
    st.listenCols = lp.columns === 2 || lp.columns === 3 ? lp.columns : 0;
    st.phoneList = lp.phone === "list";
  }

  // checkAuth asks GET auth and shows the login screen or the app. When the server cannot be reached the app
  // is shown with the "offline" pill and the check is retried.
  function checkAuth() {
    if (authRetry) g.clearTimeout(authRetry);
    authRetry = 0;
    return AB.api.get("auth").then(function (a) {
      authState = a;
      if (a.enabled && (a.setup_required || !a.logged_in)) showLogin(a.setup_required ? "setup" : "login");
      else enterApp();
    }, function () {
      authState = null;
      enterApp();
      setPill("bad", AB.t("status.offline"));
      authRetry = g.setTimeout(checkAuth, 5000);
    });
  }

  function boot() {
    g.setInterval(watchdog, 5000);
    d.addEventListener("visibilitychange", watchdog);
    d.addEventListener("ab:unauthorized", function () { if (inApp) checkAuth(); });
    AB.i18n.init().then(null, function () { /* English texts stay in the HTML */ }).then(function () {
      st.i18n++; // every $t() binding runs again with the loaded texts
      return checkAuth();
    });
  }

  AB.app = {
    onTab: function (fn) { tabHooks.push(fn); },
    onStatus: function (fn) { statusHooks.push(fn); },
    show: show,
    advanced: function () { return !!st.adv; },
    tab: function () { return st.tab; },
    signedIn: function () { return inApp; },
    listenPage: listenPage,
    login: login
  };

  // the early, non-reactive part: theme, Advanced and embed mode are applied before the first paint
  // inside a host application (?embed=1&theme=dark) the dashboard's theme wins and is not remembered
  applyTheme((/[?&]theme=(light|dark)(&|$)/.exec(g.location.search) || [])[1] || AB.lsGet("ab-theme"));
  st.adv = AB.lsGet("ab-adv") === "1";
  st.phSpec = AB.lsGet("ab-ph-spec") !== "0"; // the compact spectrum above the phone Scanner
  st.embed = /(^|[?&])embed=1(&|$)/.test(g.location.search);
  st.tab = firstTab();
  if (st.embed) followHost();

  d.addEventListener("alpine:init", function () {
    g.Alpine.store("app", st);
    st = g.Alpine.store("app");
    // $t("key", {n: 3}): AB.t that re-evaluates when the language has loaded
    g.Alpine.magic("t", function () {
      return function (key, params) { void st.i18n; return AB.t(key, params); };
    });
    g.Alpine.data("abLogin", function () {
      return {
        pw: "", pw2: "", show: false, err: "", busy: false,
        get title() { void st.i18n; return AB.t(st.loginMode === "setup" ? "auth.setup_title" : "auth.login_title"); },
        get hint() { void st.i18n; return AB.t(st.loginMode === "setup" ? "auth.setup_hint" : "auth.login_hint"); },
        get button() { void st.i18n; return AB.t(st.loginMode === "setup" ? "auth.setup_button" : "auth.login_button"); },
        get eyeLabel() { void st.i18n; return AB.t(this.show ? "auth.hide_password" : "auth.show_password"); },
        init: function () {
          var self = this;
          d.addEventListener("ab:login-shown", function () {
            self.pw = ""; self.pw2 = ""; self.err = "";
            self.$nextTick(function () { self.$refs.pw.focus(); });
          });
        },
        submit: function () {
          var self = this;
          if (self.busy) return;
          self.busy = true;
          login(self.pw, self.pw2).then(function (msg) {
            self.err = msg;
            if (!msg) { self.pw = ""; self.pw2 = ""; }
            self.busy = false;
          });
        }
      };
    });
  });

  if (d.readyState === "loading") d.addEventListener("DOMContentLoaded", boot);
  else boot();
})(window);
