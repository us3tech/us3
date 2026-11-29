# us3 patch

This is a copy of `github.com/gogpu/systray` v0.3.0, vendored locally and
patched. See `go.mod` at the repository root for the `replace` directive that
points here.

## What was changed

`internal/platform_darwin.go`: the darwin tray now retains the NSStatusItem
right after creating it (`Create` and `Show`), and releases it after removing
it (`Hide` and the cleanup path `Destroy` runs on the main thread).

## Why

`[NSStatusBar statusItemWithLength:]` returns a +0 autoreleased object, and
`NSStatusBar` does not retain the items it hands out. Upstream stored the
returned item without retaining it. When `Show` is called from a run-loop
event (as turbine does, from a main-thread drain queued off an HTTP handler),
the item is freed once that event's autorelease pool drains. The next `Hide`
then sends `removeStatusItem:` to freed memory — SIGSEGV, reproduced
reliably on the second toggle without this patch.

## Remove this copy once upstream retains the status item

An upstream issue is still to be filed. Once `gogpu/systray` retains the
status item itself, drop this directory and the `replace` directive in the
root `go.mod`.
