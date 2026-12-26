# One web interface for both tools — design

**2026-10-08.** Agreed section by section. Built on branch `shared-webui`.
Sub-project 1 of the new pmpwrk
interface (§6). Builds on [web-design.md](web-design.md) (turbine's
interface), [desktop-design.md](desktop-design.md) (tray, desktop mode) and
the layering rule in §5 below.

**Goal:** The parts of turbine's interface that are not about films — the
look, the page frame, login and sessions, the settings file, the desktop
shell — move to `internal/shared`, so pmpwrk can be built from the same
pieces and both tools look and behave alike. **turbine behaves exactly as
before**; this sub-project changes no page a user sees.

## 1. Why now

pmpwrk's interface (`internal/pumpwerk/api/web`) predates turbine's: its own
dark design system (`docs/design-system.md`), a client-rendered page, a
bearer-token prompt. The new pmpwrk interface (mock agreed 2026-10-08) uses
turbine's look, server-rendered pages, an optional password and a tray.
Copying turbine's code would fork it on day one; the layering rule forbids
pmpwrk importing `internal/turbine`. So what both need moves down first.

## 2. What moves where

| Package | Holds | Comes from |
|---|---|---|
| `internal/shared/browsertest` | the Chrome DevTools client for browser tests (start, eval, waitFor, click, fill, language, platform, screenshot, profile cleanup) | `internal/turbine/web/cdp_test.go` (turbine's browser driver, now `internal/shared/browsertest`) |
| `internal/shared/appfile` | the `Key = Value` settings format (read, write atomically, `#` comments, `yes`/`no`), `WriteAtomic`, `Problem`, the instance file and its liveness probe | `internal/turbine/settings` (format, instance), `internal/turbine/library` (`WriteAtomic`, `Problem`) |
| `internal/shared/webui/auth` | argon2id hash and match, the verifier with its cache and single-slot queue, sessions, login and logout, `inside` (open-redirect guard), the guard with configurable public paths and hooks, `HomeHost` | `internal/turbine/web/auth.go`, `internal/turbine/settings/password.go`, `homeHost` in `web.go` |
| `internal/shared/desktop` | desktop mode and detach, alerts, the log file, bundle detection, macOS app events, the tray, and the start sequence of a desktop app | `internal/turbine/desktop`, the generic parts of `cmd/turbine/desktop.go` and `cmd/turbine/web.go` |
| `internal/shared/webui` | base CSS in the "Paper" look (tokens for light and dimmed, card, buttons, pills, fields, menus, alerts, icons, `.sr-only`; web-design.md §2.7), Manrope, the Lucide icon templates, the generic script (clipboard, settings autosave), the page frame with the bar, the login and quit pages, the settings cards Language, Protection and This computer, `render`, the static file handler | `internal/turbine/web` |

**Stays in turbine:** the library, its filter and copy menu, playback and
tickets, the status page with its bars, the news-server and shares cards,
`internal/turbine/handler` (link handler, autostart, Start menu), the mount,
`answers.go`.

The status tiles and curve are not generalised here: pmpwrk's header strip
(sub-project 3) will say what a shared version needs.

## 3. Seams — how an app adds its own

- **Brand and tabs:** the page frame takes the app's name, logo and tabs
  (key, address, label) instead of hard-coding turbine's.
- **Templates:** shared templates carry a `ui-` prefix (`ui-top`,
  `ui-bottom`, `ui-login`, `ui-quit`, `ui-icon-copy`, `ui-card-language`, …)
  and are parsed together with the app's own, so names cannot collide.
  `webui.Templates` also refuses an app template file named like a shared
  one: `ParseFS` names a file's template after the file, so an app's
  `frame.tmpl` silently replaced the shared frame before. Icons shared so
  far: `ui-icon-pencil`, `-trash-2`, `-copy`, `-check`, `-search`, `-play`,
  and for pmpwrk's lists `-x`, `-grip-vertical`, `-rotate-ccw`, `-plus`,
  `-arrow-up`, `-arrow-down` (lucide, as the others).
- **Assets:** `webui` embeds its own files; an app serves them beside its
  own under `/static/` (shared base CSS and script first, the app's after).
  turbine keeps `turbine.css` and `turbine.js` for what is only turbine's.
  Directory listings show both sides merged; an app file that would shadow
  a shared one makes the start fail (§6a, 7).
- **Names:** cookie name, probe path (`/_turbine`, `/_pmpwrk`), probe
  header, Basic realm, log file name and alert titles are parameters.
- **Auth hooks:** public prefixes, prefixes that bypass the session (turbine:
  `/play/`), prefixes with their own scheme (turbine: Basic auth on `/dav`),
  and paths that answer 401 instead of redirecting (turbine:
  `/status/events`).
- **Settings:** `appfile` knows the format, not the keys. turbine's
  `Settings` stays a thin struct over it with its keys and defaults.
- **Desktop:** the tray takes the app name, the two icon images (black,
  white) and the menu items; link events are optional (turbine sets them,
  pmpwrk will not).
- **Protection note:** the Protection card takes its explanatory sentence
  from the app (`webui.Protection{Protected, Note}`): turbine's names
  WebDAV, pmpwrk's will not (§6a, 3).
- **Handlers the cards post to (verified against the templates and
  `ui.js`):** the app serves `POST /settings/language` (field `lang`);
  `POST /settings/password` (`current`, `new`, `again`, `action` =
  `set`, `change` or `remove`); `POST /settings/desktop` (`tray` plus the
  names of the app's switches, `action` = `save` or `quit`); `GET` and
  `POST /login` (`password`, `next`); `POST /logout`; and a `/settings`
  page that carries the anchor `#protection` (linked from the frame's
  open-access notice). The card forms have the ids `language`, `protection`
  and `desktop`; `ui.js` relies on `#language` (its select) and reads any
  `form[data-autosave]` back by its id.
- **Language:** `newPage` asks the app for the fixed language and whether a
  password is set through a small interface, instead of reading turbine's
  settings.
- **This computer only:** a `State` may also implement `webui.Local`
  (`Local() bool`). An app listening on a loopback address only says so,
  and the frame's open-access notice names this computer instead of the
  network. The interface is optional so turbine, which does not implement
  it, renders byte for byte as before
  ([pumpwerk-ui-design.md](pumpwerk-ui-design.md) §6).
- **A news server's answer:** `webui.Classify(err)` names its kind for
  `data-answer` (`ok`, `login`, `toomany`, `unreachable`, `notls`, `other`,
  `notnews`) and `webui.Explain(lang, err)` words it for the viewer. Both
  tools test their connection with them; an app may put its own sentence
  over a kind that does not fit it (pmpwrk's `notls`, since it has no SSL
  switch).
  A test the script sends asks with `Accept: application/json` and gets
  `webui.TestResult` alone (`WantsResult`, `WriteResult`); `ui.js` shows it
  in any form with a `button[name=action][value=test]`, so the typed
  password is not lost to a page load.

## 4. What does not change for a user

- The settings file: same format, same keys; existing files are read as
  they are.
- Cookie `turbine_session`, probe `/_turbine` and its header, the instance
  file, the log file name, every page address, `/static/…` paths.
- `web.Options` and `web.System` stay the interface between `cmd/turbine`
  and the interface.

## 5. Order and proof

One branch, five steps; after each, turbine is whole and every test passes:

1. `browsertest` — the browser client moves first; every later step leans
   on the browser tests.
2. `appfile` — removes `internal/turbine/settings` → `internal/turbine/library`.
3. `auth` — turbine wires its hooks.
4. `desktop` — turbine passes name, icons, menu and link handler.
5. `webui` — assets, frame, login, quit, shared cards.

How "nothing changed" is shown:

- **The existing suite stays green unchanged**, browser tests included.
  Tests that move with their code (auth, desktop) move unchanged in
  substance.
- **Page snapshots:** before step 1, the rendered HTML of every page is
  stored — library, entry, status, settings with and without a password,
  login, quit, error pages — and after each step a test compares byte for
  byte. A difference is either intended and stated in the commit's task
  (e.g. one stylesheet becoming two `<link>`s) or a bug.
- **Layering as a test:** `internal/shared/...` imports neither
  `internal/turbine/...` nor `internal/pumpwerk/...`.
- **By hand at the end:** tray on and off, quit and a link click on macOS
  (the test bundle), the tray on Windows (alpha). The automatic tests cover
  the desktop part only partly.

## 6. The whole programme

The new pmpwrk interface comes in sub-projects, each with its own design,
plan and merge:

1. **This design:** shared web interface and desktop shell.
2. **pmpwrk core:** the interface rebuilt in turbine's style — jobs with
   cancel, retry and copying the `nzblnk:` link, token and NZB; the source
   directory (manual or automatic; uploaded files move to the done
   directory, nothing is deleted); a settings page instead of editing
   `pmpwrk.conf`; an optional password like turbine's (tokens may be shown —
   pmpwrk is the uploader). The bearer token stays for `pmpwrk upload`,
   scripts and `/metrics`. Also fixes the flaky `TestPostScriptGetsTheToken`.
3. **Header strip and pause** ([pumpwerk-header-design.md](pumpwerk-header-design.md)): pausing and resuming an upload in the daemon
   (at an article boundary, nothing posted twice), the upload threads as a
   picture, a rolling throughput curve, times for the current file and the
   queue.
4. **Tray for pmpwrk** ([pumpwerk-tray-design.md](pumpwerk-tray-design.md)) on the desktop; no autostart.
5. **Check with a second provider** ([pumpwerk-second-provider-design.md](pumpwerk-second-provider-design.md)), off unless the user turns it on: with
   it, an upload counts as
   confirmed once a second account at a different provider serves every
   article; the aftercare can check there too.
6. **Aftercare view** ([pumpwerk-aftercare-design.md](pumpwerk-aftercare-design.md)): a traffic light per upload, the "cushion" bar
   (where segments are missing, how much PAR2 covers), repair buttons,
   a notice when an upload turns yellow or red (tray on the desktop, a
   script hook on a NAS). A per-check history with a forecast comes later.

## 6a. Decided while planning

The spec left these open; the implementation plan settled them.

1. **Texts that name the app take the name as `%s`.** Four catalog keys
   change: "turbine has quit." becomes "%s has quit.", "Show turbine in the
   menu bar or the notification area" becomes "Show %s in the menu bar or
   the notification area", "Without the icon, quit turbine with the button
   below. A second start opens this page." becomes "Without the icon, quit
   %s with the button below. A second start opens this page.", and "Quit
   turbine" becomes "Quit %s". The rendered text stays the same in both
   languages.
2. **The This computer card takes the app's switches as a list**
   (`webui.Switch{Name, Label, Note, On}`); the tray switch and the quit
   button are shared. turbine supplies link handler, start at login and
   Start menu with their labels from Go (`i18n.TIn`, keys unchanged). The
   only difference is whitespace between tags in this card: lines holding
   only blanks disappear and, for example, a links switch without a note
   renders `</label></div>` instead of `</label>\n    </div>`. Nothing
   visible changes; it is the one intended difference in the page
   snapshots, and only in the `settings-desktop*.html` snapshots (the German
   and partial variants too).
3. **The Protection card takes its explanatory sentence from the app**
   (`webui.Protection{Protected, Note}`): turbine's sentence names WebDAV,
   pmpwrk's will not.
4. **What turbine's settings write stays in turbine:** the handler
   `POST /settings/password` (it saves and ends playback tickets) and the
   sentence of the 421 answer ("Open turbine by ..."). `auth` offers
   `Replace` and a `refuse` handler in `HomeHost(next, refuse)` for this.
5. **The quit page embeds only `ui.css`** (without `@font-face`), no longer
   the whole `turbine.css`: it needs only the card, the heading and
   `muted`.
6. **The liveness probe (`/_turbine`, `X-Turbine`) is `appfile.Probe`**, as
   §2 asks, although it brings `net/http` into a file-format package.
   `web.Alive` stays as a one-liner so `cmd/turbine` asks as before.
7. **Static files are an overlay** of the app's and the shared files;
   directory listings show both sides merged, so `/static/` as a list stays
   complete. An app file that would shadow a shared one makes `webui.New`
   fail at start.
8. **The tray images are turbine's mark** and live with the app in
   `cmd/turbine/icons/`; `desktop.NewTray` takes them as `desktop.Icon`.
12. **The start sequence is split into `desktop.Open` and
    `(*Shell).Run`:** between the two turbine needs the tray
    (notifications under its own name, `ShowTray` for `web.Options`).
    `handler.Native()` and switching the notifier stay in `cmd/turbine`.

(The plan's decisions 9-11 concern tests and aliases only and are not
recorded here.)

## 7. Not in this design

Anything pmpwrk-specific (sub-projects 2–6), a shared status component,
moving `internal/turbine/handler`, a new look for turbine.
