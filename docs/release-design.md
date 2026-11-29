# Stage 3: pmpwrk on Windows, and the release build

Status: design, 2026-11-02; built as stage 3 (§12 lists what changed on
the way). Builds on [desktop-design.md](desktop-design.md)
(§5 "Packages and build" is the earlier sketch for turbine; this document
supersedes it where they differ) and
[pumpwerk-tray-design.md](pumpwerk-tray-design.md) (§4 left Windows,
start at login and the app bundle to this stage).

## 1. Why, and for whom

The uploaders want pmpwrk on their **private Windows PCs** — the ordinary
desktop they sit at, not a server: tray icon, start at login, a
notification when an upload turns red, the web interface in the browser.
The owner tests both tools on their Mac (not for anyone else, for now).

Today pmpwrk does not even build for Windows, and nothing produces a file
one could hand over. This stage changes both:

1. pmpwrk runs on a Windows desktop as it runs on the Mac.
2. `make release` produces versioned ZIPs of both tools for Windows and
   macOS that can be handed over as they are.

**Success:** an uploader unzips `pmpwrk-<ver>-windows-amd64.zip`, starts
`pmpwrk.exe` (getting past SmartScreen with the README's help), sees the
tray icon, lands on the setup page in the browser, uploads, and gets a
Windows notification from "pmpwrk" when an upload turns red. After the
next login pmpwrk is running again, if they left start at login on.

## 2. Goals, non-goals, anti-goals

**Goals**

- pmpwrk builds and runs on `windows/amd64` and `windows/arm64`.
- pmpwrk in a Windows desktop session: tray, desktop mode, start at login,
  notifications — the same behaviour the Mac has.
- Scripts (`Script.Pre`, `Script.Post`, `Script.Notice`) work on Windows,
  including the timeout that ends a script together with everything it
  started.
- Start at login for pmpwrk on macOS and Windows (it has none today).
- Icons for both tools in every format the platforms want.
- Windows notifications show the tool's own name and icon.
- A version, set from the git tag, visible in both tools.
- `make release` on the Mac builds all ZIPs into `dist/`.

**Non-goals (later or never, decided)**

- **Code signing.** No certificate is bought. A self-signed one would not
  help: SmartScreen ignores it, and trusting it would mean installing a
  root certificate on every uploader's PC, which is a risk of its own.
  Executables stay unsigned; the README explains the first start (§7).
- ~~macOS notifications under pmpwrk's own name~~ — reversed on
  2026-11-14: an ad-hoc signed bundle may notify after all
  ([notifications-design.md](notifications-design.md)).
- **Linux packages** (`.deb`, `.rpm`). Neither tool has been tried on a
  real Linux desktop; nobody asks for it yet. desktop-design.md §5 keeps
  the sketch.
- Automatic updates, a download page, publishing anywhere. `make release`
  only builds; the owner hands the files over themselves.
- pmpwrk as a Windows service, or running with nobody logged in.
- An installer (MSI, MSIX, Inno Setup). A ZIP with the exe is the package.

**Anti-goals (would make it a failure even if it works)**

- A console window that stays open when an uploader double-clicks
  `pmpwrk.exe` or when it starts at login. On Windows 11 24H2 and later
  none appears at all; before 24H2 it flashes briefly and closes, as
  turbine's has since stage 1 (desktop-design.md §2.4) — accepted.
- A script timeout that leaves the script's children running on Windows.
- A notification that names PowerShell or an unknown sender.
- Anything that needs administrator rights: no HKLM, no elevation.
- Changing what pmpwrk does on the Mac or on a NAS from the terminal; the
  existing behaviour and tests stay as they are.

## 3. pmpwrk on Windows

### 3.1 Scripts

`internal/pumpwerk/script` starts the script in its own process group
(`Setpgid`) and kills the group on cancel and timeout (`syscall.Kill`).
Both are Unix-only; that is the only thing keeping pmpwrk from building.

- Split the process handling into `proc_unix.go` / `proc_windows.go`.
- On Windows the script runs in a **job object** with
  `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`; cancel and timeout terminate the
  job, which ends the script and every process it started. The child must
  be in the job before it can start children of its own (start suspended,
  assign, resume — or an equivalent the builder verifies).
- **What runs how:** a path ending in `.ps1` runs as
  `powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File
  <path>`; everything else (`.exe`, `.bat`, `.cmd`) is started directly,
  as Go's `os/exec` does. No console window for the script
  (`CREATE_NO_WINDOW`), since pmpwrk itself has none.
- Environment (`US3_EVENT`, `US3_REASON`, …, and the `SecretEnv` filter)
  is the same on both systems. Output capture and redaction unchanged,
  except that each logged line loses a trailing CR — Windows scripts end
  their lines in CRLF (found on alpha).
- `docs/scripts.md` gets a Windows section with a `.ps1` and a `.bat`
  example.

### 3.2 Desktop session

`desktop.Session()` today knows macOS (no terminal) and Linux (no
terminal and a display). Windows: **no console attached and not in
session 0** (a service, or a start over SSH, runs in session 0 and has no
desktop — that has cost an error before). `Detach()` already exists for
Windows.

### 3.3 The executable

`cmd/pumpwerk` gets what `cmd/turbine` already has: a manifest
(console-subsystem binary that Explorer starts without a console window,
PerMonitorV2 DPI awareness, `asInvoker`), produced into checked-in
`rsrc_windows_{amd64,arm64}.syso` by `go generate` with
`tc-hib/go-winres@v0.3.3` (`go-winres make`, driven by
`cmd/<tool>/winres/winres.json`; §12.2). New for both tools: **the app
icon in the `.syso`** and a **version resource** whose `FileDescription`
is the tool's name, so Explorer and the Task Manager show "pmpwrk" /
"turbine" (§12.1 for the version number).

### 3.4 Start at login

turbine has it in `internal/turbine/handler` (`Switch`, `runKeySwitch`,
`launchAgentSwitch`). pmpwrk may not import turbine's packages
(the layering rule,
[shared-webui-design.md](shared-webui-design.md) §5), so the switch implementations move to
`internal/shared/desktop`, and turbine uses them from there unchanged.

- Windows: value `pmpwrk` under
  `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, pointing at the
  exe's current path.
- macOS: `~/Library/LaunchAgents/us3.pmpwrk.plist` starting
  `pmpwrk.app` through `open -a`, like turbine's.
- Its state comes from the system, never from `pmpwrk.conf`
  (desktop-design.md §4).
- **Default on first desktop start: on** — the uploader's PC should pick
  pmpwrk up again after a reboot without them having to find the switch.
  This writes the entry once, at the first start in a desktop session
  (the same first-start moment that writes the `notices` marker); after
  that, only the switch changes it. A moved exe is rewritten as turbine
  does (desktop-design.md §4.3).
- The settings page gets a "This computer" switch "Start at login",
  shown only in desktop mode, as turbine's card has it.

### 3.5 Notifications on Windows

Today turbine's handler shows toasts through PowerShell under
PowerShell's AppUserModelID, and the tray path goes through systray. Both
tools get **their own AUMID**, `us3.pmpwrk` and `us3.turbine`, registered
without admin rights under
`HKCU\Software\Classes\AppUserModelId\<id>` with `DisplayName` and
`IconUri` (a PNG next to the exe or in the config directory — `IconUri`
does not take an `.ico` or an embedded resource; found while testing
stage 2). Registration happens at every desktop start (cheap, keeps a
moved path right). Every Windows notification of either tool goes out
under that AUMID.

Which notification path to keep (PowerShell toast with the new AUMID, or
systray's balloon with the process' explicit AUMID) was decided on
`alpha`: the balloon, §12.8. The requirement stays: name and icon of the
tool, no console flash, and it arrives with Focus Assist off.

### 3.6 What does not change

Configuration directory (`%AppData%\us3`, via `appfile.Dir`), the first
start opening the setup page in the browser, the web interface, the
aftercare, the second provider: all platform-neutral already. Paths in the
UI and in `pmpwrk.conf` must accept Windows paths (`C:\…`); the builder
checks the source-folder and script fields against that.

## 4. Icons

Sources exist: `gfx/pmpwrk-icon.svg` (app icon pmpwrk),
`build/desktop/turbine/app.svg` (app icon turbine: the website's coloured
wheel on the 824 px tile of macOS's 1024 px grid; a bare mark without its
own tile is shown shrunk onto a dark plate by macOS 26), the two
`web/assets/static/icon.svg` (the marks for the web interfaces), the tray
PNGs under `cmd/*/icons/`. As desktop-design.md §5 decided: **rasterized
once and checked in** under `build/desktop/<tool>/` (PNG in 16–1024), and
a small Go tool under `build/` writes `.icns` and `.ico` from those PNGs,
so the build needs no rasterizer. If an SVG renders badly at 16 px, the
builder may hand-tune the small sizes; the owner looks at the result in
the acceptance.

## 5. macOS bundles

`pmpwrk.app` joins `turbine.app`: `Info.plist` with
`CFBundleIdentifier` `us3.pmpwrk.app`, `LSUIElement`, the version from the
tag, the `.icns`; binary in `Contents/MacOS/pmpwrk`. No URL type (pmpwrk
handles no links). Ad-hoc signed with `codesign -s -` if `codesign` is
usable, otherwise unsigned — Apple Silicon runs an unsigned Go binary
because the Go linker signs ad hoc itself. One ZIP per tool (arm64
only: no Intel Mac build), no universal binary (desktop-design.md §5:
`lipo` needs the Xcode tools).

## 6. Version and `make release`

- **Version** from `git describe --tags --always --dirty` through
  `-ldflags -X` into a variable in `internal/shared` both tools read. A
  build without ldflags says `dev`. The first tag is `v0.1.0`; the
  owner sets it (tags are pushed like branches).
- Visible in `pmpwrk version` / `turbine version`, in both `help`
  outputs, and in the footer or "This computer" card of both web
  interfaces.
- `make release`: `CGO_ENABLED=0`, `-trimpath`, `-ldflags '-s -w -X …'`,
  into `dist/`, which `make clean` removes and git ignores:

| File | Contents |
|---|---|
| `pmpwrk-<ver>-windows-amd64.zip`, `…-arm64.zip` | `pmpwrk.exe`, `README.txt` |
| `turbine-<ver>-windows-amd64.zip`, `…-arm64.zip` | `turbine.exe`, `README.txt` |
| `pmpwrk-<ver>-macos-arm64.zip` | `pmpwrk.app`, `README.txt` |
| `turbine-<ver>-macos-arm64.zip` | `turbine.app`, `README.txt` |
| `<tool>-<ver>-windows-<amd64\|arm64>.msi` | per-user installer (CI only) |
| `<tool>-<ver>-macos-arm64.dmg` | disk image with the app (macOS only) |
| `<tool>-<ver>-linux-<amd64\|arm64>.{tar.gz,deb,rpm}` | Linux packages |
| `release.json` | manifest of the files above (schema below) |

  `<ver>` without the leading `v`. ZIPs are written by the Go program
  `build/release` with `archive/zip` (§12.3). The tools run through `go
  run pkg@version`, pinned, out of `go.mod`.
- `release.json` is written last, by `writeManifest` (also `release manifest -dir D -version V`), into `dist/`
  (the `-date YYYY-MM-DD` flag defaults to today in UTC). It lists every
  file in `dist/` whose name matches
  `<tool>-<ver>-<windows|macos|linux|synology>-<arch>.<zip|msi|dmg|spk|deb|rpm|tar.gz>`, sorted
  by name, never itself:

  ```json
  {
    "version": "0.1.0",
    "date": "2026-12-01",
    "files": [
      {"product": "turbine", "platform": "windows", "arch": "amd64",
       "kind": "zip", "name": "turbine-0.1.0-windows-amd64.zip",
       "size": 123456, "sha256": "…"}
    ]
  }
  ```

  `platform` is `windows`, `macos`, `linux` or `synology`; `arch` is
  `amd64` or `arm64` (`x64`/`x86_64` and `armv8` in names are normalised);
  `kind` is `zip`, `msi`, `dmg`, `deb`, `rpm`, `tar.gz` or `spk`. The website reads this file. MSI/DMG name
  forms are fixed by their package projects, which extend `classify`.
- **Publishing:** pushing a tag `v*` runs `.github/workflows/release.yml`,
  one job per runner, all with the version `${GITHUB_REF_NAME#v}`:
  `linux` (ubuntu) runs `go run ./build/release -only linux,windows` for the
  tar.gz/deb/rpm packages and the Windows ZIPs (artifact `dist-linux`);
  `macos` (`macos-latest`, for `codesign` and `hdiutil`) runs `-only macos`
  for the ZIPs and DMGs (`dist-macos`); `windows` (`windows-latest`) builds
  the executables with the same flags, then one MSI per tool and
  architecture with `wix build` (`dist-windows`; the MSI `Version` is the
  version without its pre-release suffix, `0.1.0-beta.1` becomes `0.1.0`);
  `docker` (needs `linux`, `macos` and `windows`, so nothing is pushed when a package job fails; `packages: write`) builds the images from the `dist-linux` tarballs (`build/docker/*.Dockerfile`, `docs/docker.md`). `publish` needs all four: it
  downloads every `dist-*` artifact into one `dist/`, runs
  `go run ./build/release manifest -dir dist -version <ver>` to write
  `release.json` over all files, then `gh release create --draft
  --verify-tag` with `dist/*`, then `gh release edit --draft=false`. Tags
  containing `-` get `--prerelease` and so never become "latest". File names
  are `<tool>-<ver>-<platform>-<arch>.<kind>`, for example
  `turbine-0.1.0-windows-amd64.msi`. Download URLs are built as
  `releases/download/v<version>/<name>`, which is why `version` carries no
  leading `v`. Events created by `GITHUB_TOKEN` trigger no workflows, so
  `publish` (with `actions: write`) runs `gh workflow run site.yml --ref main`
  after every release, pre-releases included, and, when the secret
  `TAP_TOKEN` is set, `gh workflow run bump.yml -R us3tech/homebrew-tap`;
  `site.yml`'s `release: published` trigger covers releases published by hand.
  The site does not simply take `latest`: `build/site-release.sh` picks the
  newest stable release and, while none exists, the newest pre-release, and
  reads its `release.json`. After a partial publish (the draft exists, the
  upload or the edit failed), delete the draft release, then re-run
  `publish`.
- The existing targets (`pmpwrk`, `turbine`, `synology`, tests) stay.

## 7. README in the ZIP

Short, plain text, English and German in one file (the uploaders are
German-speaking; the project's docs are English). Per platform:

- **Windows:** before unzipping, right-click the ZIP → Properties → tick
  "Unblock"; then `pmpwrk.exe` starts without a warning. Without that,
  SmartScreen says "Windows protected your PC" once: "More info" → "Run
  anyway". If Windows 11's **Smart App Control** is on, it blocks
  unsigned programs outright with no way past; the only way is to switch
  it off in Windows Security, and it cannot be switched back on without
  resetting Windows.
- **macOS:** move the app to Applications, then `xattr -c` on it (exact
  command in the file), or right-click → Open the first time.
- One line on where the settings and the log live, and how to quit
  (tray → Quit).

## 8. Testing

**Unit tests** (normal `go test`, any OS where they make sense):

- `Session()` for Windows as a pure function (console / no console,
  session 0 / not).
- The script command line per extension (`.ps1` → PowerShell argv,
  others direct).
- Start-at-login entries as text (Run value, plist), as turbine's tests
  already do, now in `internal/shared/desktop`; turbine's tests keep
  passing.
- The AUMID registry values as text.
- The `.icns`/`.ico` writer against a known PNG set (and `iconutil` /
  `sips` as outside reference where present, skipping cleanly).
- The version string with and without ldflags.
- Every new user-visible message with its catalog entry.

**Cross-builds in `go test`:** a test (or `make release` dry run) that
`GOOS=windows go vet ./...` stays clean, so a Unix-only call cannot sneak
back in.

**On `alpha` (Windows, over SSH, opt-in like the existing
`windows_remote_test.go`):** the script timeout really ends a child the
script started (a `.bat` starting a long `ping`, then no `ping.exe`
left); the Run value and AUMID entries created, read, removed.

**By hand — the acceptance checklist in the plan:**

- Windows (alpha, interactive): ZIP from `dist/`, Unblock, double-click →
  no console window, sharp tray at 200 %, setup page in the browser;
  a small upload to `alt.binaries.test` (rules as always); a forced red
  upload → notification from "pmpwrk" with its icon; log out and in →
  pmpwrk runs again; switch start at login off → the Run value is gone.
- macOS: `pmpwrk.app` from the ZIP, `xattr -c`, tray, setup page, start
  at login on → after logout/login it runs; off → the plist is gone.
- `turbine` from its ZIPs on both: starts, version shown, Windows
  notification under "turbine".

## 9. Order

Each step leaves `main` green.

1. Scripts on Windows + `Session()` for Windows → pmpwrk builds for
   Windows; cross-vet test.
2. Start-at-login switches into `internal/shared/desktop`; pmpwrk's
   switch and first-start default; settings card.
3. Icons, `.icns`/`.ico` tool, `.syso` with icon and version resource for
   both tools, `pmpwrk.app`.
4. AUMID and Windows notifications for both tools.
5. Version, `make release`, READMEs.
6. Acceptance on alpha and the Mac.

## 10. Left to the builder

- The exact job-object sequence and how it is tested.
- The notification path on Windows (§3.5), within its requirement
  (decided: §12.8).
- Whether `akavel/rsrc` suffices or another pinned tool writes the
  resources (decided: §12.2).
- How the ZIPs are written (decided: §12.3).
- Where the version shows in the web interfaces (decided: §12.1).

## 11. Settled after the builder check

1. **One console exe for both tools, as in desktop-design.md §2.4.**
   pmpwrk inherits turbine's manifest and its `FreeConsole` path: from a
   terminal `pmpwrk upload`, `info` and `version` work with output and
   exit code; from Explorer no console on 24H2+, a brief flash before.
   No `-H=windowsgui`, no launcher exe.
2. **Start at login gets its own first-start marker** (`autostart` in
   the config directory), not the `notices` one: an existing install
   (the owner's Mac) gets the default once at its next desktop start,
   like a new one. Whoever does not want it switches it off on the
   settings page.
3. **No step may change turbine's behaviour on its way:** until step 4
   turbine's notifications stay as they are; step 3 only adds icon and
   version resource.
4. **`windows/arm64` is built, not tested** unless `alpha` turns out to
   be arm64. The acceptance names which architecture was tried; the
   README does not mention it.
5. **"Windows paths" means every path field** pmpwrk validates — source
   folders, script paths, any directory setting — with `filepath.IsAbs`
   instead of a leading `/`.
6. **The builder drafts the README text and the version display;** the
   owner reads the German part in the acceptance.

## 12. Decided while planning and building

What the plan and the build changed against sections 1 to 10; where one
of them says otherwise, this section holds.

1. **The checked-in `.syso` carries no real version.** Its version
   resource has `FileDescription`, `ProductName`, `OriginalFilename` and
   `FileVersion` `dev`. Windows hides `FileDescription` when
   `FileVersion` is missing (tried on `alpha`). The real number shows in
   `version`, turbine's `help` and pmpwrk's usage text, and the web
   interfaces (§6).
2. **`tc-hib/go-winres` v0.3.3 replaces `akavel/rsrc`** for both tools:
   `go-winres make` with `cmd/<tool>/winres/winres.json` (icon, manifest
   file, version resource). `go-winres simply --manifest` takes only
   `cli`, `gui` or `none`, not a file, hence the JSON.
3. **`make release` runs the Go program `build/release`** (also `go run
   ./build/release icons`). The ZIPs are written with `archive/zip` and
   explicit file modes; no `ditto`, no `zip` (changes §6).
4. **Rasterizing is `make icons`** (`build/rasterize.sh`, needs
   `rsvg-convert`); the PNGs, `.ico` and `.icns` are checked in. The
   pmpwrk 16 px icon is recognisable but its letters are not legible. It
   is not hand-tuned; the owner judges it in the acceptance.
5. **AUMIDs `us3.pmpwrk` and `us3.turbine`** under
   `HKCU\Software\Classes\AppUserModelId` with `DisplayName` and
   `IconUri`, which points to `<Name>-notify.png` in the configuration
   directory; the file is rewritten at every desktop start.
6. **Start at login: the first-start marker is `autostart`** in the
   configuration directory (as §11.2). The settings page sets the switch
   only when the posted value differs from what the system reports, and
   never removes an entry whose state could not be read.
7. **`alpha` is AMD64**, so `windows/arm64` is built only (§11.4).
8. **Notification path: the systray balloon**, after
   `SetCurrentProcessExplicitAppUserModelID`. Observed on `alpha` in the
   PushNotification event log and `wpndatabase`: the balloon with the
   explicit AUMID is delivered to `us3.pmpwrk` and does not stay in the
   notification centre's history; without the AUMID it goes to
   `NotifyIconGeneratedAumid_…`; a PowerShell toast is delivered to
   `us3.pmpwrk` and stays in the history. A tie, so the balloon wins: no
   PowerShell start per notification.
   - With the tray icon hidden, `Tray.Notify` on Windows sends a toast
     under the AUMID instead of dropping the notification.
   - `turbine open` (no tray) keeps the toast, now under `us3.turbine`,
     and registers right before it notifies.
   - turbine registers whenever detached (its own desktop rule), also in
     session 0.
9. **Scripts on Windows: the secret filter compares variable names
   case-insensitively.** `os.LookupEnv` is case-insensitive there, so a
   lower-case `us3_access` would otherwise reach the script. Unix is
   unchanged.
10. **pmpwrk has no `help` subcommand.** Its usage text (no arguments,
    exit 2) is its help and shows the version.
11. **`desktop.BundleOf` and the start-at-login switches live in
    `internal/shared/desktop`;** turbine's handler forwards to them.
12. **Smart App Control** is on at `alpha` and blocks some freshly built
    unsigned executables by hash reputation (other builds of the same
    code run). The release `pmpwrk.exe` must be tried with SAC on in the
    acceptance; the README's warning (§7) stands.
13. **pmpwrk starts at login only on macOS and Windows,** the two §3.4
    names. On a Linux desktop it writes no entry and the settings page
    shows no switch; turbine's Linux entry stays. The macOS entry starts
    the bundle with `open -a … --args -no-browser`, so pmpwrk gets the
    flag without `serve`: in a desktop session a leading flag starts
    `serve`, as turbine's does; outside one it still gets the usage text.
