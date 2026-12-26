"use strict";

// The player belongs to the device, not to turbine (docs/playback-design.md
// §1.1): kept in this browser only. A private window may throw on any touch
// of localStorage; that, a missing or an unknown value all mean the
// playlist, and so does IINA anywhere but on a Mac.
const PLAYER_KEY = "turbine.player";
const PLAYERS = ["playlist", "iina", "browser"];

function isMac() {
  const p = (navigator.userAgentData && navigator.userAgentData.platform) || navigator.platform || "";
  // iPadOS calls itself a Mac; IINA does not exist there.
  return /^mac/i.test(p) && navigator.maxTouchPoints < 2;
}

function playerChoice() {
  let v = null;
  try {
    v = localStorage.getItem(PLAYER_KEY);
  } catch (e) {
    return "playlist";
  }
  if (!PLAYERS.includes(v) || (v === "iina" && !isMac())) return "playlist";
  return v;
}

function savePlayer(value) {
  try {
    localStorage.setItem(PLAYER_KEY, value);
    return true;
  } catch (e) {
    return false;
  }
}

// The one way to an iina: address — the browser test replaces it, headless
// Chromium has no handler for the scheme.
window.turbineOpen = (url) => { location.href = url; };

// The title comes from the link and can be changed before saving
// (docs/web-design.md §4): it follows the link until the viewer types one
// of their own. Only a title that differs from the last one filled in
// counts as typed: one restored by the browser (form restore, the
// back-forward cache) would otherwise hold on to an older link's title.
(function () {
  const link = document.getElementById("link");
  const title = document.getElementById("title");
  if (!link || !title) return;
  const params = () => new URLSearchParams(link.value.trim().split("?")[1] || "");
  const fromLink = () => params().get("t") || "";
  // The same first look as nzblnk.ParseLink takes; the server still reads
  // the whole link, so this is only a hint.
  const recognised = document.querySelector("[data-recognised]");
  const recognise = () => {
    if (recognised) recognised.hidden = !(/^nzblnk:/i.test(link.value.trim()) && (params().get("h") || "").startsWith("us3"));
  };
  let filled = "";
  // A restore can come after this script ran; pageshow follows it.
  const adopt = () => { if (title.value !== "" && title.value === fromLink()) filled = title.value; recognise(); };
  adopt();
  window.addEventListener("pageshow", adopt);
  link.addEventListener("input", () => {
    recognise();
    if (title.value !== "" && title.value !== filled) return;
    filled = fromLink();
    title.value = filled;
  });
})();

