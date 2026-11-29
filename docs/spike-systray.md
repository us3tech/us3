# Spike: a tray icon for turbine without cgo

A desktop build of `turbine` should live in the menu bar or the
notification area: a menu with "Open", a way to quit, no terminal window.
The question is whether a pure-Go library carries that on all three systems,
next to the HTTP server `turbine serve` already runs, with `CGO_ENABLED=0`
so the release builds keep cross-compiling from one machine.

No code survives from this spike. The probe was one `main.go` of about 70 lines:
an HTTP server on `127.0.0.1`, a tray icon with "Open turbine", "Notify"
and "Quit", and a double click that opens the browser. Library under test:
[`gogpu/systray`](https://github.com/gogpu/systray) v0.3.0 (MIT), which
reaches AppKit and Win32 through `go-webgpu/goffi` and speaks D-Bus through
`godbus/dbus` — no C compiler anywhere. Built with Go 1.27.1, 2026-09-27.

## What's proven

| System | Result |
|---|---|
| macOS 26 (arm64), bare binary | ✅ icon in the menu bar, menu works, "Open" starts the browser, "Quit" ends the process, no Dock icon |
| … notification | ❌ nothing appears — macOS delivers notifications only to a bundled app |
| Windows 11 (amd64, 200 % scaling) | ✅ icon, right-click menu, browser, quit — **sharp only with DPI awareness**, see below |
| Linux (amd64, Docker, no desktop) | ✅ the item registers with a `StatusNotifierWatcher`, exposes its icon pixmap and a `com.canonical.dbusmenu` menu with all three entries |
| … without a tray host or D-Bus | ✅ the library logs a warning, the HTTP server keeps running |
| All three with `CGO_ENABLED=0` | ✅ cross-compiled from macOS |

The HTTP server and the tray share the process without trouble. The tray
needs the main thread (`runtime.LockOSThread` in `init`, then
`tray.Run()` from `main`); the server runs in a goroutine.

## Windows: DPI awareness is not optional

On a scaled desktop Windows treats an unaware process as 96 dpi and
stretches its tray icon and menu — blurry at 200 %. One call at startup
fixes it:

```go
proc := windows.NewLazySystemDLL("user32.dll").NewProc("SetProcessDpiAwarenessContext")
proc.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 == (HANDLE)-4
```

The release build should declare the same in an application manifest
(`<dpiAwareness>PerMonitorV2</dpiAwareness>`), which also covers dialogs
Windows opens before `init` runs.

A binary started over SSH runs in session 0 and shows no tray icon at all.
Testing needs a login on the desktop itself.

## Windows: one exe for the double click and the terminal

`turbine` is a CLI as well (`login`, `open`, `register`). A GUI-subsystem
build (`-H windowsgui`) opens no console on a double click, but a shell
does not wait for it, its output is lost unless redirected, and
`AttachConsole` leaves it reading stdin in competition with the shell —
`turbine login` would break. A console build does all that right, but opens
a console window when started from Explorer.

Windows 11 24H2 added a manifest setting for exactly this
([Console Allocation Policy](https://learn.microsoft.com/en-us/windows/console/console-allocation-policy)):

```xml
<consoleAllocationPolicy xmlns="http://schemas.microsoft.com/SMI/2024/WindowsSettings">detached</consoleAllocationPolicy>
```

Probed on Windows 11 25H2 (build 26200) with three console-subsystem builds
of one program, the manifest embedded with `akavel/rsrc`:

| Started from | no manifest | no manifest, `FreeConsole` when alone | `detached` |
|---|---|---|---|
| Explorer (double click) | own console window | own console, released at once | **no console at all** |
| Windows Terminal | inherits it, reads stdin | same | **same** |
| `cmd`, PowerShell, SSH | exit code arrives | same | **same** |

So one console-subsystem `turbine.exe` with the `detached` manifest serves
both. Before 24H2 the setting is ignored; there `GetConsoleProcessList`
returning 1 means Explorer started the process, and `FreeConsole` releases
the window after a brief flash.

## macOS: the app can take links itself

[spike-urlhandler.md](spike-urlhandler.md) found that a bare Go binary in a
bundle never sees a clicked link: LaunchServices delivers it as an Apple
Event, and there was no run loop to receive it. The tray changes that —
`systray` runs `[NSApp run]` on the main thread anyway, and the same
`goffi` calls it uses for menu clicks can register a URL handler.

The probe added one Objective-C class at run time
(`objc_allocateClassPair`, `class_addMethod` with an `ffi.NewCallback`
as `handleGetURL:withReplyEvent:`), registered an instance with
`NSAppleEventManager setEventHandler:andSelector:forEventClass:andEventID:`
for `kInternetEventClass`/`kAEGetURL` **before** the tray was created
(`systray` calls `finishLaunching` there), and read the link with
`paramDescriptorForKeyword:'----'` → `stringValue` → `UTF8String`. About 60
lines of Go on top of the tray probe, no cgo. Bundle in `~/Applications`
with `CFBundleURLTypes` for a test scheme `us3probe:` and `LSUIElement`,
registered with `lsregister -f`, macOS 26 arm64:

| Link opened | Result |
|---|---|
| app not running (`open us3probe:…`) | ✅ started, link arrived 1 s after start, after the tray was up |
| app running | ✅ same process received it, no second instance |

### Plain start and reopen

A link start must not open the browser, and a second double click on the
running app should. Apple Event handlers for `oapp` and `rapp` never fired,
registered before `finishLaunching` or after it: AppKit handles both
itself. The app delegate does receive them — `systray` sets none, so the
probe set its own before creating the tray:

| Case | What arrived |
|---|---|
| plain start (`open -a`) | `applicationDidFinishLaunching:`, `NSApplicationLaunchIsDefaultLaunchKey` = `YES` |
| start by a link | `GURL` first, then `applicationDidFinishLaunching:` with the key `NO` |
| `open -a` on the running app | `applicationShouldHandleReopen:hasVisibleWindows:` |

So the desktop `turbine.app` can own `nzblnk:` itself and the AppleScript
applet is no longer needed there. Untested: the bundle in `/Applications`
instead of `~/Applications`, and after a download with `xattr -c`.

### `LSEnvironment` works, except for `HOME`

An `Info.plist` `LSEnvironment` dict with `HOME` was meant to isolate a
test bundle's library, settings and log in a temp directory, so the real
ones stay untouched (desktop stage 1, task 9). On macOS 26.6.2 (arm64,
build 25G83) that specific key has no effect: `lsregister -f` (twice, with
a one-second pause before the first click, and even with the bundle
deleted and re-created) still starts the process with the real login
`HOME`, confirmed by reading the launched process's environment (`ps
eww`), not just by an inference from where it wrote its log.

A probe bundle with a second, made-up `LSEnvironment` variable
(`US3_PROBE=yes`) showed this is specific to `HOME`, not a general failure
of `LSEnvironment`: the probe variable arrived in the launched process
(`ps eww` again) while `HOME` in the same process stayed the real login
one. macOS appears to fix up `HOME` for a bundle after `LSEnvironment` is
applied, rather than ignoring the key outright.

So a test bundle isolates turbine's files with its own variable instead:
`US3_CONFIG_DIR` (`library.Dir()`) overrides the configuration directory
outright when set, and `LSEnvironment` carries it into the bundle exactly
as it does `US3_PROBE`. `HOME` itself is left alone.

## Linux: the host decides

Linux has no tray of its own. The item speaks StatusNotifierItem over the
session bus; KDE shows it natively, GNOME only with the AppIndicator
extension, some minimal window managers not at all. The spike stood in a
minimal watcher written in Python for the missing desktop; a real desktop
is still untested. Since the absence of a host is only a warning, a Linux
build can offer the tray and fall back to the web UI silently.

## Icons

- macOS wants a **template icon**: black on transparent, the system inverts
  it for a dark menu bar. Whether `SetTemplateIcon` actually follows the
  switch between light and dark is still unchecked.
- Windows and Linux take a normal icon plus a dark-mode variant
  (`SetIcon`, `SetDarkModeIcon`).

Both come from `web/assets/static/icon.svg`, rendered to PNG.

## What follows for the desktop build

- **macOS** needs an `.app` bundle anyway: for notifications, for an icon
  in Finder, and for `LSUIElement` so the app stays out of the Dock.
  Its run loop can receive `nzblnk:` links directly (see above).
- **Windows** needs a manifest (DPI, `asInvoker`, `consoleAllocationPolicy`)
  and stays a console-subsystem build.
- **Linux** can ship the plain binary.
- The dependency is young (v0.3.0) and pulls in `goffi`. It stays confined
  to the desktop build of `cmd/turbine`; `shared` and the headless build
  don't see it.
