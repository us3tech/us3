# turbine as a desktop app — design

**2026-09-27.** Agreed section by section. Builds on
[web-design.md](web-design.md) (`turbine serve`, the instance file §2.4)
and on the spikes in [spike-systray.md](spike-systray.md).

Stage 1 built on branch `desktop-1`, stage 2 on branch `desktop-2`.

**Goal:** A stranger downloads `turbine` for macOS, Windows or Linux,
starts it like any other program and ends up in the web interface — with a
tray icon, without a terminal, and with `nzblnk:` links opening in
`turbine` once they ask for it. The CLI stays fully usable from the same
binary.

---

## 1. Frame

- **Who:** strangers downloading from a release page. Nothing is signed:
  on macOS the reader runs `xattr -c` once, on Windows SmartScreen asks
  once. No Apple Developer ID, no Windows certificate.
- **What ships:** a ZIP with `turbine.app` (macOS), a ZIP with
  `turbine.exe` (Windows), `.deb` and `.rpm` (Linux). No installer, no DMG,
  no AppImage, no Flatpak (§5).
- **Nothing settles in unasked.** Handler registration, start at login and
  the Start menu entry are switches, all off by default (§4).
- `CGO_ENABLED=0` stays; everything is built on one Mac.

---

## 2. Process model

One binary, one process. `turbine serve` stays what it is and gains a
shell around it.

### 2.1 Desktop mode

`serve` runs in desktop mode when it has no terminal — a double click, a
start at login, a clicked link — and the settings say `Tray = yes` (the
default). Started from a terminal, `turbine` behaves as it does today.
`-tray` and `-no-tray` override both for one run.

"No terminal" differs by system:

- macOS, Linux: stdin is not a TTY.
- Windows: no console at all (24H2 and later, §2.4), or a console with
  this process alone on it (`GetConsoleProcessList` returns 1: Explorer
  made it for us before 24H2). stdin *is* a TTY in that second case, so
  the Unix test would miss it.

A service started without a TTY on a headless machine — DSM, systemd —
also counts as desktop mode; the tray then finds no host and the service
runs on (§2.2), dialogs fall back to the log (§3.4).

Desktop mode means: tray icon (§3.1), dialogs instead of stderr for fatal
start errors (§3.4), a log file (§3.5) and, on macOS, the Apple Event
handlers (§3.2).

### 2.2 The main thread

AppKit wants `[NSApp run]` on the main thread. In desktop mode `serve`
runs the HTTP server in a goroutine and hands the main thread to the tray;
without it nothing changes. `runtime.LockOSThread` in `init` binds the
main goroutine for the whole process, which the CLI commands do not
notice.

Without a tray host — Linux without a StatusNotifierWatcher, DSM — the
tray logs a warning and the service runs on as without it.

### 2.3 Where the code lives

The package `internal/shared/desktop` (first `internal/turbine/desktop`, moved by [shared-webui-design.md](shared-webui-design.md)) holds tray, dialogs, the macOS URL handler and app delegate and the start around the server; the start-at-login entries moved here from `internal/turbine/handler` so pmpwrk can use them ([release-design.md](release-design.md) §3.4); turbine's Start menu entry stays in `handler`. It is the only importer of
`gogpu/systray` and of `goffi`; `cmd/turbine`, `cmd/pumpwerk` and
`internal/turbine/handler` talk to `desktop`, and no other package in
`internal/shared` uses it.

### 2.4 Windows: one console exe