// The library: a filter over the entries and a menu that copies a link. Both
// are hidden in the markup and shown here, so without script the page is
// the plain list (docs/web-design.md §4).
(function () {
  const card = document.querySelector("[data-library]");
  if (!card) return;

  const filter = card.querySelector("[data-filter]");
  if (filter) {
    filter.hidden = false;
    const entries = [...card.querySelectorAll("li.entry")];
    const folders = [...card.querySelectorAll("details:not(.menu)")].reverse(); // innermost first
    filter.querySelector("input").addEventListener("input", (e) => {
      const q = e.target.value.trim().toLowerCase();
      for (const li of entries) li.hidden = q !== "" && !li.dataset.find.toLowerCase().includes(q);
      for (const d of folders) {
        const any = d.querySelector("li.entry:not([hidden])") !== null;
        d.parentElement.hidden = !any;
        if (q !== "" && any) d.open = true;
      }
    });
  }

  const live = document.createElement("span");
  live.className = "sr-only";
  live.setAttribute("role", "status");
  card.append(live);

  const timers = new WeakMap(); // one feedback timer per menu
  function tell(menu, ok) {
    const button = menu.querySelector("summary");
    const label = button.getAttribute("aria-label");
    const msg = ok ? card.dataset.copied : card.dataset.failed;
    clearTimeout(timers.get(menu));
    menu.querySelector("[data-icon]").hidden = ok;
    menu.querySelector("[data-done]").hidden = !ok;
    button.classList.toggle("failed", !ok);
    button.title = msg;
    live.textContent = msg;
    timers.set(menu, setTimeout(() => {
      menu.querySelector("[data-icon]").hidden = false;
      menu.querySelector("[data-done]").hidden = true;
      button.classList.remove("failed");
      button.title = label;
      live.textContent = "";
    }, 1500));
  }

  const menus = [...card.querySelectorAll("[data-copymenu]")];
  for (const menu of menus) {
    menu.hidden = false;
    menu.addEventListener("click", (e) => {
      const item = e.target.closest("button");
      if (!item) return;
      menu.open = false;
      menu.querySelector("summary").focus();
      let source;
      if (item.dataset.copyDav !== undefined) {
        const path = item.dataset.copyDav.split("/").map(encodeURIComponent).join("/");
        source = location.origin + "/dav/" + path;
      } else {
        source = fetch("/library/link", {
          method: "POST",
          body: new URLSearchParams({ path: item.dataset.copyLink }),
        }).then((r) => {
          if (!r.ok) throw new Error("link " + r.status);
          return r.text();
        });
      }
      copyText(source).then(() => tell(menu, true), () => tell(menu, false));
    });
  }
  // One menu open at a time; a click elsewhere or Escape closes it.
  document.addEventListener("click", (e) => {
    for (const m of menus) if (m.open && !m.contains(e.target)) m.open = false;
  });
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape") return;
    for (const m of menus) if (m.open) { m.open = false; m.querySelector("summary").focus(); }
  });

  // Play (docs/playback-design.md §3): the link downloads the playlist by
  // itself; IINA and the dialog need an address with a ticket first.
  const dialog = card.querySelector("[data-player]");
  const video = dialog && dialog.querySelector("video");
  const unplayable = dialog && dialog.querySelector("[data-unplayable]");

  function playAddress(path) {
    return fetch("/library/play", { method: "POST", body: new URLSearchParams({ path }) }).then((r) => {
      if (!r.ok) throw new Error("play " + r.status);
      return r.text();
    });
  }

  // The copy menu's error state, on the play button.
  function playFailed(button) {
    const label = button.getAttribute("aria-label");
    clearTimeout(timers.get(button));
    button.classList.add("failed");
    button.title = card.dataset.playFailed;
    live.textContent = card.dataset.playFailed;
    timers.set(button, setTimeout(() => {
      button.classList.remove("failed");
      button.title = label;
      live.textContent = "";
    }, 1500));
  }

  function openPlayer(address, name) {
    unplayable.hidden = true;
    video.hidden = false;
    dialog.setAttribute("aria-label", name);
    video.src = address;
    dialog.showModal();
    video.play().catch(() => {}); // refused autoplay leaves the controls; a broken file fires "error"
  }

  if (dialog) {
    video.addEventListener("error", () => {
      if (!dialog.open) return; // dropping src on close is no failure
      video.hidden = true;
      unplayable.hidden = false;
    });
    // Without dropping src and load() the element keeps the stream open.
    // "close" only arrives a task after the dialog has shut, so Close stops
    // the stream on submit already; Escape still reaches it through "close".
    const stop = () => {
      video.pause();
      video.removeAttribute("src");
      video.load();
    };
    dialog.querySelector("form").addEventListener("submit", stop);
    dialog.addEventListener("close", stop);
  }

  card.addEventListener("click", (e) => {
    const button = e.target.closest("[data-play]");
    if (!button) return;
    const choice = playerChoice();
    if (choice === "playlist" || (choice === "browser" && !dialog)) return;
    e.preventDefault();
    playAddress(button.dataset.play).then((address) => {
      if (choice === "iina") window.turbineOpen("iina://weblink?url=" + encodeURIComponent(address));
      else openPlayer(address, button.closest("li.entry").querySelector(".name").textContent);
    }, () => playFailed(button));
  });
})();

