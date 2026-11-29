# pmpwrk's tray — design

**2026-10-23.** Agreed section by section. Sub-project 4 of the new pmpwrk
interface ([shared-webui-design.md](shared-webui-design.md) §6). Builds on
turbine's desktop mode ([desktop-design.md](desktop-design.md)), the shared
desktop package (`internal/shared/desktop`) and the pause of sub-project 3
([pumpwerk-header-design.md](pumpwerk-header-design.md)).

**Goal:** started on a Mac or a Linux desktop, pmpwrk runs without a
terminal and shows an icon in the menu bar: what it is doing, a pause and a
continue, the page, quit. On a NAS nothing changes.

**Success:** from the tray alone one can see whether pmpwrk uploads, pause
it before a video call and let it go on afterwards; a service under systemd
or DSM logs and behaves exactly as before.

## 1. The menu

```
Uploading · Sintel.mkv · 42 %     (disabled, a label only)
Pause                             ("Continue" while paused)
───────────
Open pmpwrk
Quit
```

**Status line,** the header strip's title (§4 there) in short:

| state | line |
|---|---|
| nothing runs | "Ready" |
| upload | "Uploading · *file* · *n* %" |
| aftercare repost | "Reposting · *file*" |
| paused, no job held | "Paused since *hh:mm*" |
| paused, a job held | "Paused since *hh:mm* · *file* at *n* %" |

*n* is `Posted` of `Total` from `daemon.Status`, rounded down; with
`Total` 0 the percentage is 0. The language is the page's: the settings
fix it, else the system's (`i18n.Lang()`); a tray has no Accept-Language.

**Pause / Continue** call `Pause()` and `Continue()` of the daemon directly,
not through HTTP. The item is always there, also without a job: a pause
holds jobs that are still to come (sub-project 3, §1). Both are idempotent,
so a double click does no harm. If either returns an error — `pause.json`
not writable — the tray shows the page's sentence for it as a notification
("The pause holds, but it could not be saved; a restart would forget it",
and its counterpart for continue) and logs it.

**Tooltip:** the status line. On macOS it shows on hover; on Linux it
depends on the panel.

**Updates:** the tray listens to `Service.Changed()`, as the strip's event
stream does, and redraws at most once a second, only when a text changed.
The percentage thus moves at most once a second and costs nothing while
nothing changes.

**Open pmpwrk** and a click on the icon open the page, as turbine's do.
**Quit** ends pmpwrk the way the page's Quit button does: the running job
stops at an article boundary and the next start resumes it. No question
first, as in turbine. The log says `quit from the tray`.

**Not in the menu:** the queue, an icon per state, notifications about
finished or failed jobs (sub-project 6).

**Shared code:** `desktop.Menu` gains two optional entries before Open — a
status line and a toggle with its callback — and `Tray` gains
`SetStatus(text)` (label and tooltip) and `SetToggle(label)`, both safe from
any goroutine like `SetVisible`. Without them the menu is turbine's as
today.

## 2. Start and desktop mode

**When:** `desktop.Session()` reports a start in a desktop session: no
terminal (`Detach`), and on Linux also `DISPLAY` or `WAYLAND_DISPLAY` set.
On macOS no terminal suffices. A service under systemd or DSM has neither
and runs as today: log to stderr, no tray, no browser, no dialogs.

turbine keeps its own rule (desktop-design.md §2.1: no terminal is desktop
mode, also on a headless machine) and does not use `Session` for now — its
log file on a NAS is what its users know, pmpwrk's stderr is what its
users know.

**Tray:** shown in desktop mode when `Desktop.Tray = yes`, the default;
`first.conf` and `pmpwrk.conf.example` carry the line. `-tray` and
`-no-tray` override it for one run, also from a terminal. The decision is
`desktop.Decide` with `Session()` in place of `Detach()`.

**What desktop mode changes,** wired as turbine wires it in
`cmd/turbine/web.go`:

- **Log** to `pmpwrk.log` in the configuration directory
  (`desktop.StartLog`). The page links `/log` then, as turbine's does; not
  outside desktop mode.
- **Fatal start errors** as a dialog (`cli.Alert = desktop.FatalAlert`):
  a taken port, a broken configuration, an empty `Api.Token`.
- **Browser at start** by `desktop.BrowserAtStart`; from a bundle the launch
  event opens it. `-no-browser` keeps it closed.
- **A second start** finds the first through `pmpwrk-instance`, opens its
  page and ends. Today it only writes a line to stderr, which nobody sees
  without a terminal. From a terminal it still writes the line as well.
- **Main thread:** `cmdServe` hands the main thread to `shell.Run`; server
  and daemon run on goroutines as today. When the context ends the tray is
  removed and `shell.Run` returns; the shutdown — 15 s for the server, 30 s
  for the daemon — stays as it is. pmpwrk already locks the main thread in
  `init` (pumpwerk-ui-design.md, due from sub-project 1).
- **On macOS** a bundle gets the app events: a plain launch opens the page,
  a reopen too. No link handler.

**Settings page:** the card "This computer" gains the tray switch
(`webui.Computer.CanTray`, `Tray`). It saves `Desktop.Tray` through
`config.Save` and shows or hides the icon at once. Without a tray in this
run (`ShowTray == nil`) the switch is not there. A value set with `${…}` is
shown, and saving it is refused with the sentence every locked key gets
(§5, 2).

**Moved to shared:** `Browse(url)` and its tests go from
`internal/turbine/handler` to `internal/shared/desktop`; pmpwrk may not
import turbine. turbine calls it from there.

**Icon:** pmpwrk's mark, `internal/pumpwerk/web/assets/static/icon.svg`,
rendered to `cmd/pumpwerk/icons/tray-black.png` and `tray-white.png`
(44×44) with the commands in `cmd/turbine/desktop.go`.

