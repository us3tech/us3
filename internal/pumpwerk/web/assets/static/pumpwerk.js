"use strict";

// What only pmpwrk's pages need on top of ui.js. Every page works without
// it (docs/pumpwerk-ui-design.md §1): the lists are links and forms, and
// the page shows the state as of loading.

const live = (() => {
  const el = document.createElement("span");
  el.className = "sr-only";
  el.setAttribute("role", "status");
  document.body.append(el);
  return el;
})();

// The queue: drag a row by its handle, or move it with the arrow keys on
// the handle. The ↑/↓ forms are what works without script.
function wireQueue(root) {
  const list = root.querySelector("[data-queue]");
  if (!list) return;
  for (const a of list.querySelectorAll("[data-arrows]")) a.hidden = true;
  for (const h of list.querySelectorAll("[data-handle]")) {
    h.hidden = false;
    h.closest("li.job").draggable = true;
  }
  let dragged = null;
  function send(li) {
    const pos = [...list.children].indexOf(li);
    list.querySelectorAll("li.job .pos").forEach((p, i) => { p.textContent = i + 1; });
    live.textContent = list.dataset.moved.replace("%d", pos + 1);
    // A job that started or ended meanwhile is no longer where it was; the
    // server's order wins.
    fetch(`/jobs/${encodeURIComponent(li.dataset.id)}/move`, { method: "POST", body: new URLSearchParams({ pos }) })
      .then((r) => { if (!r.ok || r.url.includes("notice=")) refresh(); }, refresh);
  }
  list.addEventListener("dragstart", (e) => {
    dragged = e.target.closest("li.job");
    if (!dragged) return;
    dragged.classList.add("dragging");
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", dragged.dataset.id);
  });
  list.addEventListener("dragover", (e) => {
    if (!dragged) return;
    e.preventDefault();
    const over = e.target.closest("li.job");
    if (!over || over === dragged) return;
    const box = over.getBoundingClientRect();
    over[e.clientY > box.top + box.height / 2 ? "after" : "before"](dragged);
  });
  list.addEventListener("drop", (e) => e.preventDefault());
  list.addEventListener("dragend", () => {
    if (!dragged) return;
    const li = dragged;
    dragged = null;
    li.classList.remove("dragging");
    send(li);
  });
  list.addEventListener("keydown", (e) => {
    const handle = e.target.closest("[data-handle]");
    if (!handle || (e.key !== "ArrowUp" && e.key !== "ArrowDown")) return;
    e.preventDefault();
    const li = handle.closest("li.job");
    const other = e.key === "ArrowUp" ? li.previousElementSibling : li.nextElementSibling;
    if (!other) return;
    if (e.key === "ArrowUp") other.before(li); else other.after(li);
    handle.focus();
    send(li);
  });
}

// The copy menu of a finished upload (docs/pumpwerk-ui-design.md §5): link
// and token are fetched on the click, never written into the page.
const timers = new WeakMap();
function tell(menu, ok) {
  const card = menu.closest("[data-copied]");
  const button = menu.querySelector("summary");
  const label = button.getAttribute("aria-label");
  const msg = ok ? card.dataset.copied : card.dataset.failed;
  clearTimeout(timers.get(menu));
  menu.querySelector("[data-icon]").hidden = ok;
  menu.querySelector("[data-done]").hidden = !ok;
  button.title = msg;
  live.textContent = msg;
  timers.set(menu, setTimeout(() => {
    menu.querySelector("[data-icon]").hidden = false;
    menu.querySelector("[data-done]").hidden = true;
    button.title = label;
    live.textContent = "";
  }, 1500));
}

function wireCopy(root) {
  for (const menu of root.querySelectorAll("[data-copymenu]")) {
    menu.hidden = false;
    menu.addEventListener("click", (e) => {
      if (e.target.closest("a.menu-item")) { menu.open = false; return; }
      const item = e.target.closest("button[data-copy-job]");
      if (!item) return;
      menu.open = false;
      menu.querySelector("summary").focus();
      const text = fetch(`/jobs/${encodeURIComponent(item.dataset.copyJob)}/link`, {
        method: "POST", body: new URLSearchParams({ what: item.dataset.what }),
      }).then((r) => {
        if (!r.ok) throw new Error("link " + r.status);
        return r.text();
      });
      copyText(text).then(() => tell(menu, true), () => tell(menu, false));
    });
  }
}

// One menu open at a time; a click elsewhere or Escape closes it.
document.addEventListener("click", (e) => {
  for (const m of document.querySelectorAll("[data-copymenu][open]")) if (!m.contains(e.target)) m.open = false;
});
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  for (const m of document.querySelectorAll("[data-copymenu][open]")) { m.open = false; m.querySelector("summary").focus(); }
});

function wire(root) {
  wireQueue(root);
  wireCopy(root);
}

// focusKey finds the focused control again in a freshly rendered part.
function focusKey(el) {
  if (el.id) return "#" + CSS.escape(el.id);
  const row = el.closest("[data-id],[data-name]");
  if (!row) return null;
  const which = row.dataset.id ? `[data-id="${CSS.escape(row.dataset.id)}"]` : `[data-name="${CSS.escape(row.dataset.name)}"]`;
  return `${which} ${el.tagName.toLowerCase()}${el.name ? `[name="${CSS.escape(el.name)}"]` : ""}`;
}

