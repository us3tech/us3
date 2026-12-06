"use strict";

// Shared by both tools' pages (docs/shared-webui-design.md §2): copying
// to the clipboard and settings that apply as they change. Loaded before
// the app's own script, which may call copyText.

// source is the text, or a promise of it: the nzblnk link is fetched on
// click, and Safari only keeps the click's permission to write across
// that wait when the clipboard is handed the promise itself.
function legacy(t) {
  const area = document.createElement("textarea");
  area.value = t;
  area.readOnly = true; // no keyboard pop-up on iOS
  area.style.position = "fixed";
  area.style.opacity = "0";
  document.body.append(area);
  area.select();
  area.setSelectionRange(0, t.length); // select() alone does not reach iOS
  const ok = document.execCommand("copy");
  area.remove();
  if (!ok) throw new Error("copy refused");
}

// The async API can still refuse (unfocused document, permission); the
// textarea route then gets a try, on plain http it is the only one.
function copyText(source) {
  const text = Promise.resolve(source);
  if (window.isSecureContext && navigator.clipboard) {
    const first = window.ClipboardItem && navigator.clipboard.write
      ? navigator.clipboard.write([new ClipboardItem({ "text/plain": text.then((t) => new Blob([t], { type: "text/plain" })) })])
      : text.then((t) => navigator.clipboard.writeText(t));
    return first.catch(() => text.then(legacy));
  }
  return text.then(legacy);
}

// A field's copy button (a copy button's text): shown only where the clipboard API exists.
(function () {
  for (const b of document.querySelectorAll("[data-copy]")) {
    if (!navigator.clipboard) continue;
    b.hidden = false;
    b.addEventListener("click", () => navigator.clipboard.writeText(document.querySelector(b.dataset.copy).value));
  }
})();

// Settings: a switch or a choice applies as it changes, typed fields keep
// their button (docs/web-design.md §4). Without script every card posts
// with its button as before.
(function () {
  // A card that failed renders the whole page again, which opens at its
  // top: the error further down would go unseen.
  const failed = document.querySelector('[role="alert"][data-error]');
  if (failed) failed.scrollIntoView({ block: "center" });
  for (const b of document.querySelectorAll("[data-autosave-hide]")) b.hidden = true;
  // The language applies when chosen with the pointer, but from the keyboard
  // only on Enter or on leaving the list: Chrome and Firefox fire change on
  // every arrow key, and the page would reload at the first step.
  const lang = document.querySelector("#language select[data-apply]");
  if (lang) {
    const initial = lang.value;
    const apply = () => { if (lang.value !== initial) lang.form.requestSubmit(); };
    let keyed = false;
    lang.addEventListener("pointerdown", () => { keyed = false; });
    lang.addEventListener("keydown", (e) => { if (e.key === "Enter") apply(); else keyed = true; });
    lang.addEventListener("change", () => { if (!keyed) apply(); });
    lang.addEventListener("blur", apply);
  }

  for (const form of document.querySelectorAll("form[data-autosave]")) {
    const out = form.querySelector("[data-status]");
    let timer;
    const say = (state, text) => {
      clearTimeout(timer);
      out.dataset.status = state;
      out.setAttribute("role", state === "error" ? "alert" : "status");
      out.textContent = text;
      if (state === "saved") timer = setTimeout(() => { out.dataset.status = ""; out.textContent = ""; }, 2000);
    };
    // The post carries only the switches' new state: a field typed but not
    // yet confirmed goes as it was loaded, so it stays unsaved.
    const body = () => {
      const b = new URLSearchParams();
      for (const el of form.elements) {
        if (!el.name || el.type === "submit") continue;
        if (el.type === "checkbox") {
          if (el.matches("[data-apply]") ? el.checked : el.defaultChecked) b.append(el.name, "on");
        } else b.append(el.name, el.defaultValue);
      }
      if (form.querySelector('button[name="action"][value="save"]')) b.set("action", "save");
      return b;
    };
    form.addEventListener("change", async (e) => {
      if (!e.target.matches("[data-apply]")) return;
      const boxes = [...form.querySelectorAll("[data-apply]")];
      const focused = form.contains(document.activeElement) ? document.activeElement.name : "";
      const sent = body();
      for (const b of boxes) b.disabled = true;
      try {
        // getAttribute: a button named "action" shadows form.action.
        const res = await fetch(form.getAttribute("action"), { method: "POST", body: sent });
        const doc = new DOMParser().parseFromString(await res.text(), "text/html");
        const fresh = doc.getElementById(form.id);
        if (!fresh) throw new Error("no settings page");
        // The answer shows what the system holds now; a refused switch
        // springs back with it.
        for (const b of boxes) {
          const there = fresh.querySelector(`[data-apply][name="${b.name}"]`);
          const field = b.closest(".field");
          if (there && field) field.replaceWith(document.importNode(there.closest(".field"), true));
        }
        const err = doc.querySelector("[data-error]");
        if (!res.ok || err) say("error", err ? err.textContent.trim() : form.dataset.failed);
        else say("saved", form.dataset.saved);
      } catch {
        e.target.checked = !e.target.checked;
        say("error", form.dataset.failed);
      } finally {
        for (const b of form.querySelectorAll("[data-apply]")) b.disabled = false;
        // Disabling and replacing drop the focus; a keyboard user stays on
        // the switch they flipped.
        if (focused) form.querySelector(`[data-apply][name="${focused}"]`)?.focus();
      }
    });
  }
})();

