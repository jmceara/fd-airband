/* Airband UI: translations (en, pt, es).
 *
 * Static text is bound with data-i18n="key" (textContent), data-i18n-aria="key" (aria-label),
 * data-i18n-title="key" and data-i18n-placeholder="key". Text built by script calls AB.t('key', {n: 3}).
 * Placeholders are written {name}. English is the authority and the fallback; the three locale files must
 * have identical keys (web_test.go enforces it).
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var SUPPORTED = ["en", "pt", "es"];
  var LS_KEY = "ab-lang";
  var dict = {};
  var fallback = {};
  var current = "en";

  // dir is the directory of the page (always ends with "/"). Assets and API routes are resolved against it, so
  // the same files work at "/" (standalone) and under "/airband/" (inside a host application).
  AB.dir = (function () {
    var p = g.location.pathname;
    if (p.charAt(p.length - 1) !== "/") p = p.replace(/[^/]*$/, "");
    return g.location.origin + p;
  })();

  function lsGet(k) {
    try { return g.localStorage.getItem(k); } catch (e) { return null; }
  }
  function lsSet(k, v) {
    try { g.localStorage.setItem(k, v); } catch (e) { /* storage may be blocked */ }
  }
  AB.lsGet = lsGet;
  AB.lsSet = lsSet;

  function norm(code) {
    var c = String(code || "").toLowerCase().slice(0, 2);
    return SUPPORTED.indexOf(c) >= 0 ? c : "";
  }

  // pickLang: ?lang=, then the remembered choice, then the browser languages, then English.
  function pickLang() {
    var q = "";
    try { q = new URLSearchParams(g.location.search).get("lang") || ""; } catch (e) { /* old browser */ }
    var l = norm(q);
    if (l) { lsSet(LS_KEY, l); return l; }
    l = norm(lsGet(LS_KEY));
    if (l) return l;
    var nav = g.navigator.languages && g.navigator.languages.length ? g.navigator.languages : [g.navigator.language];
    for (var i = 0; i < nav.length; i++) {
      l = norm(nav[i]);
      if (l) return l;
    }
    return "en";
  }

  function load(lang) {
    return g.fetch(AB.dir + "locales/" + lang + ".json", { credentials: "same-origin" }).then(function (r) {
      if (!r.ok) throw new Error("locale " + lang + ": HTTP " + r.status);
      return r.json();
    });
  }

  // t returns the text for key in the current language ("{name}" replaced from params), the English text when
  // the language lacks it, or the key itself.
  function t(key, params) {
    var s = dict[key];
    if (s == null) s = fallback[key];
    if (s == null) return key;
    if (!params) return s;
    return s.replace(/\{(\w+)\}/g, function (m, k) { return params[k] != null ? String(params[k]) : m; });
  }

  var BINDINGS = [
    ["data-i18n", function (el, s) { el.textContent = s; }],
    ["data-i18n-aria", function (el, s) { el.setAttribute("aria-label", s); }],
    ["data-i18n-title", function (el, s) { el.setAttribute("title", s); }],
    ["data-i18n-placeholder", function (el, s) { el.setAttribute("placeholder", s); }]
  ];

  // apply translates every bound node under root (default: the document).
  function apply(root) {
    root = root || g.document;
    BINDINGS.forEach(function (b) {
      var nodes = root.querySelectorAll("[" + b[0] + "]");
      for (var i = 0; i < nodes.length; i++) b[1](nodes[i], t(nodes[i].getAttribute(b[0])));
    });
  }

  // init loads English (fallback) and the chosen language, sets <html lang> and the page title.
  function init() {
    current = pickLang();
    var en = load("en");
    var cur = current === "en" ? en : load(current);
    return Promise.all([en, cur]).then(function (r) {
      fallback = r[0];
      dict = r[1];
      g.document.documentElement.setAttribute("lang", current);
      g.document.title = t("app.title");
      apply();
    });
  }

  AB.t = t;
  AB.i18n = { init: init, apply: apply, lang: function () { return current; }, supported: SUPPORTED };
})(window);
