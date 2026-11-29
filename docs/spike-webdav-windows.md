# Spike: Windows' own WebDAV redirector

`turbine dav` reaches Windows most easily as a network drive: `net use` or
"Map network drive", served by the WebClient service (the mini-redirector).
What was known about it came from hearsay — a size cap in the registry, slow
with large files. This measures what it actually asks for.

No code survives from this spike. Measured on Windows 11 Pro, build 26200,
against a throwaway server on macOS in the same LAN.

## The setup

The server is `x/net/webdav` over a directory, the same stack as `turbine
dav`, with every request logged: method, path, `Range`, `Depth`, user agent,
status and bytes sent. It serves three sparse files of 30 MB, 60 MB and
5 GB. Windows reached it as `\\<host>@8765\DavWWWRoot`, driven over ssh; the
client announced itself as `Microsoft-WebDAV-MiniRedir/10.0.26200`.

Every read opens the file, seeks and reads with .NET's `FileStream` — what a
player does, minus the player.

## What's proven

| | Result |
|---|---|
| 1 MB from the middle of 30 MB | one `GET` **without `Range`**, 31 457 280 bytes |
| the same file opened again | the whole file again — nothing cached across opens |
| 60 MB, default limit | refused on open: "file size exceeds the limit"; one `PROPFIND`, no `GET` |
| 60 MB, limit at `0xFFFFFFFF` | opens, fetched whole: 62 914 560 bytes |
| 5 GB, limit at `0xFFFFFFFF` | refused on open, as at the default |
| Basic auth over HTTP, `BasicAuthLevel=1` | answers the 401 without credentials; `net use` fails with system error 67 |
| Basic auth over HTTP, `BasicAuthLevel=2` | logs in |

The defaults, read before anything was changed: `FileSizeLimitInBytes`
50 000 000, `BasicAuthLevel` 1, WebClient on manual start. The registry key
is `HKLM\SYSTEM\CurrentControlSet\Services\WebClient\Parameters`; a change
takes effect after the service restarts.

## What it means

**The redirector copies, it does not read.** Every open fetches the whole
file before the first byte is handed over, and fetches it again on the next
open. For a film that is the entire download before the first frame, and
none of what the read path does — read-ahead (Spec §8.6), filling a gap
(Spec §8.1), fetching only the articles a range touches — ever comes into
play. A player seeking forward does not help: the seek lands in a copy that
is already complete.

**Above 4 GB there is no way at all.** The limit is a 32-bit value, and a
file larger than its maximum is refused on open whatever the registry says.

**With `-auth`, it needs a registry change or TLS.** By default Windows sends
Basic credentials only over HTTPS, and `turbine dav` speaks plain HTTP.

None of this can be fixed from the server's side: the redirector never asks
for a range, so there is nothing to answer differently.

## Recommendation

On Windows, `turbine dav` goes through a client that reads by range —
`rclone mount` with WinFsp for a drive letter, or a player pointed straight
at the HTTP address. Not the built-in network drive. That is a note for the
user, not a change to `turbine`.

## What this does not prove

- `rclone mount` on Windows was not measured here. That it reads by range
  is what it does elsewhere; its cache mode decides how much it fetches.
- No player was run on Windows; the reads were `FileStream` calls. A player
  cannot do better than the redirector below it.
- One Windows build, 26200. Older builds were not tried.