// Test connection: the result is shown in place. A page loaded again would
// empty the password field, which never carries the stored password, and a
// password typed but not yet saved would have to be typed again. Without
// script the test posts the card and the page comes back as before.
(function () {
  for (const form of document.querySelectorAll("form")) {
    const test = form.querySelector('button[name="action"][value="test"]');
    if (!test) continue;
    form.addEventListener("submit", async (e) => {
      // Enter in a field submits with the first button, which is the test.
      if (e.submitter !== test) return;
      e.preventDefault();
      const sent = new URLSearchParams(new FormData(form));
      sent.set("action", "test");
      const focused = document.activeElement === test;
      test.disabled = true;
      let out, problem = "";
      try {
        // getAttribute: a button named "action" shadows form.action.
        const res = await fetch(form.getAttribute("action"), { method: "POST", body: sent, headers: { Accept: "application/json" } });
        if ((res.headers.get("Content-Type") || "").startsWith("application/json")) out = await res.json();
        else problem = res.status === 401 ? "session" : "failed";
      } catch {
        problem = "failed";
      }
      test.disabled = false;
      // Disabling drops the focus; a keyboard user stays on the button.
      if (focused) test.focus();
      // A post of the form would load the page again and empty the password
      // field: what went wrong is said in the card, every field stays.
      if (problem) out = { error: problem, text: problem === "session" ? test.dataset.ended : test.dataset.failed };
      const el = document.createElement("div");
      el.textContent = out.text;
      if (out.error) {
        el.className = "alert alert-error";
        el.setAttribute("role", "alert");
        el.dataset.error = out.error;
      } else {
        el.className = out.answer === "ok" ? "alert" : "alert alert-warning";
        el.setAttribute("role", "status");
        el.dataset.answer = out.answer;
      }
      // turbine shows a refused form above the cards, outside the form.
      document.querySelector('main > [role="alert"][data-error]')?.remove();
      const before = form.querySelector("[data-answer]");
      for (const old of form.querySelectorAll("[data-error]")) old.remove();
      if (before) before.replaceWith(el);
      else test.closest(".row").before(el);
    });
  }
})();

// The throughput curve (docs/web-design.md §5.3): a new value enters from
// the right, the curve never rises above a measured one. data-tick is the
// time between samples, a second unless the page says otherwise.
(function () {
  const curveEl = document.getElementById("curve");
  if (!curveEl) return;
  const TICK = Number(curveEl.dataset.tick) || 1000;

  const W = 300, H = 56, N = 60, STEP = W / (N - 1);
  const g = document.getElementById("curve-g");
  const line = document.getElementById("curve-line");
  const area = document.getElementById("curve-area");
  const parse = (s) => (s || "").split(",").filter(Boolean).map(Number);

  // One point more than shown, kept beyond the RIGHT edge (§5.3): hist[i]
  // sits at i*STEP, so the newest value is at W+STEP, clipped by the SVG's
  // own viewBox until the transform below slides it into view. A spare
  // point on the left would leave a gap at the right edge for up to a
  // second.
  let values = parse(curveEl.dataset.samples);
  let hist = [values[0] || 0, ...values];
  let since = performance.now();
  const scaleOf = (v) => Math.max(Math.max(...v) * 1.15, 1e6); // as curveScale in curve.go
  let scale = scaleOf(hist), scaleTarget = scale;

  // Monotone cubic (Fritsch–Carlson): round, but never below zero or above
  // a value actually measured (§5.3).
  function smooth(pts) {
    const n = pts.length, dx = [], m = [], s = [];
    for (let i = 0; i < n - 1; i++) { dx[i] = pts[i + 1][0] - pts[i][0]; s[i] = (pts[i + 1][1] - pts[i][1]) / dx[i]; }
    m[0] = s[0]; m[n - 1] = s[n - 2];
    for (let i = 1; i < n - 1; i++) m[i] = s[i - 1] * s[i] <= 0 ? 0 : (s[i - 1] + s[i]) / 2;
    for (let i = 0; i < n - 1; i++) {
      if (s[i] === 0) { m[i] = m[i + 1] = 0; continue; }
      const a = m[i] / s[i], b = m[i + 1] / s[i], h = a * a + b * b;
      if (h > 9) { const k = 3 / Math.sqrt(h); m[i] = k * a * s[i]; m[i + 1] = k * b * s[i]; }
    }
    let d = `M${pts[0][0]} ${pts[0][1]}`;
    for (let i = 0; i < n - 1; i++) {
      const [x0, y0] = pts[i], [x1, y1] = pts[i + 1], h = dx[i];
      d += `C${x0 + h / 3} ${y0 + m[i] * h / 3} ${x1 - h / 3} ${y1 - m[i + 1] * h / 3} ${x1} ${y1}`;
    }
    return d;
  }
  const yOf = (v) => H - 2 - (v / scale) * (H - 8);

  function draw(now) {
    const p = Math.min(1, (now - since) / TICK);
    scale += (scaleTarget - scale) * 0.06;
    const d = smooth(hist.map((v, i) => [i * STEP, yOf(v)]));
    line.setAttribute("d", d);
    area.setAttribute("d", `${d}L${W + STEP} ${H}L0 ${H}Z`);
    g.setAttribute("transform", `translate(${(-p * STEP).toFixed(2)} 0)`);
  }

  const reduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
  function frame(now) { draw(now); if (!reduced) requestAnimationFrame(frame); }

  window.uiCurve = {
    // settle jumps straight to the new scale: tests look at one frame.
    update(v, settle) {
      hist = [values[0] || 0, ...v];
      values = v;
      since = performance.now();
      scaleTarget = scaleOf(hist);
      if (settle || reduced) { scale = scaleTarget; draw(since); }
    },
    peakY() { return yOf(Math.max(...hist)); },
  };
  requestAnimationFrame(frame);
})();
