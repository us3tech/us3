# US3

US3 stores a media file or a whole folder on Usenet, AES-256-encrypted and
directly streamable, without an NZB and without an indexer. A single file goes
up as a 7-Zip-compatible ZIP stream (format version 1), a folder (a film with
its subtitles, a season, an audiobook) as one encrypted 7z stream with its
file names encrypted too (format version 2). Everything hangs off a single
token; location and key are both encoded in it.
Two tools make up the project: **`pmpwrk`** posts and maintains, **`turbine`**
streams, downloads and serves the library as a WebDAV share. Project site:
<https://us3.tech>. The specification is at <https://us3.tech/spec/> and lives
in [`spec/`](spec/) (German and English).

## Downloads

Release builds are on the
[Releases](https://github.com/us3tech/us3/releases) page and linked from
<https://us3.tech>:

| Platform | Packages |
|---|---|
| Windows (amd64, arm64) | MSI installer, ZIP |
| macOS (Apple silicon) | DMG, ZIP, Homebrew: `brew install --cask us3tech/tap/turbine` (and `…/pmpwrk`) |
| Linux (amd64, arm64) | `.deb`, `.rpm`, `.tar.gz` |
| Docker (amd64, arm64) | `ghcr.io/us3tech/turbine`, `ghcr.io/us3tech/pmpwrk` ([`docs/docker.md`](docs/docker.md)) |
| Synology (DSM 7, turbine) | `.spk`, or the package source `https://us3.tech/dsm/` ([`docs/synology.md`](docs/synology.md)) |

See [Release](#release) for how they are built.

## Building from source

You need Go (the version in [`go.mod`](go.mod)).

```sh
make                                              # bin/pmpwrk and bin/turbine
make synology                                     # bin/turbine-linux-amd64, static
git clone https://github.com/us3tech/us3.git && cd us3
go install ./cmd/turbine ./cmd/pumpwerk
```

`go install …@latest` does not work for this module: `go.mod` replaces
`github.com/gogpu/systray` with a patched copy in `third_party/`, so build
from a clone.

## Tests

```sh
go test ./...          # the full run
go test -short ./...   # skips everything that needs a network or a tool
```

Tests that need an external tool or the network skip themselves cleanly when
it is missing: `7zz` (7-Zip) for the ZIP/AES checks, `par2` (par2cmdline) for
PAR2, `argon2`, and FUSE (Linux only; `make test-linux` runs those in Docker).

Tests against a real news server need three variables and skip without them:

| Variable | Meaning |
|---|---|
| `US3_TEST_ACCESS` | `user:password` |
| `US3_TEST_POST_HOST` | host that accepts posting |
| `US3_TEST_READ_HOST` | host for reading |

Posted articles cannot be taken back. Use a test group such as
`alt.binaries.test` and keep the files small.

## Usage

Two tools, one module: **`pmpwrk`** posts and maintains, **`turbine`** watches.
Anyone who only watches doesn't need `pmpwrk` — and vice versa.

Both also run as desktop apps on Windows and macOS, with a tray or menu bar
icon and start at login; see [pmpwrk on a desktop](#pmpwrk-on-a-desktop).

### pmpwrk — upload and maintain

```sh
./bin/pmpwrk upload film.mkv                # hands the file to the service
# → us3AewSC91U1_p91E-...
./bin/pmpwrk upload Holiday.2026/           # a folder: one token for all of it

./bin/pmpwrk info   <token>                 # stats and message IDs
./bin/pmpwrk check  <token>                 # what's still on Usenet?
./bin/pmpwrk repost -file film.mkv <token>  # repost what's missing from the source
./bin/pmpwrk nzb -o film.nzb <token>        # NZB for classic downloaders
#   The password is embedded as <meta type="password"> (NZB 1.1);
#   -no-password leaves it out.

./bin/pmpwrk pause                           # hold every upload at its next article
./bin/pmpwrk resume                          # let them go on
```

### Uploading a folder

`pmpwrk upload` also takes a folder, and a folder dropped into `InDir` is one
job, just like a file: a film with its subtitles, a season, an audiobook. A
folder job is always format version 2 (Spec §13): its files go up as one
encrypted 7z stream, their names encrypted too, and the extensions inside
do not matter. `Upload.Format` decides only how a single file goes up: `1`
(the default) is the classic ZIP stream with the extension in the token, `2`
the 7z stream of a folder with that one file in it.

Left out are symbolic links, special files such as sockets and devices, and
hidden names: anything beginning with a dot, at every level, such as the
`.DS_Store` that file managers and copy tools leave behind. The job's page
says how many entries were left out. A folder that still holds an unfinished
file (`.part`, `.tmp`, `.filepart`, `.crdownload`, `.!ut`, `.partial`) is
still arriving: the watcher waits for it, and it cannot be added by hand
until the transfer is over.

The result is one token and one `nzblnk:` link for the whole folder; the
link's title is the folder's name, with no extension added. A classic
downloader gets a `.7z` from the NZB, repairs it through PAR2 and unpacks it
with the password the NZB carries (`pmpwrk nzb -no-password` leaves it out;
then 7-Zip asks for it). turbine reads it as a folder (see
[Folders](#folders) below). A lost article of a folder upload is reposted
from the unchanged folder, as for a file:
`pmpwrk repost -file Holiday.2026 <token>`.

### The service

`pmpwrk serve` keeps a process that works through the jobs — one after
another — and picks up where it left off after a crash or restart. It's the
only one that opens NNTP connections; `upload` just hands the file to it and
watches the progress.

```sh
./bin/pmpwrk serve             # → pmpwrk at http://127.0.0.1:8666/
```

Without `-c`, `serve` reads and writes `pmpwrk.conf` in the configuration
directory (`US3_CONFIG_DIR`, else the system's `us3` folder — the one
turbine uses). On a first start without that file it writes one and carries
on: folders under `pmpwrk/` there, the interface on this computer only
(`Api.Bind = 127.0.0.1:8666`), a random `Api.Token`, manual mode, no
credentials. The page at `http://127.0.0.1:8666/` sets up the rest; nothing
is posted until a server is set and a file is added. `pmpwrk upload` without
`-c` reads the same file. `-c path` names another file — on a NAS, say —
and a named file that is missing stays an error rather than being created.
`pmpwrk.conf.example` explains every key for those who prefer the file.

The state lives under `StateDir`: one JSON file per job and a bitmap with the
segment progress. The token is written **before** the first article goes out —
otherwise articles would lie unfindable in Usenet after a crash. A job
interrupted by a restart stays pending and is resumed at the next start; one
that failed goes back into the queue via `POST /api/jobs/{id}/retry`. Either
way only what's missing in the bitmap is posted again.

With `Watch.Mode = auto` (the default for an existing file without the key),
whatever lands in `InDir` is uploaded on its own once the file size has been
unchanged for `Watch.SettleSeconds`, and then moved to `DoneDir` — across
filesystem boundaries too, which is the normal case on a NAS with several
volumes. A file the service turns down (wrong extension, empty) becomes a
visible rejected job rather than just a log line. Folders arrive the same
way; see [Uploading a folder](#uploading-a-folder). For a single file under
`Upload.Format = 1`, US3 v1 carries three characters of extension; `.mpeg`, `.m2ts`, `.webm`, `.mk3d` and `.qt` are
mapped onto `mpg`, `mts`, `mkv` and `mov`, anything else without a
three-character equivalent (`.ts`, `.divx`) is turned down. With
`Watch.Mode = manual` (a first start's choice — posted articles cannot be
taken back) the service lists the files but enqueues nothing on its own;
a file goes up once it is added on the source page. The service never deletes on
its own: the unchanged source is the repair path (Spec §6). Whoever wants to
get rid of it does that in the post-script; the interface is documented in
[`docs/scripts.md`](docs/scripts.md).

The web interface under `http://<host>:8666/` has three pages: **Jobs**
(the running upload with live progress, the queue to reorder, everything
finished — cancel, retry, and a copy menu for a finished upload's `nzblnk:`
link, token and NZB), **Source** (the files and folders in `InDir` with
their state, manual or automatic) and **Settings**, which writes `pmpwrk.conf` line by
line and leaves comments, order and `${…}` values alone; a value written
with `${…}` is shown, not changed, and a secret never shows what it
resolves to. A hand edit wins: the page then writes nothing until pmpwrk is
restarted. The design is in
[`docs/pumpwerk-ui-design.md`](docs/pumpwerk-ui-design.md).

A password for the interface is optional (`Web.Password`, set on the
settings page); without one, the page says who can reach it. Its language
is `Web.Language`, or the browser's. The REST interface under `/api/` and
`GET /metrics` never use that password: they always need `Api.Token` as a
bearer token, so `pmpwrk upload` and scripts keep working either way.

`GET /metrics` returns the Prometheus text format behind the same bearer
check — jobs by status, progress of the running upload, and what the aftercare
found; the list is in [`docs/metrics.md`](docs/metrics.md). The aftercare
itself checks completed uploads on a schedule and records what is no longer in
Usenet, so a loss surfaces while it can still be repaired rather than when
someone finally wants to watch the file.

The aftercare can also check uploads at a second provider. That proves the
articles reached another provider's servers, not only the one that took them.
It is off unless `Second.Check = yes` and `Second.Host` are set (or the "Second
provider" card on the settings page is switched on). It only reads, never
posts to the second provider, and waits up to `Second.GraceHours` (24 by
default) for an upload to arrive there. For the login, `Second.Access =
${SECOND_ACCESS}` takes it from the environment, as `Server.Access` does.
See [`docs/pumpwerk-second-provider-design.md`](docs/pumpwerk-second-provider-design.md).

The web UI's Aftercare tab gives every finished upload a traffic light: green
when everything is up there, yellow while pmpwrk is on it, red when it needs a
person, grey once you acknowledged it. The tab lists only the uploads that need
attention; each upload has a page with a strip of where articles are missing,
the PAR2 cushion and the buttons that apply. An upload that turns red is
reported once: on the page, in the tray, in the log and, if `Script.Notice` is
set, by that script, which can send a mail or a message from a NAS. See
[`docs/pumpwerk-aftercare-design.md`](docs/pumpwerk-aftercare-design.md) and
[`docs/scripts.md`](docs/scripts.md).

The token matters: the interface controls uploads and hands out tokens, and
the password can be derived from a token (Spec §2) — so an interface
reachable from the network wants a password.

The configuration file holds the server password in plain text. A system
service starts without a session and so can't reach a secret manager; a manual
start can set `Server.Access = ${US3_ACCESS}` and take `US3_ACCESS` from the
environment, e.g. through a secret manager.

#### pmpwrk on a desktop

Started on a Mac, on Windows or on a Linux desktop without a terminal — a double click on a
bundle, say — `pmpwrk serve` runs in desktop mode (on Linux this also needs
a display). It shows an icon in the menu bar with a status line, Pause or
Continue, Open pmpwrk and Quit, opens the page in the browser, writes its log
to `pmpwrk.log` in the configuration directory (the page links it at `/log`)
and reports fatal start errors in a dialog. `pmpwrk` with no arguments starts
`serve` there. A second start opens the running one's page.

`Desktop.Tray = no` or the switch on the settings page ("This computer")
turns the icon off; `-tray` and `-no-tray` override it for one run, also from
a terminal, and `-no-browser` keeps the browser closed. A service under
systemd or DSM has no desktop session, since there is no display, so
it behaves as before: log to stderr, no icon, no browser, no dialogs. A
launchd job, or a systemd `--user` unit in a graphical session, does count as
a desktop session (macOS needs no terminal for that, and GNOME exports
`DISPLAY` to user services), so pass `-no-browser` there.

`pmpwrk pause` holds the service at the next article — nothing is posted
twice, and the pause survives a restart. To keep the line free in the
evening, let cron do it:

```
0 18 * * *  pmpwrk pause
0 1  * * *  pmpwrk resume
```

### turbine — watch

`turbine` with no arguments (or `turbine serve`) opens a web interface on
`http://<host>:8765/`, on every network interface: paste a link there to add
it to the library, enter the news server once ("Test connection" checks it),
and watch the status page for throughput, connections and notices. WebDAV is
served alongside it under `/dav/`. An optional password, set from the
interface, protects both the interface and WebDAV — WebDAV accepts any user
name, so Plex, Finder or Explorer are not turned away by an unfamiliar
login. On Linux, a mount folder set in the settings is mounted the same way
as `turbine mount` below. A second `turbine serve` finds the one already
running and opens it instead of starting twice. Started without a terminal
— a double click, a start at login — it shows a tray icon instead of a
console window; `-tray` and `-no-tray` override that for one run
(`docs/desktop-design.md` §2.1, §3.1). Flags: `-web-port`,
`-settings`, `-no-browser` (for a start at login), `-tray`, `-no-tray`,
plus `-library`, `-access`, `-host`, `-port` and `-connections` shared with
the commands below; `turbine help` (also `-h`, `--help`, `'-?'`) lists them
all.

The commands below reach the same library and news server from a terminal:

```sh
US3_ACCESS=user:password ./bin/turbine stream <token>   # http://localhost:8080/
US3_ACCESS=user:password ./bin/turbine stream -addr 0.0.0.0:8080 <token>   # for the network, without a password
./bin/turbine fetch -o film.zip <token>     # everything at once
./bin/turbine fetch -o Holiday.2026.7z <token>   # a folder token: the 7z for 7-Zip
```

`stream` and `dav` fill a definitively lost segment with zeros instead of
aborting, so the film plays on with a short glitch rather than ending at the
gap (Spec §8.1). `fetch` still fails on the same loss, so it never writes a
half-complete file.

Both also read ahead, as deep as they have connections (`-connections`,
eight by default). Without it every segment boundary costs a full round trip
and the stream runs on one connection no matter how many are open; with it a
film reads about as many times faster as there are connections
(`docs/spike-readahead.md`).

The library is a file of `nzblnk:` links, one per line (Spec §11), in
`us3/library` under the user configuration directory — set `US3_CONFIG_DIR`
to use another directory instead, mainly for tests. `turbine dav` serves it
as a read-only WebDAV share that Finder, `rclone mount` or a media server can
mount. The title `t` becomes the path, and each `/` in it creates a folder.
When editing a title by hand, write `&` as `%26`, `+` as `%2B`, `%` as `%25`
and `#` as `%23` to be safe:

```bash
./bin/turbine login                          # once: news server access
./bin/turbine dav                            # http://localhost:8080/
./bin/turbine dav -addr 0.0.0.0:8080 -auth me:secret   # for the network
./bin/turbine mount ~/Films                  # Linux: the library as a folder
```

`turbine mount` (Linux only, FUSE in pure Go) shows the library as a
read-only folder that a media server scans like any other, and fetches only
what is read (`docs/fuse-design.md`). On a Synology, for Plex:
`docs/synology.md`.

On Windows, mount it with `rclone mount` (with WinFsp), not as a network
drive: Windows' own WebDAV client copies each file whole before handing out
a byte and cannot open anything above 4 GB
(`docs/spike-webdav-windows.md`).

`stream` serves the video over HTTP with range support: a player can seek in
anywhere, and only the articles the range touches get fetched.

A click on a link in the browser adds it to the library once `turbine
register` has made turbine the `nzblnk:` handler. Classic NZBLNK links go on
unchanged to the program that had the scheme before; `register` remembers
it in `us3/previous-handler` next to the library.

```bash
./bin/turbine register                       # once, from the built binary
./bin/turbine open 'nzblnk:?t=…&h=us3…'      # what a click runs
```

On macOS `register` builds `~/Applications/turbine.app`, a small AppleScript
applet: macOS delivers a link as an Apple Event, which a Go program without
cgo cannot receive (`docs/spike-urlhandler.md`). Move the binary and run
`register` again. Windows (`reg.exe`) and Linux (`xdg-mime`) are covered by
unit tests only; they have not run on a real system yet.

`info` and `fetch` are carried by both tools — anyone maintaining wants to
check in along the way, without pulling in the turbine as well.

For everything except `upload`, credentials come from `US3_ACCESS`
(`user:password`) or from `NNTP_USER`/`NNTP_PASS`, in the environment (e.g. set
through a secret manager); `upload` takes them from the service's `pmpwrk.conf`. Posting and reading run
over separate hosts (`-post-host`, `-read-host`), because providers split them
that way.

### Folders

A folder upload (format version 2) is one entry in the library like a file,
named by the link's title with no extension added. The web interface,
WebDAV and the mount show it as a folder. Listing the library fetches
nothing; the first look inside fetches the folder's directory — the first
and the last article, more for a folder with very many entries — and
turbine keeps it in memory, up to a limit, so the next look usually costs
nothing; a directory dropped from memory is fetched again. Every
file in it plays and seeks like a version 1 upload, fetching only what is
read.

`turbine stream <token>` serves a folder token as a plain list at `/` and
every file under its path, with range requests. It prints the list's
address and, when the folder holds exactly one video, that video's address
as well, ready for a player. `turbine fetch` writes the whole stream as
`<name>.7z` for 7-Zip.

A lost data article plays as a short glitch, as in version 1. The articles
of the directory are never filled with zeros: they are posted twice
(Spec §13.7), and if every copy of one is gone, the folder does not open
until `pmpwrk repost` has repaired it.

## Layout

```
cmd/pumpwerk/   → bin/pmpwrk    post, check, repost, NZB
cmd/turbine/    → bin/turbine   stream, download, WebDAV, FUSE mount
cmd/us3probe/                   probe for server behavior, not production code
```

| Package | Purpose |
|---|---|
| `internal/shared/token` | reads and generates the token, all derivations (password, salt, message IDs, article name) |
| `internal/shared/zipaes` | writes the ZIP stream as WinZip AE-2; `Reader` serves arbitrary video ranges |
| `internal/shared/sevenz` | reads and writes the version 2 stream: a folder as one encrypted 7z archive (Spec §13) |
| `internal/shared/yenc` | article encoding, with complete escaping |
| `internal/shared/par2` | PAR2 generation in a single pass, GF(2¹⁶) |
| `internal/shared/nntp` | as much NNTP as is needed |
| `internal/shared/source` | fetches articles and finds repaired generations along the way |
| `internal/shared/segwin` | fetches segments on demand: cached, read ahead, a lost one filled with zeros where allowed |
| `internal/shared/nzb` | NZB 1.1 for classic downloaders, password in the header |
| `internal/shared/nzblnk` | the `nzblnk:` links: a title and a token (Spec §11) |
| `internal/shared/webui`, `desktop`, `i18n` | both tools' web interface, tray and dialogs, and messages in English or German |
| `internal/shared/cli` | access, token parsing, and the subcommands both tools carry |
| `internal/pumpwerk/upload` | ties everything together into one pass |
| `internal/pumpwerk/daemon` | the service: jobs one after another, the watcher, the aftercare |
| `internal/pumpwerk/health` | inventory: what's missing, can it be recovered from PAR2? |
| `internal/pumpwerk/rescue` | rebuilds lost segments from the PAR2 set when the source is gone |
| `internal/pumpwerk/web`, `api` | the web interface and the REST interface |
| `internal/turbine/stream` | HTTP with range requests, for VLC and Infuse; a folder as a list |
| `internal/turbine/library` | the link file, its tree, and the access file |
| `internal/turbine/pool` | NNTP connections shared by every entry |
| `internal/turbine/dav` | the library as a read-only WebDAV share |
| `internal/turbine/shelf` | the library as front ends see it: entries, sizes from tokens, shared readers |
| `internal/turbine/mount` | the library as a read-only FUSE folder (Linux) |
| `internal/turbine/handler` | the `nzblnk:` handler and the notification, per system |
| `internal/turbine/web` | `turbine serve`: library, status and settings pages, WebDAV and the mount on one shelf |

`shared` knows neither `pumpwerk` nor `turbine`; the two don't know each
other either. What both need moves into `shared` — never sideways.

The source (file or folder) is read **exactly once**. ZIP or 7z stream,
encryption, chunking, yEnc, and upload run in a single pass; PAR2 computes
alongside on all cores. Nothing touches disk. The one exception: a recovery
set too large for the PAR2 memory budget is computed in further passes over
the source, which reproduce the stream byte for byte and post nothing.

## Release

`make release` builds both tools for Windows (amd64 and arm64), macOS (arm64
only, no Intel Mac build) and Linux (amd64 and arm64) and writes the packages
this machine can build plus `release.json` to `dist/`: ZIPs for Windows and
macOS, on macOS also the DMGs, and `.tar.gz`, `.deb` and `.rpm` for Linux,
named like `turbine-<ver>-macos-arm64.zip`. The version comes from
`git describe --tags --always --dirty` (`VERSION=v0.1.0 make release` to
override); the ZIP names drop the leading `v`. The macOS ZIPs hold the
`.app` bundle, ad-hoc signed where `codesign` works; every ZIP carries a
bilingual `README.txt`. `make clean` removes `dist/`. On Windows the
executables are unsigned; the ZIP's README explains SmartScreen and Smart App
Control. Design and decisions: [`docs/release-design.md`](docs/release-design.md).

Pushing a tag `v*` runs `.github/workflows/release.yml`: one job per runner
builds the Linux and Windows packages and the Synology `.spk` (Ubuntu), the
macOS ZIPs and DMGs (macOS) and the MSIs (Windows, WiX); then the Docker
images go to `ghcr.io`, and everything plus `release.json` is published as a
GitHub release (tags with a `-`, such as `v0.2.0-rc.1`, become pre-releases
and never "latest") and the Homebrew tap is bumped. The website at us3.tech
(`.github/workflows/site.yml`, `make site`) reads that `release.json` at build
time and links the downloads; the release workflow dispatches the site build
after a stable release (a release published by hand triggers it via the release event).

## Lost articles

Usenet articles disappear. `pmpwrk check` says what's missing; `pmpwrk repost`
posts it again. Message IDs are globally unique, and a repost under the same
ID is rejected — so the reposted article lands at a higher **generation**,
and the reader looks for it there automatically (Spec §6).

Repair here does not mean PAR2: as long as the source file or folder exists,
the stream is bit-for-bit reproducible from source and token. One pass
suffices, and only what's missing gets posted. PAR2 is only needed once the
source is gone: pmpwrk can then rebuild lost segments from it, and classic
clients can repair the download **themselves**, without a token and without
us.

## Evidence

Every building block was checked individually against an independent reference
before being assembled — the findings live in [`docs/`](docs/):

- **ZIP/AES** against 7-Zip 26.02: integrity, metadata, content bit-identical
- **7z (format version 2)** against 7-Zip: encrypted headers and names, every
  file's CRC, content bit-identical ([`docs/spike-7z.md`](docs/spike-7z.md))
- **PAR2** against par2cmdline 1.3.0 (C++, shares no code with us): verifies
  and repairs a destroyed block bit-identically; additionally against `gopar`
- **yEnc** through the real Usenet: posted, fetched back, bit-identical
- **Message IDs** on the server: own ID is accepted, duplicate rejected
- **Whole chain**: 3 MB uploaded and streamed back over NNTP, SHA256 matches
- **SABnzbd**: NZB imported → articles downloaded, yEnc decoded, PAR2 set
  recognized, unpacked with the password from the NZB → result bit-identical
- **Repair** on the real server: uploaded with a gap, gap found, reposted
  from the source under `gen 1`, then read back complete and bit-identical

## License

Copyright © 2026 The US3 Authors.

The code is licensed under the GNU Affero General Public License, version 3 or
later ([`LICENSE`](LICENSE)). The specification in [`spec/`](spec/) is licensed
under Creative Commons Attribution 4.0 ([`spec/LICENSE`](spec/LICENSE)).
Bundled third-party code keeps its own licence
([`third_party/`](third_party/)).
