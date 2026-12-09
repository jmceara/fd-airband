/* Airband UI: the confirmation dialog every tab uses (one <dialog id="askDlg"> in the page).
 *
 *   AB.ask({title, body, yes, danger, alt, no})   Promise of "yes", "alt" or "" (cancelled, closed with Esc, or no dialog)
 *
 * body is plain text, or {html} built by the caller with escaped values. A destructive question (danger) puts the focus
 * on Cancel, so Enter never answers it; without a dialog element nothing is ever confirmed.
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var pending = null;

  function $(id) { return d.getElementById ? d.getElementById(id) : null; }

  function finish(v) {
    var dlg = $("askDlg"), p = pending;
    pending = null;
    if (dlg && dlg.open) dlg.close();
    if (p) p(v);
  }

  AB.ask = function (o) {
    var dlg = $("askDlg");
    if (!dlg || !dlg.showModal) return Promise.resolve("");
    if (pending) finish("");
    $("askTitle").textContent = o.title || "";
    var body = $("askBody");
    if (o.body && o.body.html !== undefined) body.innerHTML = o.body.html; else body.textContent = o.body || "";
    var yes = $("askYes"), alt = $("askAlt");
    yes.hidden = !o.yes;
    yes.textContent = o.yes || "";
    yes.className = "btn sm " + (o.danger ? "danger" : "primary");
    alt.hidden = !o.alt;
    alt.textContent = o.alt || "";
    $("askNo").textContent = o.no || AB.t("ask.cancel");
    return new Promise(function (resolve) {
      pending = resolve;
      dlg.showModal();
      (o.danger || !o.yes ? $("askNo") : yes).focus();
    });
  };

  d.addEventListener("DOMContentLoaded", function () {
    var dlg = $("askDlg");
    if (!dlg) return;
    $("askNo").addEventListener("click", function () { finish(""); });
    $("askYes").addEventListener("click", function () { finish("yes"); });
    $("askAlt").addEventListener("click", function () { finish("alt"); });
    dlg.addEventListener("cancel", function (e) { e.preventDefault(); finish(""); });
    dlg.addEventListener("close", function () { if (pending) finish(""); });
  });
})(window);
