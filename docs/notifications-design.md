# Native macOS notifications — design

**2026-11-14.** Agreed in conversation. Reverses the non-goal "macOS
notifications under pmpwrk's own name" of
[release-design.md](release-design.md) (Non-goals) and replaces the
pending question of [desktop-design.md](desktop-design.md) §3.3.

**Goal:** on a Mac, a notification of pmpwrk or turbine shows the tool's own
name and icon instead of "Script Editor", and a click on it opens the page
it is about.

**Why now:** the spike of 2026-11-14 showed that `UNUserNotificationCenter`
works from an ad-hoc signed bundle without a developer certificate — the
reason given for the non-goal no longer holds.

**Success:** with the release app from the ZIP installed in
`/Applications`, pmpwrk asks once for permission; a red upload then shows
"pmpwrk" with its icon, and a click opens that upload's aftercare page in
the default browser. turbine's notifications show "turbine".

## 1. What the spike settled

Throwaway ObjC app, clang, `codesign -s -`, macOS 26:

- Started from `/tmp`: refused at once, `UNErrorDomain` code 1 ("Notifications
  are not allowed for this application"), status 0, no prompt.
- Started from `~/Applications`: prompted; once allowed, the notification
  shows the bundle's name (and the bundle's icon, the spike had none).
- Rebuilt with a different CDHash: still allowed, no new prompt — the
  permission belongs to the bundle id.
- `NSUserNotificationAlertStyle=alert` in Info.plist has no effect (banner).
  "Persistent" is a choice in System Settings only. Not pursued.

## 2. Goals, non-goals, anti-goals

**Goals**

- Both tools, inside a bundle: notifications through
  `UNUserNotificationCenter`, sender = the bundle.
- Permission asked at the first desktop start of the bundle.
- A click opens the page the notification belongs to, if it has one.

**Non-goals**

- Bringing an already open browser tab to the front. Discussed and dropped:
  browsers ignore `window.focus()` without a user gesture; AppleScript per
  browser or an installed web app with `launch_handler` would work but cost
  more than it gives. A click opens a new tab; red notices are rare.
- Persistent ("alert") style — System Settings only.
- Action buttons, grouping, sounds beyond the default.
- Windows and Linux: unchanged.

**Anti-goals**

- A silent fallback to `osascript` after the user denied permission: that
  would bring back "Script Editor" against an explicit "no".
- cgo or a helper app: release builds use `CGO_ENABLED=0` and ship one
  binary per tool.
- A notification text reaching a shell or a script interpreter (today's
  `osascript` passes text as argv; the native path passes `NSString`s).

## 3. Approaches

1. **Objective-C runtime through goffi, blocks built by hand** — chosen.
   `internal/shared/desktop/objc_darwin.go` already calls the ObjC runtime
   without cgo and registers classes with Go methods. What it lacks are
   blocks: `requestAuthorizationWithOptions:completionHandler:` needs one,
   and the delegate methods receive completion-handler blocks to call. A
   global block is a plain struct and can be built in Go memory.
2. **cgo with a small ObjC file** — rejected: breaks `CGO_ENABLED=0` and
   cross-building the release from one machine.
3. **A helper app (Swift or ObjC) inside the bundle** — rejected: a second
   binary to build, sign and ship, for one API.

## 4. The design

### 4.1 Which path

`desktop` decides per process, once:

| situation | path |
|---|---|
| macOS, executable inside a bundle (`BundleOf(exe) != ""`) and a desktop loop (`Mode.Loop()`) | native |
| macOS, anything else (outside a bundle, `go run`, tests) | `osascript`, as today |

Without a loop there is no tray and no notification today; nothing changes
there. The bundle's binary started from a terminal with `-tray` loops, so
it takes the native path and asks like a desktop start (§4.2). *(Builder
check; my call.)*
| Windows, Linux | unchanged (`pathFor`) |

On the native path the authorization status decides each notification:

| status | effect |
|---|---|
| authorized / provisional | post |
| not determined | ask (§4.2), post if granted |
| denied | post nothing; log `notify_denied` once per process |

An error from the framework (e.g. code 1 when the bundle lies somewhere
macOS refuses) is logged as `notify_failed` with the error; no fallback to
`osascript` either. This replaces today's `viaOsascript` branch of
`Tray.Notify` and the body of `handler.mac.Notify` when inside a bundle.

### 4.2 Permission

Every start that takes the native path (§4.1) calls
`requestAuthorizationWithOptions:` (alert | sound) once, before the first
notification; macOS shows its prompt only while the status is "not
determined", so asking each time is harmless and covers a reset.

### 4.3 Posting

A `UNMutableNotificationContent` with title and body (the strings the
callers pass today), `userInfo` = `{"url": <page>}` when there is one, the
default sound; a `UNNotificationRequest` with a fresh identifier and no
trigger. The completion handler only logs an error.