`turbine.exe` stays a console-subsystem program and carries a manifest
with `consoleAllocationPolicy = detached` (Windows 11 24H2 and later):
started from Explorer it gets no console, started from a terminal it
inherits that one, with stdin, output and exit code intact
([spike-systray.md](spike-systray.md), "one exe for the double click and
the terminal"). Before 24H2 the setting is ignored; there `serve` in
desktop mode calls `FreeConsole` when `GetConsoleProcessList` reports it
alone on its console. The window flashes briefly.

### 2.5 The tray switched off

With `Tray = no` the settings page carries a button "Quit turbine" —
whoever hides the tray needs another way out. A second double click opens
the interface as before (web-design.md §2.4; on macOS through the delegate's reopen,
§3.2).
The Quit button answers with a page that carries its stylesheet and icon
inline: by the time the browser would fetch `/static/`, the server is closed.

---

## 3. Tray, links, messages

### 3.1 The tray menu

"Open turbine", a separator, "Quit". A left click (Windows, Linux) or a
double click opens the interface directly. On macOS a click on the menu
bar item opens its menu instead — the platform convention, since
`systray` routes clicks to the menu once one is set and has no double
click there — so "Open turbine" in the menu is the macOS path to the
interface. The icon comes from
`web/assets/static/icon.svg`: a template image on macOS, a light and a
dark variant elsewhere. On Windows the variant follows the taskbar
(`SystemUsesLightTheme`) at start; switching the theme while turbine runs
leaves the old variant until the next start — accepted at the stage 1
acceptance as not worth chasing.

"Quit" takes the path the first signal takes today: close HTTP, release
the mount, remove the instance file.

No state on the icon (a server that cannot be reached, say); the status
page shows that.

### 3.2 Links and starts on macOS

Three things macOS tells a running app, and how each reaches `turbine`:

| What | Arrives as | What `turbine` does |
|---|---|---|
| a link was clicked | Apple Event `GURL`, a handler registered with `NSAppleEventManager` | the code of `turbine open`, in process (`openLink`); the running library picks the entry up through its mtime refresh; foreign links go to the previous handler as before |
| the launch is done | the app delegate's `applicationDidFinishLaunching:`, with `NSApplicationLaunchIsDefaultLaunchKey` | opens the browser if the key is `YES` — a plain start; `NO` means a link started the app |
| a double click on the app while it runs | the app delegate's `applicationShouldHandleReopen:hasVisibleWindows:` | opens the browser |

Both are registered **before** the tray exists — `systray` calls
`finishLaunching` when it creates the status item, and an event without a
handler is lost. `systray` sets no delegate of its own.

Apple Event handlers for `oapp` and `rapp` do **not** work: AppKit takes
those two itself and hands them only to the delegate, registered before or
after `finishLaunching` alike (probed, [spike-systray.md](spike-systray.md)).

A link that starts the app cold brings `GURL` before
`applicationDidFinishLaunching:`, and the key says `NO` — so no browser
window opens, only the notification. The reopen matters because
LaunchServices starts no second process for a running app; the instance
file of web-design.md §2.4 never comes into play there, and without the
delegate a second double click would do nothing.

Windows and Linux stay as they are: a click starts `turbine open` briefly,
which writes the library and notifies. With the detached manifest no
window opens for it.

### 3.3 Notifications

On macOS, inside the bundle with the app's loop, through
`UNUserNotificationCenter` under the tool's own name, with a click opening
the notification's page ([notifications-design.md](notifications-design.md));
`systray`'s `NSUserNotification` never arrives on current macOS. Elsewhere
the existing way: `osascript` (sender "Script Editor"), the systray balloon
or a toast on Windows, `notify-send`.

### 3.4 Errors without a terminal

`cli.Die` ends the process with a line on stderr, which after a double
click nobody sees. In desktop mode it goes through `desktop.Alert`, a
modal dialog:

- macOS: `osascript` `display alert`, text passed as `argv`
- Windows: `MessageBoxW` through `golang.org/x/sys/windows`
- Linux: `zenity` or `kdialog` where present, else `notify-send`, else the
  log

This covers a taken port (announced in web-design.md §6.2) and a broken
settings file.

### 3.5 The log file

Without a terminal stderr goes nowhere. In desktop mode `slog` also writes
to `turbine.log` in the configuration directory; a file over 1 MB is
truncated at the start, so it holds the last run. The status page links to
it, so it can be passed on when something is wrong.

---

## 4. Integration with the system

The three switches sit together in the "This computer" card of the
settings page, next to the tray switch, and are all applied by that card's
own Save: every visible switch whose posted value differs from what the
system reports is tried, even once another has failed — a switch that
works must not be held hostage by one that does not — and the state shown
afterwards always comes back from the system, never from what was posted.
Every switch is off by default and takes effect at once. So a ZIP install
is removed by switching everything off and deleting the folder.

| Switch | macOS | Windows | Linux |
|---|---|---|---|
| **Open `nzblnk:` links with turbine** | the bundle declares `CFBundleURLTypes`; the switch sets the default (`LSSetDefaultHandlerForURLScheme`) and remembers the previous handler, as today | `register` as today (HKCU) | `register` as today (`xdg-mime`); the packages' launcher declares the MIME type already |
| **Start at login** | LaunchAgent in `~/Library/LaunchAgents` | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` | `~/.config/autostart/turbine.desktop` |
| **In the Start menu** | — (`/Applications` suffices) | `.lnk` in the user's Start menu | — (part of the packages) |

Switching the link switch off hands the scheme back to the remembered
predecessor (`previous-handler`). A predecessor that is turbine itself — an
old applet (`us3.turbine`), or an older turbine path — is never handed
back: it may already be gone, and handing it back would point the scheme
at nothing. Without a predecessor, Windows and Linux simply remove
turbine's own registration; macOS cannot delete a default, only replace
it, so the bundle stays the handler and the settings page says so
(`handler.ErrNoPredecessor`, shown as a note under the switch).

Each switch's state is read from the system, not kept in `settings`: the
link switch is on when the current handler is turbine's own
(`Own(Current(scheme))`), start at login is on when its entry exists, the
Start menu switch is on when its `.lnk` exists. Asking can mean a
subprocess (`osascript`, `reg.exe`), so the answer is cached for 30
seconds and dropped after each switch; a read that overlaps a switch is
not cached, and a save compares against a fresh read. There is no
`Autostart` key in `settings` (§6) — two sources for the same state would
drift apart the moment someone removes the entry by hand outside turbine.

A switch the system cannot serve is not shown. Without the handler tools
(`xdg-mime` missing, FreeBSD, DSM) there is neither the link switch nor the
library page's hint; on Linux without a graphical session (no `DISPLAY`,
`WAYLAND_DISPLAY` or `XDG_CURRENT_DESKTOP` — SSH, a server) there is
neither the link switch nor start at login. Where no switch remains, the
settings page gets no system switches at all and the card keeps only the
tray switch and the quit button. Notes and errors of the switches come in
the page's language, not the process's: an app started from Finder has no
`LANG`.

### 4.1 `turbine register`

Stays as a CLI command and does what the switch does. Run from inside an
`.app` bundle (`os.Executable` below `*.app/Contents/MacOS/`) it builds no
AppleScript applet but makes the bundle itself the default. If it finds an
applet of the old kind — bundle ID `us3.turbine` in `~/Applications` — it
unregisters and deletes it; that resolves the clash of two `turbine.app`.
The desktop bundle has its own ID, `us3.turbine.app`. Without a bundle —
CLI users, DSM — nothing changes.

### 4.2 Start at login

The entry starts `serve -no-browser`. On macOS the LaunchAgent
(`~/Library/LaunchAgents/us3.turbine.plist`, label `us3.turbine`,
`RunAtLoad`, `ProcessType Interactive`) runs
`/usr/bin/open -a <bundle> --args -no-browser`, not the binary itself:
only then does LaunchServices know the process as *the* app, and a clicked
link lands in it instead of a second process. Confirmed in stage 2
(`cmd/turbine/bundle_darwin_test.go`,
`TestAStartThroughOpenReceivesTheLinks`, opt-in `US3_LAUNCHSERVICES=1`):
starting the bundle with exactly this command gives a process that
receives a clicked link itself — `link_received` in the log, the same PID,
no second process — and the launch itself logs as a plain start, carrying
`-no-browser`. Verified from `open -a` invoked by the test, not from a real
launchd login — a real login (log out, log in) is still on the manual
macOS acceptance for this stage. The switch itself
never runs `launchctl load`; the entry takes effect at the next login,
since the app already runs. Writing the plist makes macOS 13 and later
show "App Background Activity: … can run in the background" once; that
is the system noticing the new agent, not an error, and the user can
revoke it under Login Items & Extensions.

On Windows the Run entry lives under
`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, value `turbine`. On
Linux it honors `$XDG_CONFIG_HOME` where set, else `~/.config/autostart/`;
there is no Start menu switch on Linux — the packages already bring a
launcher.

### 4.3 A moved app

While a switch is on, every start in desktop mode rewrites its entry with
the current path — start at login and the Start menu `.lnk` always; the
link handler only outside a bundle, since LaunchServices already follows a
moved bundle on its own and re-claiming it would be redundant. Started
from a terminal, nothing is rewritten. Whoever moves the app otherwise
repairs nothing.

### 4.4 A hint instead of automation

As long as `turbine` is not the `nzblnk:` handler, the library page shows a
quiet hint with a button: "Links do not open with turbine yet." That is
the viewer's main case — and a handler that was there before (NewsLazer,
say) is still not pushed aside unasked.

