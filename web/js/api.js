/* Airband UI: HTTP client for /api/v1/airband/.
 *
 * Every call is relative to the page directory (AB.dir), so it works at "/" and under "/airband/". JSON in,
 * JSON out. A failed call rejects with an Error that carries status, code (the API's "error" field), message
 * and fields (validation errors). A 401 also fires "ab:unauthorized" on the document: the app answers by
 * showing the login screen.
 *
 * Embedded in a host (?embed=1) the page is an iframe of the host dashboard, which keeps its JWT in this origin's
 * per-tab session store ("jwt_token"): every request then carries it as a Bearer header and every WebSocket as ?token=
 * (browsers cannot set headers on a WebSocket), and a 401 sends the whole window to the host's login page.
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var PREFIX = "api/v1/airband/";

  function url(path) { return AB.dir + PREFIX + path; }

  var EMBED = /(^|[?&])embed=1(&|$)/.test(g.location.search);

  // hostToken is the host dashboard's JWT, or "" (standalone, no auth, storage blocked).
  function hostToken() {
    if (!EMBED) return "";
    try { return g.sessionStorage.getItem("jwt_token") || ""; } catch (e) { return ""; }
  }

  function hostLogin() {
    try { (g.parent && g.parent !== g ? g.parent : g).location.replace("/login.html"); } catch (e) { g.location.replace("/login.html"); }
  }

  function fail(status, body) {
    var e = new Error((body && (body.message || body.error)) || "HTTP " + status);
    e.status = status;
    e.code = (body && body.error) || "";
    e.fields = (body && body.fields) || null;
    return e;
  }

  // call performs one request and resolves with the decoded JSON (null for 204 or an empty body). raw = {type, text}: a
  // text body of that Content-Type, and/or (text true) the answer as text (a CSV file) instead of JSON.
  function call(method, path, body, raw) {
    var opt = { method: method, credentials: "same-origin", headers: { Accept: raw && raw.text ? "*/*" : "application/json" } };
    var tok = hostToken();
    if (tok) opt.headers.Authorization = "Bearer " + tok;
    if (body !== undefined && raw && raw.type) {
      opt.headers["Content-Type"] = raw.type;
      opt.body = body;
    } else if (body !== undefined) {
      opt.headers["Content-Type"] = "application/json";
      opt.body = JSON.stringify(body);
    }
    return g.fetch(url(path), opt).then(function (r) {
      return r.text().then(function (txt) {
        var data = null;
        if (txt && !(raw && raw.text && r.ok)) {
          try { data = JSON.parse(txt); } catch (e) { data = null; }
        }
        if (!r.ok) {
          if (r.status === 401) {
            if (EMBED) { hostLogin(); throw fail(r.status, data); }
            g.document.dispatchEvent(new g.CustomEvent("ab:unauthorized", { detail: data }));
          }
          throw fail(r.status, data);
        }
        return raw && raw.text ? txt : data;
      });
    });
  }

  AB.api = {
    url: url,
    // wsUrl turns a route into a ws:// or wss:// address (spectrum, audio and events sockets).
    wsUrl: function (path) {
      var tok = hostToken();
      if (tok) path += (path.indexOf("?") < 0 ? "?" : "&") + "token=" + encodeURIComponent(tok);
      return url(path).replace(/^http/, "ws");
    },
    // mediaUrl: a route for a media element, which cannot set headers either
    mediaUrl: function (path) {
      var tok = hostToken();
      if (tok) path += (path.indexOf("?") < 0 ? "?" : "&") + "token=" + encodeURIComponent(tok);
      return url(path);
    },
    get: function (path) { return call("GET", path); },
    post: function (path, body) { return call("POST", path, body === undefined ? {} : body); },
    put: function (path, body) { return call("PUT", path, body); },
    del: function (path) { return call("DELETE", path); },
    // getText: the answer as text (a CSV download); postText: a text body (a CSV file) with its Content-Type, JSON answer
    getText: function (path) { return call("GET", path, undefined, { text: true }); },
    postText: function (path, text, type) { return call("POST", path, text, { type: type || "text/csv; charset=utf-8" }); }
  };
})(window);