// The status page: tiles once a second, notices at once, over one
// EventSource (docs/web-design.md §5.2). Without script the page shows the
// state as of loading.
(function () {
  const bars = document.getElementById("bars");
  if (!bars) return;
  const reduced = matchMedia("(prefers-reduced-motion: reduce)").matches;

  // The number counts towards its new value instead of jumping.
  const rate = document.getElementById("rate");
  let shown = Number(rate.dataset.bytes) || 0, target = shown;
  function showRate(v) {
    rate.textContent = (v / 1e6).toLocaleString(document.documentElement.lang, { minimumFractionDigits: 1, maximumFractionDigits: 1, useGrouping: false });
  }
  (function count() {
    shown += (target - shown) * 0.12;
    showRate(shown);
    if (!reduced) requestAnimationFrame(count);
  })();

  function fragment(html) {
    const t = document.createElement("template");
    t.innerHTML = html;
    return t.content;
  }

  function showBars(heights) {
    if (bars.children.length !== heights.length) {
      bars.replaceChildren(...heights.map(() => document.createElement("i")));
      bars.lastElementChild?.classList.add("now");
    }
    heights.forEach((h, i) => { bars.children[i].style.height = h + "%"; });
  }

  // Segments switch on and off, the bar changes its width; only a change
  // between the two, or in the number of segments, redraws the meter.
  function showMeter(part) {
    const meter = document.getElementById("meter");
    const busy = Number(part.dataset.busy), size = Number(part.dataset.size);
    if (meter.classList.contains("segments") && part.classList.contains("segments") && meter.children.length === size) {
      [...meter.children].forEach((s, i) => s.classList.toggle("on", i < busy));
    } else if (meter.classList.contains("meter") && part.classList.contains("meter") && meter.firstElementChild) {
      meter.firstElementChild.style.width = part.dataset.width + "%";
    } else {
      meter.className = part.className;
      meter.innerHTML = part.innerHTML;
    }
    meter.setAttribute("aria-label", part.getAttribute("aria-label"));
  }

  const events = new EventSource("/status/events");
  events.addEventListener("tiles", (e) => {
    const f = fragment(e.data);
    const part = (id) => f.querySelector(`[data-id="${id}"]`);
    target = Number(part("rate").dataset.bytes) || 0;
    // Review finding 2: with reduced motion, count() never runs its own
    // requestAnimationFrame loop, so nothing else would ever repaint the
    // number — show it here instead of only recording the target.
    if (reduced) { shown = target; showRate(shown); }
    document.getElementById("spread").innerHTML = part("spread").innerHTML;
    showBars(part("bars").dataset.heights.split(",").filter(Boolean).map(Number));
    document.getElementById("conn").innerHTML = part("conn").innerHTML;
    showMeter(part("meter"));
    document.getElementById("total").innerHTML = part("total").innerHTML;
  });
  events.addEventListener("notices", (e) => {
    const f = fragment(e.data);
    const standing = f.querySelector('template[data-for="standing"]');
    if (standing) {
      // Every event carries the standing part; replacing it unchanged would
      // drop the focus of a keyboard user on its button.
      const here = document.getElementById("standing");
      if (here.innerHTML !== standing.innerHTML) here.replaceChildren(standing.content);
      standing.remove();
    }
    document.getElementById("notices").replaceChildren(f);
  });
})();

// The card "Playback on this device" (docs/playback-design.md §1.2): saved
// on change, in this browser only; there is nothing on the server to save.
(function () {
  const card = document.querySelector("[data-playback]");
  if (!card) return;
  card.querySelector("[data-iina]").hidden = !isMac();
  const current = playerChoice();
  for (const radio of card.querySelectorAll('input[name="player"]')) {
    radio.checked = radio.value === current;
    radio.addEventListener("change", () => { if (radio.checked) savePlayer(radio.value); });
  }
  card.querySelector("[data-playback-choice]").hidden = false;
})();