The Start menu `.lnk` is written through PowerShell's `WScript.Shell`, as
notifications already use PowerShell there; no COM binding.

---

## 5. Packages and build

> Superseded for Windows and macOS by [release-design.md](release-design.md)
> (as built, §12). The Linux packages below stay a sketch.

`make release` builds everything on the Mac, `CGO_ENABLED=0`, into
`dist/`:

| Artifact | Contents |
|---|---|
| `turbine-<ver>-macos-arm64.zip` (no Intel Mac build) | `turbine.app`: `Info.plist` (`us3.turbine.app`, `LSUIElement`, `CFBundleURLTypes` for `nzblnk`), `.icns`, the binary in `Contents/MacOS/turbine`; a short `README.txt` on `xattr -c` |
| `turbine-<ver>-windows-amd64.zip`, `…-arm64.zip` | `turbine.exe` with the manifest (detached, PerMonitorV2, asInvoker) and the icon embedded |
| `turbine_<ver>_amd64.deb`, `…_arm64.deb`, `.rpm` likewise | `/usr/bin/turbine`, `turbine.desktop` with `MimeType=x-scheme-handler/nzblnk`, the icon as SVG under `hicolor`; `fuse3` recommended, not required |

- **Two macOS ZIPs, no universal binary.** That would take `lipo`, which
  comes with the Xcode command line tools. Whoever does not know their Mac
  takes arm64.
