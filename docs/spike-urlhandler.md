# Spike: receiving `nzblnk:` links on macOS

Tests the premise behind stage B of [webdav-design.md](webdav-design.md) §7:
that `turbine register` can claim the `nzblnk:` scheme on macOS, receive the
clicked link, and hand foreign links on to whoever held the scheme before —
without cgo and without a new dependency.

No code survives from this spike; the throwaway bundles were unregistered
and deleted afterwards. Every step ran under a test scheme of its own
(`us3spike:`, `us3proof:`), never under `nzblnk:`. Measured on macOS 26
(Darwin 25.6), arm64.

## What this is really about

On Windows and Linux the system starts the handler with the link on the
command line (`%1`, `%u`). The draft of §7 assumed the same for a minimal
`.app` bundle around the Go binary. On macOS, however, LaunchServices
starts the app and delivers the URL afterwards as an Apple Event
(`kAEGetURL`). A Go binary without cgo has no run loop that could accept it — unless it
runs AppKit's through `goffi`, as the tray does
([spike-systray.md](spike-systray.md) shows that way working).

## What's proven

| Claim | Result |
|---|---|
| A bare Go binary in an `.app` bundle receives the link | ❌ it is started, `argv` holds only its own path |
| … with or without `LSUIElement` | ❌ both ways the same |
| … when the link is passed explicitly (`open -a … --args`) | ✅ then it is in `argv` — so the probe itself works |
| An AppleScript applet (`osacompile`) receives the link | ✅ unchanged: `us3spike:?t=Mountain+Hike+(2026)&h=us3TESTTOKEN` |
| The current handler can be read without cgo | ✅ JXA `LSCopyDefaultHandlerForURLScheme` |
| The default can be switched when two bundles claim the scheme | ✅ JXA `LSSetDefaultHandlerForURLScheme`, `OSStatus 0`, no dialog |
| The released `nzb-monkey-go` bundle receives the link | ❌ see below |

The current `nzblnk:` handler on this machine is `com.newslazer.client`
(NewsLazer) — handing foreign links on is not a theoretical case.

## The way that works

```
turbine register
  ├─ read the current handler     JXA LSCopyDefaultHandlerForURLScheme → com.newslazer.client
  ├─ remember it next to the library
  ├─ build ~/Applications/turbine.app   osacompile, on open location → turbine open <link>
  ├─ register it                  lsregister -f
  └─ make it the default          JXA LSSetDefaultHandlerForURLScheme

click on nzblnk:?h=us3…     → applet → turbine open → library + notification
click on nzblnk:?h=<other>  → applet → turbine open → open -b com.newslazer.client <link>
```

`osacompile`, `plutil`, `lsregister` and `osascript` ship with every Mac.
`osascript` is needed only while registering, not on each click.

The applet as tested:

```sh
mkdir -p applet     # osacompile fails with -4960 if the parent is missing
osacompile -o applet/US3Applet.app -e 'on open location theURL
	do shell script "/bin/echo applet-argv=" & quoted form of theURL & " >> $HOME/us3spike.log"
end open location'
P=applet/US3Applet.app/Contents/Info.plist
plutil -insert CFBundleURLTypes -json '[{"CFBundleURLName":"US3 Spike","CFBundleURLSchemes":["us3spike"]}]' $P
plutil -replace CFBundleIdentifier -string invalid.us3.applet $P
plutil -insert LSUIElement -bool true $P
cp -R applet/US3Applet.app ~/Applications/
/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister \
    -f ~/Applications/US3Applet.app
open 'us3spike:?t=Mountain+Hike+(2026)&h=us3TESTTOKEN'
```

`quoted form of` is what keeps the link intact on its way into the shell.
`osacompile` signs ad hoc; the `plutil` edits afterwards break that
signature, and LaunchServices accepted the bundle anyway.

Reading and setting the handler:

```sh
osascript -l JavaScript -e "ObjC.import('CoreServices');
  var o = ObjC.castRefToObject(\$.LSCopyDefaultHandlerForURLScheme(\$('nzblnk')));
  (o && o.js !== undefined) ? String(o.js) : '(none)'"

osascript -l JavaScript -e "ObjC.import('CoreServices');
  'OSStatus ' + \$.LSSetDefaultHandlerForURLScheme(\$('us3spike'), \$('invalid.us3.applet'))"
```

## Findings

**The bundle has to live in `~/Applications`.** Registered from the
scratchpad under `/private/tmp`, `lsregister -f` reported success, but
LaunchServices knew no handler for the scheme. Copied to `~/Applications`
and registered again, it was found at once. Seen once, cause not isolated.

**JXA returns a `CFStringRef`, not a string.** `ObjC.unwrap` and `isNil()`
fail on it; `ObjC.castRefToObject(h).js` unpacks it, and a missing handler
comes back as an object without `.js`. `print` does not exist in
`osascript` — the value of the last expression is the output.

**Watching the started process with `ps`** needs a filter on
`Contents/MacOS/`; a filter on the bundle name matches the `open` command
itself.

**The notification appears under "Script Editor", not turbine.** macOS
attributes the `osascript -e 'display notification …'` call to
`com.apple.ScriptEditor2`, visible with `log show --predicate 'process ==
"usernoted"'`. That is the known macOS behaviour for `osascript`
notifications with no app bundle of their own, not something `turbine open`
can set. Stage B ships it as-is; fixing the sender is not part of this
stage.

**The end-to-end path through turbine's own code is now covered**, opt-in
against real LaunchServices rather than a throwaway applet:
`US3_LAUNCHSERVICES=1 go test -run LaunchServices
./internal/turbine/handler/` registers `~/Applications/US3Test.app` under a
test scheme via `mac.Claim`, clicks the link with `/usr/bin/open`, and
checks that the applet's command received it unchanged.

## nzb-monkey-go

[nzb-monkey-go](https://github.com/Tensai75/nzb-monkey-go) claims `nzblnk:`
without cgo, which first looked like a counter-example. Its macOS support
(v0.4.0-beta1, `registerprotocol_darwin.go`) is exactly the bare-binary
bundle from the first row: `Contents/MacOS/nzb-monkey-go` is a Mach-O
binary, `Info.plist` carries `CFBundleURLTypes` and nothing else, and
`arguments.go` expects the link as a positional argument.

The real release binary, with only bundle ID, name and scheme changed to
`us3proof:` and re-signed ad hoc, was started by a click on
`us3proof:?t=Mountain+Hike+(2026)&h=us3TESTTOKEN` with no argument besides its
own path. The link never reaches it. According to the release notes the
bundle was built for the network permissions of unbundled binaries in
macOS 26.5 (their issue #45); the scheme registration came on top. A bug
report is not filed.

## Open

**Windows and Linux** are not checked — no machine for it here. There the
link arrives in `argv`, which is the uncomplicated case, but stage B ships
that code with unit tests of the command lines only.

Whether the applet **flashes in the Dock** despite `LSUIElement` was not
observed; the test ran without looking at the screen.

The counter-check against the `nzb-monkey-go` binary with `--args` hit the
`open` command instead of the process (the `ps` filter above). That a bundle
of this build receives the link with `--args` rests on the own probe binary.