// refresh fetches the page's lists again as the server renders them and
// puts them in place of the old ones, keeping what was chosen and focused.
// A drag or an open menu would be torn away: then it waits a moment.
let busy = false, again = false, poll = 0;
function partURL() {
  if (location.pathname === "/source") return "/source/files";
  if (location.pathname.startsWith("/aftercare/")) return location.pathname.replace(/\/$/, "") + "/part";
  return "/jobs/parts";
}
async function refresh() {
  if (busy) { again = true; return; }
  busy = true;
  try {
    do {
      again = false;
      if (document.querySelector(".dragging, [data-copymenu][open]")) { setTimeout(refresh, 1000); return; }
      const res = await fetch(partURL());
      if (!res.ok) return;
      const t = document.createElement("template");
      t.innerHTML = await res.text();
      for (const fresh of t.content.querySelectorAll("[data-part]")) {
        const old = document.getElementById(fresh.id);
        if (!old) continue;
        const chosen = [...old.querySelectorAll("input[type=checkbox]:checked")].map((b) => b.value);
        const focused = old.contains(document.activeElement) ? focusKey(document.activeElement) : null;
        old.replaceWith(fresh);
        for (const b of fresh.querySelectorAll("input[type=checkbox]")) if (chosen.includes(b.value)) b.checked = true;
        wire(fresh); // first: a handle is hidden until then, and takes no focus
        if (focused) fresh.querySelector(focused)?.focus();
      }
    } while (again);
  } finally {
    busy = false;
    followAction();
  }
}

// While an aftercare action runs (data-busy), its page asks again every
// 2.5 s; the fetched part has no marker once the action is done.
function followAction() {
  clearTimeout(poll);
  if (document.querySelector("[data-busy]")) poll = setTimeout(refresh, 2500);
}

// The header strip (docs/pumpwerk-header-design.md §4): texts and bars once
// a second from "strip", the curve every five seconds from "sample". After a
// pause or resume, "changed" brings the state part again.
function applyStrip(d) {
  const strip = document.getElementById("strip");
  if (!strip) return;
  for (const k of ["line", "rate", "file", "queue", "running", "conn"]) {
    const el = strip.querySelector(`[data-s="${k}"]`);
    if (el && d[k] !== undefined) el.textContent = d[k];
  }
  const lanes = strip.querySelectorAll("[data-lane]");
  (d.lanes || []).forEach((l, i) => {
    const el = lanes[i];
    if (!el) return;
    const moving = l.busy && !l.full && l.expectedMs > 0;
    el.classList.toggle("idle", !l.busy);
    el.classList.toggle("full", l.full);
    el.classList.toggle("busy", moving);
    if (moving) {
      // After one article comes the next, so the guess runs at most a
      // second ahead.
      const bar = el.firstElementChild;
      bar.style.animationDuration = l.expectedMs / 1000 + "s";
      bar.style.animationDelay = -l.elapsedMs / 1000 + "s";
    }
  });
}
window.applyStrip = applyStrip;

async function refreshStrip() {
  const strip = document.getElementById("strip");
  if (!strip) return;
  const res = await fetch("/strip?from=" + encodeURIComponent(strip.dataset.from || location.pathname));
  // Refused (an expired session): the page itself leads to the login.
  if (!res.ok) { location.reload(); return; }
  const t = document.createElement("template");
  t.innerHTML = await res.text();
  for (const fresh of t.content.querySelectorAll("[data-strip-part]")) {
    const old = document.getElementById(fresh.id);
    if (!old) continue;
    const focused = old.contains(document.activeElement);
    // The live region stays the same node: one inserted already filled is
    // often not announced.
    const kept = old.querySelector(".title[aria-live]"), title = fresh.querySelector(".title[aria-live]");
    if (kept && title) { kept.textContent = title.textContent; title.replaceWith(kept); }
    old.replaceWith(fresh);
    if (focused) fresh.querySelector("button")?.focus();
  }
}

// With a script the button posts without a page load; the event brings the
// new state.
document.addEventListener("submit", (e) => {
  const form = e.target.closest("form[data-pause]");
  if (!form) return;
  e.preventDefault();
  fetch(form.action, { method: "POST", body: new URLSearchParams(new FormData(form)) })
    .then((r) => {
      // A redirect to another page (login, a notice) is for the user to see.
      // Refused (an expired session): the page itself leads to the login.
      if (!r.ok) location.reload();
      else if (r.url.includes("strip=") || (r.redirected && new URL(r.url).pathname !== location.pathname)) location.assign(r.url);
      else refreshStrip();
    }, () => form.submit());
});

// /events (docs/pumpwerk-ui-design.md §1) sends "changed" when a list did
// and "progress" with the running job's line, already in the page's
// language: the script only sets the bar and the text.
(function () {
  wire(document);
  followAction();
  if (!(document.querySelector("[data-part]") || document.getElementById("strip")) || !window.EventSource) return;
  const events = new EventSource("/events");
  events.addEventListener("changed", () => {
    if (document.querySelector("[data-part]")) refresh();
    refreshStrip();
  });
  events.addEventListener("progress", (e) => {
    const d = JSON.parse(e.data);
    const meter = document.querySelector(`[data-meter="${CSS.escape(d.id)}"]`);
    if (!meter) {
      if (document.getElementById("running")) refresh(); // a job the page does not show yet
      return;
    }
    meter.setAttribute("aria-valuenow", d.percent);
    meter.firstElementChild.style.width = d.percent + "%";
    const line = document.querySelector(`[data-progress="${CSS.escape(d.id)}"]`);
    if (line) line.textContent = d.line;
  });
  events.addEventListener("strip", (e) => applyStrip(JSON.parse(e.data)));
  events.addEventListener("sample", (e) => {
    if (window.uiCurve) window.uiCurve.update(e.data.split(",").filter(Boolean).map(Number));
  });
})();