- **Windows resources as a `.syso` in `cmd/turbine/`**, checked in and
  produced by `go generate` with `akavel/rsrc`. A plain `go build` on
  Windows then gets the manifest as well, and the console behaviour is
  never wrong. A `.syso` applies to `GOOS=windows` only. Stage 3 replaced
  `akavel/rsrc` with `tc-hib/go-winres`, which also writes a version
  resource ([release-design.md](release-design.md) §12.2).
- **Tools through `go run package@version`** in the Makefile (`rsrc`,
  `nfpm`), pinned. They stay out of `go.mod`.
- **Icons rasterized once from `icon.svg` and checked in** under
  `build/desktop/` — tray template, app icon in every size — so the build
  needs no rasterizer. `.icns` and `.ico` are plain containers of PNGs; a
  small Go tool under `build/` writes them.
- **Version** from `git describe --tags` through `-ldflags -X`; `turbine
  help` shows it. The first tag is `v0.1.0`.
- **Publishing is not part of this stage.** `make release` only builds;
  where the files go is decided when it
  is time.

---

## 6. Tests

**Unit tests, in the normal `go test`:**

- desktop mode yes or no (TTY, setting, flags) as a pure function;
- the new settings key `Tray` — load, save, defaults (§4: autostart and the
  Start menu switch keep no key of their own; their state comes from the
  system, not from `settings`);
- the start-at-login entries as text per system (LaunchAgent plist, Run
  value, `.desktop`), and their rewrite with a moved path;
- `register` inside a bundle: no applet, an old applet found and removed —
  against the existing `handler.System` double;
- the launch decision (default launch → browser, link launch → none) as
  Go logic, without AppKit;
- the quit button over `httptest`;
- every new message with its catalog entry at once.

**Against the real thing**, opt-in and skipping cleanly where the
environment is missing, after the pattern of `US3_LAUNCHSERVICES`:

- **macOS:** build the bundle, register it in `~/Applications`, open a
  link under a test scheme cold and warm — `link_received` arrives in the
  log for each, one process only, the launch logged with `default=false`,
  and no token in the log. `US3_CONFIG_DIR` (`library.Dir()`) isolates
  this bundle's files: LaunchServices fixes a bundle's `HOME` back to the
  real login one even under `LSEnvironment`, but other `LSEnvironment`
  variables do arrive ([spike-systray.md](spike-systray.md)), so this
  variable redirects settings, library, access, instance and log without
  touching `HOME`.
- **Windows** over SSH on alpha: output and exit code with the manifest;
  the registry entries for start at login and handler — create, read,
  remove. The real run against `alpha` is pending stage 1's manual
  acceptance (task 10) — the host was unreachable during implementation.
- **Packages:** install `.deb` and `.rpm` in Docker (Debian, Fedora),
  `turbine help` runs, the files are where they belong.

**By hand, as a checklist in the plan** — Session 0 on Windows,
Gatekeeper and a real desktop cannot be automated:

- macOS: download the ZIP, `xattr -c`, drag to `/Applications`, double
  click → tray and browser; again → browser only (the reopen); click a
  link → notification, the entry in the library, no browser on a link
  start; switch the tray off and on again → the wheel returns,
  template-tinted; start at login on, log out, log in.
- Windows: ZIP, SmartScreen "Run anyway", double click without a console
  window, a sharp tray at 200 %, a link click opens no window, Start
  menu, start at login.
- Linux: `.deb` on a real desktop (Ubuntu with AppIndicator, or KDE) —
  untested so far.

---

## 7. Order of implementation

Each stage can ship on its own; the tree stays green after every step.

1. **Desktop mode in `serve`:** the decision (§2.1), the main thread
   (§2.2), `desktop` with tray and menu (§3.1), the Windows console
   (§2.4), `Alert` (§3.4), the log file (§3.5), the quit button (§2.5),
   the URL handler, the app delegate and in-process links (§3.2), notifications
   (§3.3).
2. **Integration:** the "This computer" card with its three switches (§4),
   `register` inside a bundle (§4.1), start at login (§4.2), the rewrite
   of moved paths (§4.3), the hint (§4.4).
3. **Packages:** icons, `.icns`/`.ico`, the `.syso`, the bundle, nfpm,
   the version, `make release` (§5), then the checklist on all three
   systems.