`Tray.Notify` returns at once. The native posts are serialized (one request
in flight) and check the settings each time; only `TestNotify` waits for the
completion handler, bounded (8 s, then `ErrNotifyTimeout`).

### 4.4 Click

A `UNUserNotificationCenterDelegate`, set on the current center before the
app finishes launching (the same moment `Listen` sets the app delegate, so
a click that starts the app cold is not lost):

- `userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:`
  — reads `url` from `userInfo`; if set, opens it with `desktop.Browse`;
  calls the completion handler.
- `userNotificationCenter:willPresentNotification:withCompletionHandler:`
  — answers banner | list | sound, so a notification still shows while the
  app counts as active.

A click on a notification without `url` does nothing beyond what macOS
does.

The page is the tool's own web address (`cli.PageAddress`) plus a path:

| notification | page |
|---|---|
| pmpwrk: one upload turned red (`notifyRed`, one notice) | `/aftercare/{id}` |
| pmpwrk: several turned red | `/aftercare` |
| pmpwrk: pause could not be saved/removed | none |
| pmpwrk: test notification (§4.6) | `/settings` |
| turbine: any (`open.go` `report`, link results) | none |

So the notifier interface grows an optional page: `Notify(title, msg)`
stays for callers without one; pmpwrk's red notice passes its page.
Windows and Linux ignore the page (the systray balloon and the toast keep
their current click behaviour).

### 4.5 turbine

Inside a bundle, turbine.app itself is the `nzblnk:` handler
(`handler.mac`, `m.bundle != ""`): links reach the running or cold-started
app through `Listen` → `onLink` → `trayNotifier` → `Tray.Notify`, the
native path. The AppleScript applet that runs `turbine open` is built only
for a turbine outside a bundle, which keeps `osascript` anyway. So
`handler.mac.Notify` and `registeringNotifier` stay unchanged. *(Builder
check; confirmed in the code.)*

### 4.6 Test notification

pmpwrk's settings page gets a button "Test notification" in its desktop
section, shipped in the release. It sends one notification through the
same path as a red notice, with `/settings` as its page, so anyone can see
whether macOS or Windows lets pmpwrk's notifications through. It is a
`POST` behind the page's password and origin check like every other
action, shown only where pmpwrk runs with a tray (where there is no
notifier the button is absent). On macOS with permission denied the page
says so instead of pretending success. Button and answer go through i18n
with their German entries. *(Decided after the builder check.)*

### 4.7 Bundle and signing

The bundles come from `build/release` (`plist.go`, ids `us3.pmpwrk.app`,
`us3.turbine.app`, `CFBundleIconFile` `app`). No Info.plist key is needed
for notifications. The spike ran with `codesign -s -`; `signAdHoc`
(`build/release/release.go`) leaves a bundle unsigned where `codesign`
fails (Xcode CLT license not accepted on the build Mac). Whether an
unsigned bundle with only the linker's signature on the binary is allowed
to notify is not known; acceptance uses a ZIP whose bundle `codesign -v`
accepts, and the builder records what happens without one. The release build of
2026-11-14 (0.1.0-notify) produced ad-hoc signed bundles; `codesign -v`
accepts them.

## 5. Constraints

- `CGO_ENABLED=0`; goffi v0.6.3 as today; Go only.
- Block layout per the Clang block ABI: `isa` = `_NSConcreteGlobalBlock`
  (from libSystem), `flags` = `BLOCK_IS_GLOBAL|BLOCK_HAS_SIGNATURE` (with a signature string per block shape), `invoke` = a goffi
  callback, a descriptor with size; the block and its descriptor live for
  the process. A received block is called through its `invoke` pointer
  (offset 16 on 64-bit) with the block itself as first argument.
- Framework: `UserNotifications.framework` loaded at runtime like AppKit.
- `slog` events English, not through i18n (`notify_denied`,
  `notify_failed`); no new user-visible text expected. If one appears it
  goes through i18n with its German entry.
- Code, comments and tests English; tests that need a real bundle or
  notification centre skip outside one.

## 6. Left to the builder

- File layout inside `internal/shared/desktop` and the exact Go signatures
  of the notifier with a page.
- How the authorization status is cached per process.

## 7. Acceptance

On the Mac, with the release ZIP of this branch:

1. Install `pmpwrk.app` in `/Applications`, start it: the permission
   prompt names pmpwrk. Allow.
2. "Test notification" in the settings (§4.6) → notification "pmpwrk" with its icon;
   click → `/settings` in the browser. A real red upload, if one comes
   along, opens `/aftercare/{id}`.
3. A dev build outside the bundle with `-tray`: notifications still
   arrive, as "Script Editor".
4. Deny permission in System Settings → no notification, `notify_denied`
   in the log.
5. turbine.app: a link in the running app → notification "turbine".