## 3. Proof

**Automatic:**

- `Session()` as a pure function over `getenv` and the terminal test:
  macOS without a terminal, Linux with and without `DISPLAY` and
  `WAYLAND_DISPLAY`, any system with a terminal.
- `trayStatus(lang, daemon.Status) (status, toggle string)` for every row of
  §1's table and both toggle labels, in English and German.
- The updater against a fake tray: at most one redraw a second, none for an
  unchanged text, ends with its context.
- The toggle calls `Pause` or `Continue` by the daemon's state; an error
  becomes a notification on the fake tray.
- The settings page: the switch only with `ShowTray`, it saves
  `Desktop.Tray`, and under `${…}` it is shown but saving is refused with
  the usual sentence; no `/log` link outside desktop
  mode.
- A second start calls `show` with the running instance's address.
  That `serve` outside desktop mode writes the same to stderr as before is
  checked by hand (below), not by a test: `cmdServe` starts the listener,
  the daemon and the signal handling and cannot be called from one (§5, 12).
- `Browse` keeps its tests in its new place; turbine's tests and
  `TestLayering` stay green.
- Every new message has its catalog entry (the existing catalog tests).

**By hand on the Mac,** with a test bundle `pmpwrk-dev.app` in
`~/Applications` (ID `us3.pmpwrk.app`), removed afterwards (bundle deleted,
`lsregister -u`). Nothing is posted: a job held by a pause shows the
upload's line.

1. Start from the bundle: the icon shows, the browser opens the page, the
   log goes to `pmpwrk.log`.
2. The status line; Pause and Continue from the menu, and the page's strip
   follows.
3. The tooltip on hover.
4. The tray switch on the page, off and on.
5. A second start opens the page only.
6. Quit from the menu; the log says `quit from the tray`.
7. `pmpwrk serve` from a terminal behaves as today; its stderr is compared
   with the earlier output through `script`.

**Open:** Linux on a real desktop, as for turbine.

## 4. Not in this design

Windows: pmpwrk does not build there — `internal/pumpwerk/script` starts
scripts in their own process group with `Setpgid` and `syscall.Kill`,
Unix only. A Windows build needs its own way to stop a script's children
(a job object) and a meaning for "script" there; it comes later, on its
own. Start at login, a `pmpwrk.app` to ship and packages belong to stage 3
with turbine's. Notifications about uploads belong to sub-project 6.

## 5. Decided while planning

This design left these open or erred; they were settled while planning and
building, and the sections above follow them.

1. **`desktop.ErrNoBrowser`** is the error of `Browse` without a desktop.
   `desktop.ErrUnsupported` is taken already (app events).
2. **A locked `Desktop.Tray` (`${…}`) still shows the switch;** saving fails
   with the sentence `explainSave` gives for every locked key.
   `webui.Computer` has no notion of a lock, and a special one for one
   switch is not worth it. This corrects §2.
3. **Paused during a repost:** the status line names the repost like a held
   job, "Paused since *hh:mm* · *name* at *n* %", from `Repost.Posted` and
   `Total`.
4. **Updating runs on a one-second tick;** `Changed()` only sets a flag. At
   each tick the text is computed again if the flag is set or an upload or
   repost runs, because the percentage does not report `Changed`. Only a
   changed text is written. The first state is drawn at once.
5. **The tray logic lives in `cmd/pumpwerk/tray.go`,** as turbine's lives in
   `cmd/turbine/desktop.go`. It depends on small interfaces, not on
   `*daemon.Service`, so it can be tested without a daemon.
6. **The link to `/log`** is a note at the foot of the Jobs page, with
   turbine's text "Log of this run" (its catalog entry exists).
7. **In desktop mode pmpwrk's logger is `slog.Default()`** after
   `desktop.StartLog`. `cmdServe` used to build its own handler on stderr,
   which would not have reached the log file.
8. **Language:** "Open pmpwrk" and "Quit" are fixed at start
   (`trayLang(cfg)`); the status line and the toggle follow `Web.Language`
   at run time.
9. **The notification title** for a failed toggle is "pmpwrk".
10. **`SetStatus` and `SetToggle` go through `onMainThread`,** as
    `SetVisible` does: systray does not guarantee the main thread for the
    tooltip.
11. **`pmpwrk` without arguments starts `serve` in a desktop session:** a
    bundle and a double click pass no arguments. From a terminal it still
    prints the help.
12. **"`serve` outside desktop mode writes the same" is checked by hand,**
    through `script`, not by a test: `cmdServe` starts the listener, the
    daemon and the signals and cannot be called from a test. This corrects
    §3.
13. **A second desktop start looks for the running pmpwrk through
    `pmpwrk-instance` before it opens the log.** `desktop.OpenLog` empties a
    log over 1 MB, and a second double click would wipe the log of the
    pmpwrk still running. Outside a desktop session the order is unchanged.
    A pmpwrk found only by its port still gets the log opened first, since
    the configuration gives the port; that is rare, as a running pmpwrk
    writes the instance file.
14. **In a desktop session the log file starts before the configuration is
    read,** so configuration warnings reach it. If the file cannot be
    opened, pmpwrk keeps logging to stderr.
15. **A second start from a terminal also opens the running pmpwrk's page,**
    as §2 says. On a NAS `Browse` finds no desktop and stays silent, so
    that output is unchanged.
16. **The tray icons are made with a luminance mask;** the command is in the
    comment in `cmd/pumpwerk/tray.go`. The command in
    `cmd/turbine/desktop.go` fills pmpwrk's opaque tile solid.
17. **A failed pause or continue from the tray is logged** as
    `tray_pause_failed` or `tray_continue_failed`.
