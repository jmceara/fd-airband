/* Airband UI: the events socket (ws/events), shared by every view that shows live state.
 *
 *   AB.events.on(fn)      fn(frame) for every JSON frame: {t:"lvl",dev,ch:{id:[levelDb,snrDb,open]}},
 *                         {t:"sq",ch,open,...}, {t:"plan",plan}, {t:"dev",dev,state}
 *   AB.events.connected() true while the socket is open
 *
 * The socket is open only while the Listen or Activity tab (the keyword alerts) is shown in a visible page by a signed-in user (the engine
 * computes levels only while somebody watches). It reconnects with exponential back-off (1 s to 10 s).
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var hooks = [];
  var ws = null;
  var timer = 0;
  var delay = 1000;
  var open = false;

  function wanted() {
    return !!(AB.app && AB.app.signedIn() && (AB.app.tab() === "listen" || AB.app.tab() === "activity") && !d.hidden);
  }
  function close() {
    if (timer) g.clearTimeout(timer);
    timer = 0;
    if (ws) {
      var s = ws;
      ws = null;
      s.onclose = s.onmessage = s.onopen = s.onerror = null;
      try { s.close(); } catch (e) { /* already closed */ }
    }
    if (open) { open = false; emit({ t: "closed" }); }
  }
  function emit(f) {
    for (var i = 0; i < hooks.length; i++) {
      try { hooks[i](f); } catch (e) { /* a view's error must not stop the others */ }
    }
  }
  function connect() {
    timer = 0;
    if (!wanted() || ws) return;
    var s = new g.WebSocket(AB.api.wsUrl("ws/events"));
    ws = s;
    s.onopen = function () { open = true; delay = 1000; emit({ t: "opened" }); };
    s.onmessage = function (e) {
      if (typeof e.data !== "string") return;
      var f;
      try { f = JSON.parse(e.data); } catch (x) { return; }
      if (f && f.t) emit(f);
    };
    s.onclose = function () {
      ws = null;
      if (open) { open = false; emit({ t: "closed" }); }
      if (wanted() && !timer) {
        timer = g.setTimeout(connect, delay);
        delay = Math.min(delay * 2, 10000);
      }
    };
    s.onerror = function () { /* onclose follows */ };
  }
  function refresh() {
    if (wanted()) { if (!ws && !timer) connect(); } else close();
  }

  AB.events = {
    on: function (fn) { hooks.push(fn); },
    connected: function () { return open; }
  };
  if (AB.app) {
    AB.app.onTab(refresh);
    d.addEventListener("visibilitychange", refresh);
    d.addEventListener("ab:session", refresh);
  }
})(window);
