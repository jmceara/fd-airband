/* FD Airband: the page anybody without a session is given. It has no part of the application in it; the server
 * chooses the mode (data-mode on <body>: "login" or "setup") before it sends the page, and a successful answer
 * reloads, so the server sends the application. */
(function () {
  "use strict";
  var T = {
    en: { signin: "Sign in", first: "First use: choose a password", pw: "Password", again: "Repeat the password",
      save: "Save and sign in", text: "Choose the administrator password of this installation (8 characters or more).",
      bad: "Wrong password.", short: "The password needs 8 to 72 characters.", mismatch: "The two passwords differ.",
      many: "Too many attempts. Wait a few minutes.", failed: "It did not work. Try again." },
    pt: { signin: "Entrar", first: "Primeiro uso: escolha uma senha", pw: "Senha", again: "Repita a senha",
      save: "Salvar e entrar", text: "Escolha a senha de administrador desta instalação (8 caracteres ou mais).",
      bad: "Senha incorreta.", short: "A senha precisa ter de 8 a 72 caracteres.", mismatch: "As duas senhas são diferentes.",
      many: "Tentativas demais. Aguarde alguns minutos.", failed: "Não funcionou. Tente de novo." },
    es: { signin: "Entrar", first: "Primer uso: elija una contraseña", pw: "Contraseña", again: "Repita la contraseña",
      save: "Guardar y entrar", text: "Elija la contraseña de administrador de esta instalación (8 caracteres o más).",
      bad: "Contraseña incorrecta.", short: "La contraseña necesita de 8 a 72 caracteres.", mismatch: "Las dos contraseñas son distintas.",
      many: "Demasiados intentos. Espere unos minutos.", failed: "No funcionó. Inténtelo de nuevo." }
  };
  var d = document, lang = (navigator.language || "en").slice(0, 2), t = T[lang] || T.en;
  var setup = d.body.getAttribute("data-mode") === "setup";
  d.documentElement.lang = T[lang] ? lang : "en";
  function $(id) { return d.getElementById(id); }
  $("title").textContent = setup ? t.first : t.signin;
  $("pwLabel").textContent = t.pw;
  $("go").textContent = setup ? t.save : t.signin;
  $("pw").setAttribute("autocomplete", setup ? "new-password" : "current-password");
  if (setup) {
    $("text").textContent = t.text; $("text").hidden = false;
    $("pw2Label").textContent = t.again; $("pw2Label").hidden = false; $("pw2").hidden = false;
  }
  function say(m) { $("err").textContent = m; $("err").hidden = !m; }
  $("f").addEventListener("submit", function (e) {
    e.preventDefault();
    var p = $("pw").value;
    if (setup) {
      if (p.length < 8) return say(t.short);
      if (p !== $("pw2").value) return say(t.mismatch);
    }
    say(""); $("go").disabled = true;
    fetch("api/v1/airband/auth/" + (setup ? "setup" : "login"), {
      method: "POST", credentials: "same-origin",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify({ password: p })
    }).then(function (r) {
      if (r.ok) { location.reload(); return; }
      return r.json().then(function (j) { return j; }, function () { return {}; }).then(function (j) {
        $("go").disabled = false;
        if (j.error === "already_set" || j.error === "setup_required") { location.reload(); return; }
        say(t[{ bad_password: "bad", weak_password: "short", too_many_attempts: "many" }[j.error] || "failed"]);
      });
    }, function () { $("go").disabled = false; say(t.failed); });
  });
})();
