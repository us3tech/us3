# WebDAV for turbine — design

**As of 2026-09-17.** Turns the direction from `daemon-analysis.md` §9
("WebDAV first, FUSE after") into a design and fixes what has to be built
for it. The link format itself is no longer design but specification:
`spec/US3-SPEC.md` §11.

**Goal:** A user who has nothing but `turbine` clicks a link in a forum and
shortly afterwards sees the film in Plex, in Synology Video Station or on a
mounted drive — without a kernel module, without a download, and without
ever having heard of the posting side of this project.

That last clause is the requirement that shapes the design: `turbine` knows
no `pmpwrk`, no `pmpwrk.conf` and no running service. Whatever it needs has
to come from a link and a file of its own.

---

## 1. Decisions

Each names what spoke against it, so a later reversal starts from the
argument rather than from scratch.

### 1.1 `golang.org/x/net/webdav` instead of a server of our own

**This reverses the decision of 2026-09-13**, because the task has changed.
Back then it was about *one* file; for that, `x/net/webdav` — with a
`FileSystem` including `OpenFile`/`Mkdir`/`Rename`, plus a `LockSystem` —
asks for more than a single file justifies. Now it is about a directory
tree, and its PROPFIND machinery is exactly what one would otherwise rebuild.

Read-only means: four methods return `os.ErrPermission`, and
`webdav.NewMemLS()` supplies the lock system ready-made. What remains to be
written is `Stat`, `Readdir` and a `File` wrapper around `zipaes.Reader` — at
its core what `stream.Handler` does today.

What comes for free is PROPFIND in all three forms (`allprop`, `propname`,
`prop`), `Depth` handling, 207 Multi-Status and XML escaping. The XML
responses are not the hard part; the behaviour is. Windows' redirector and
macOS' `webdavfs` check things no summary mentions, and each of them
otherwise costs a round of debugging against a client that explains nothing.

The price: one new dependency (`golang.org/x/net`, from the same source as
the `golang.org/x/crypto` already in use) and four methods that exist only
to refuse.

### 1.2 Sharing `nzblnk:` instead of a scheme of our own

A US3 link is an NZBLNK link with a token in `h` (Spec §11). That spares the
user a second scheme and makes the link recognisable in the setting where it
circulates.

Against it: only one program per system can claim a scheme. Whoever uses
`nzb-monkey` or SABnzbd would lose the classic links. So `turbine register`
remembers who held `nzblnk:` before, and passes links whose `h` is not a
valid token on to it unchanged. The recognition holds because the token
carries a CRC: a foreign header fragment fails at the prefix or at the
checksum, not at a heuristic.

### 1.3 The library file is a list of links

One line per entry, and every line is exactly the URI one would click:

```
# ~/.config/us3/library
nzblnk:?t=Mountain.Hike.2026.1080p&h=us3AQFTyRl_Myxol…

# title changed by hand, to file it
nzblnk:?t=Series/Sintel/S01E01&h=us3BQxx9zK2pQrs…
```

So there is no second format: what is posted in a forum works in the file by
copy and paste, what `turbine open` writes can be read and changed by hand,
and one parser serves both.

Against it was a directory of `.us3` files, renamed and sorted in a file
manager. That is more comfortable to maintain, but it doubles the truth: the
file name then says something different from the `t=` in the link, and
which one wins needs explaining.

### 1.4 A connection pool — on the reading side

`daemon-analysis.md` §9 dropped a pool, measured and argued: eight
connections stand in ~270 ms, which is noise against an upload lasting
hours. That still holds — for the **posting** side.

Here the reason is a different one: correctness. `source.Source` carries the
comment "not safe for concurrent use — one instance per connection" today,
and macOS' `webdavfs` requests in parallel. A long-running server with a
library needs shared connections, not one per entry — with fifty entries
that would be fifty, and an account allows eight.

So the earlier decision is not reversed; it was about the other case.

---

## 2. Structure

Four packages under `internal/turbine`. None knows `internal/pumpwerk`, all
sit above `internal/shared`.

| Package | Job |
|---|---|
| `library` | the link format (parse and build), the library file, the tree built from it |
| `dav` | `webdav.FileSystem` over the library, read through `shelf`: a file is a version 1 entry's `zipaes.Reader` or a file in a version 2 entry's `sevenz.Archive` |
| `pool` | the NNTP connections all entries share |
| `handler` | registration as the `nzblnk:` handler and the system notification, per system |

Plus, in `cmd/turbine/`: `dav`, `open`, `register`.

`stream` stays as it is. The path "one token, one player, no mount" is still
the shortest and should not have to go through a library. For a version 2
token it serves a plain list per folder and every file under its path, not
`http.FileServer`: an `index.html` inside the archive would replace the
list, and types would come from the system's table (`.html` as `text/html`,
so a browser renders the uploader's page) or from sniffing, which costs a
segment. The types follow the rule of section 5.

---

## 3. The library

**Location.** `$XDG_CONFIG_HOME/us3/library`, on macOS
`~/Library/Application Support/us3/library`, on Windows
`%APPDATA%\us3\library`. `-library <path>` overrides it. The directory is
created with `0700` on first write, the file with `0600` — it holds tokens,
and a token yields the password (Spec §9).

**The only place.** No cache, no state file, no database beside it. A token
grants complete access, so there should be exactly one place to protect,
back up and delete — and no second one nobody thinks of.

**Format.** One line per entry per Spec §11. Blank lines and lines starting
with `#` are skipped. A line that does not parse does not invalidate the
file: it is reported with its line number and passed over, so that a typo
does not cost the whole library.

**Writing.** `turbine open` appends; it never rewrites the file. A single
`O_APPEND` write of one line is shorter than `PIPE_BUF` and so lands whole
or not at all, even with two clicks at once. Order, comments and formatting
stay untouched — the file belongs to the user, `turbine` is merely also a
writer. An entry is removed by deleting or commenting out its line; a
`turbine rm` would have to rewrite the file while keeping comments and
order, which an editor does better.

**Names.** `t=` is taken **unchanged** as the file name, and the extension
comes from the token (Spec §11.3): `t=Mountain.Hike.2026.1080p`
with `ext=mkv` becomes `Mountain.Hike.2026.1080p.mkv`.
No tidying — no dots turned into spaces, no group suffix cut off — because
every transformation guesses at a point where guessing can go wrong.
A version 2 link (Spec §13) is a folder: its path is the title alone, with
no extension appended (Spec §13.8).

A `/` in the title separates directory levels, and the tree arises
implicitly from the paths. That is the recipient's freedom, not an
expectation placed on the sender: a sender sends a label, and whoever wants
structure edits the title in their own line. `.` and `..` levels are
discarded; characters the filesystem does not carry are replaced. Two
entries on the same path: the second gets ` (2)` appended when it is
**added**, and is written to the file that way — so the resolution is
visible in the file instead of being reinvented on every read.

**Reloading.** No `fsnotify` and no further dependency: an `os.Stat` whenever
a client looks at a folder, and a re-read when the mtime has changed. Not
just the root — a client can stay inside one subfolder for as long as it
runs, a media server pointed at a single series, and would otherwise never
see a new entry there. A file's own PROPFIND does not stat: that would cost
one syscall per entry listed, not per folder visited.

**What a PROPFIND costs: nothing.** The size is in the token, the
modification time is its `created`. A PROPFIND across the whole library
triggers not a single NNTP request; only a GET opens a connection. That
matters more than it sounds — Plex rescans a library regularly, and a scan
that fetched articles would be unusable. A version 2 entry lists as a folder
from its token too; only a look inside it fetches its directory. The shelf
keeps directories in memory within a bound, not on disk, so the library file
stays the only place; a directory dropped from that cache is fetched again.

**Tokens stay out of logs.** Notifications show the title; error messages
show segment numbers and generations. The same rule the automation plan
already applies to scripts.

---

## 4. Access

`turbine` needs an NNTP account, and the user it is built for has no
secret manager and no terminal open when clicking a link. The browser starts the
handler **without an environment**: `US3_ACCESS` is not set there and
cannot be.

For `turbine open` that has no consequence — a link is parsed and written
away, no network required. For the long-running `turbine dav` it does.

So next to the library lies a second file, `access`, in the same directory
and with the same permissions (`0600`):

```
Host        = news.example.net
Port        = 563
User        = …
Pass        = …
Connections = 8

# Only needed when dav listens on more than localhost (section 5.1).
# Auth      = user:pass
```

The same format as `pmpwrk.conf` — one assignment per line, `#` comments —
but its own small reader in `library`. The parser in
`internal/pumpwerk/config` stays off-limits: `turbine` does not know
`pumpwerk`, and five keys do not justify moving it to `shared`.

Precedence: flags override the environment, the environment overrides the
file. Whoever starts `turbine dav` with the credentials in the environment keeps today's
behaviour, and the file only matters where there is no environment.
`turbine login` creates it and reads the password from the terminal
without echoing it. On a system without `stty` (Windows) the input stays
visible, and the prompt says so.

**This is a deliberate exception to the rule that credentials do not belong
on disk.** That rule applies to developing this project, and there it stays
in force — the environment works unchanged. An end user on a desktop has no
such option; neither does a service that starts without a session.
`pmpwrk.conf` has always solved the same problem the same way, with the same
reasoning and the same `0600`.

The system keychain would be the better place. It costs a separate path on
each of the three systems, and on macOS without cgo a call to `security(1)`
— worth it once there are users other than the author, not before.

---

## 5. The WebDAV tree

```go
// FS serves the library as a read-only WebDAV filesystem. Everything a
// PROPFIND needs comes from the tokens; only a GET touches the network.
type FS struct {
    lib  *library.Library
    pool *pool.Pool
}

func (f *FS) Mkdir(context.Context, string, os.FileMode) error { return os.ErrPermission }
func (f *FS) RemoveAll(context.Context, string) error          { return os.ErrPermission }
func (f *FS) Rename(context.Context, string, string) error     { return os.ErrPermission }

func (f *FS) OpenFile(ctx context.Context, name string, flag int, _ os.FileMode) (webdav.File, error) {
    if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE) != 0 {
        return nil, os.ErrPermission
    }
    // …directory or entry, from the library
}
```

On opening, an entry becomes a `zipaes.Reader` over a `source.Source` that
borrows its connection from the pool. `Seek` and `Read` go through
`io.SectionReader` — the same path `stream` uses for range requests today.

**The ZIP container does not appear.** What is served is the video, not the
stream: `Reader.Size()` is `FileSize`, offset 0 is the film's first byte. A
WebDAV client never sees the ZIP header or trailer (Spec §4).

**A version 2 entry** opens as a `sevenz.Archive` instead, and a path below
it is looked up in the archive's checked directory (Spec §13.3); its files
are read through `Archive.ReaderAt`, with filling and read-ahead set up on
the archive's window as for version 1 (`shelf.OpenArchive`). The 7z
container does not appear either.

**Every response with a file's bytes** — WebDAV, `/play/` and `stream`
alike — carries `nosniff` and names the type `stream.MIME` knows for the
lower-cased extension, otherwise `application/octet-stream` with
`Content-Security-Policy: sandbox` (`stream.FileHeaders`). Names
in an archive are the uploader's and the share runs on the web interface's
origin, so neither Go's table nor sniffing may turn one into a page or
script there; a media type stays without the sandbox, under which Chrome's
own player loads nothing.

### 5.1 Who may access it

The server binds to `localhost:8080` and nowhere else unless asked
otherwise. That covers the common case — player and library on the same
device — without any decision.

Whoever needs the library on the network (Plex on another device, Video
Station on the Synology) passes `-addr 0.0.0.0:8080`. Then `turbine dav`
**requires** access protection and refuses to start without it: `-auth
user:pass` or `Auth = user:pass` in `access`. `x/net/webdav` brings nothing
for this; Basic Auth with `subtle.ConstantTimeCompare` in front is a dozen
lines.

The reason for refusing rather than warning: every token is readable
through the library, and a token yields complete access including the
password (Spec §9). An open WebDAV on the LAN is not a convenience to add
later — it hands every token to whoever finds the port.

Basic Auth over HTTP sends the credentials base64-encoded, i.e. in the
clear. That is acceptable on one's own LAN and not across the internet; the
way out needs a TLS endpoint in front (reverse proxy, Tailscale, WireGuard).
`turbine` brings no TLS — managing a certificate is the job of the other
side, not of a reading tool.

---

## 6. Connections and concurrency

Two changes in `internal/shared`. Both fix a defect that exists today and
rarely shows.

**`zipaes.Reader` gets a mutex.** The FIFO cache over 16 segments is an
unguarded `map`, and `http.ServeContent` calls `ReadAt` from several
goroutines as soon as two requests run in parallel. That affects `stream`
today — two simultaneous ranges from VLC are enough.

**`source.Source` borrows its connection instead of owning it:**

```go
// Conns lends a connection for the duration of one call.
type Conns interface {
    Do(func(*nntp.Conn) error) error
}
```

`source.New(tok, conn)` stays as it is and wraps the single connection in a
`Conns` with a mutex — `cli.Fetch`, `rescue` and `health` keep building
without anyone touching them. New is `source.NewPooled(tok, conns)`. One
loan covers one call of `Locate` or `GetPart`, not a single NNTP line.

As a side effect the generation cache gets better than today: it applies
per token rather than per connection, so every reader of an entry benefits
from a repost found once (Spec §6).

**`pool.Pool`** holds the connections: `-connections 8` by default, built
on the first GET, a dead connection is redialled when lent, and closed after
a few idle minutes. A long-running server should not hold eight idle
connections, and NNTP servers drop them eventually anyway.

---

## 7. The protocol handler

`turbine register` claims `nzblnk:` and remembers who held it before —
throughout without cgo and without further dependencies:

| | claim | read the previous one |
|---|---|---|
| macOS | AppleScript applet via `osacompile` (`CFBundleURLTypes`), `lsregister -f`, then `LSSetDefaultHandlerForURLScheme` via JXA | `LSCopyDefaultHandlerForURLScheme` via JXA |
| Windows | `HKCU\Software\Classes\nzblnk\shell\open\command` via `reg.exe` | `reg query` on the same key |
| Linux | `.desktop` with `MimeType=x-scheme-handler/nzblnk`, then `xdg-mime default` | `xdg-mime query default` |
| DSM | nothing — no desktop, no registration | `register` says so and points to the library file |

The macOS bundle is the only sizeable piece. There the link does not
arrive in `argv` but as an Apple Event after the start, and a Go binary
without cgo cannot receive it — a bundle around the bare binary is started
by the click and gets nothing ([spike-urlhandler.md](spike-urlhandler.md)).
So `register` builds `~/Applications/turbine.app` as an applet whose
`on open location` calls `turbine open` with the link, and sets it as the
default itself; `lsregister -f` alone leaves a previous handler in place.
The bundle has to be in `~/Applications`, and no signing is needed as long
as the user creates it themselves. Foreign links go on with
`open -b <bundle-id> <link>`. `reg.exe` instead of
`golang.org/x/sys/windows/registry` saves a dependency for three calls.

**As of desktop stage 2, this AppleScript applet is only built outside an
app bundle** (CLI users, DSM). Run from inside the desktop `turbine.app`,
`register` builds no applet and makes the bundle itself the default
instead — it already receives the Apple Event directly
(`docs/desktop-design.md` §3.2, §4.1).

`turbine open <uri>` is the short part: split the link, run `h=` through
`token.ParseToken`, on success append and notify, otherwise pass it on
unchanged to the remembered handler. It starts **no** server and talks to
none: if `turbine dav` is not running, the entry is in the file anyway and
appears on the next start. The file is the only contact between the two —
no socket, no PID file, no question of who came first. `open` refuses to
forward to a remembered handler that is turbine itself, which would loop,
and the macOS applet reports a turbine binary that is no longer where it
was registered.

**Notification** goes through `osascript` with title and text passed as
`argv`, `powershell.exe -EncodedCommand` on Windows, and `notify-send --` on
Linux. Where there is no way — DSM, an SSH session, notifications switched
off — the message goes to the log rather than nowhere. `open` writes every
message to stderr as well, notification or not. A failed notice must not
cost the entry: write first, then notify.

---

## 8. When something is missing

A GET on an entry whose segments are gone cannot answer with an error code
once the 206 is out, so aborting the connection used to be the only option.
It no longer is: `dav` and `stream` now serve a definitively lost segment's
bytes as zeros and let the response finish (Spec §8.1). "Definitively lost"
is `source.IsMissing` — a 430 in every generation `0 … MaxGen`, or an
article present but unusable in all of them — never a transport error or
some other server response, which aborts the generation search instead of
counting as a loss.

The fill happens in the plaintext, not the ciphertext: `zipaes.Reader`
assembles the ciphertext for the whole read and decrypts it in one shot, so
a segment invented before decryption would surface as raw CTR keystream —
noise, not silence. Zeroing after decryption is what makes it silence
instead.

A loss is remembered for the life of the `Source`, i.e. for the session, not
written to disk — a repost under a new generation is picked up again at the
next start. That is deliberate: a player retries a failed range dozens of
times, each retry a fresh nine-generation search, so remembering the loss is
what keeps a long-gone segment cheap to keep hitting. More than an
implementation-defined number of **consecutive** gaps (4, matching the
Spec's recommendation) is treated as a broken stream rather than a glitch,
and the read fails after all. Every filled gap is logged as
`segment_missing_filled` with the entry's name and the segment number — never
the token (Spec §9.1).

`fetch` and the legacy export never fill: they assemble straight from
`source.GetPart` and a lost segment makes them fail, rather than writing a
ZIP that looks complete and only breaks open at the AE-2 HMAC. What the fill
costs and buys — how a player actually behaves at a gap, filled or aborted —
is measured in `docs/spike-fehlstellen.md`.

**PAR2 repair while reading is not planned**, although `par2.Repair` lives in
`shared` and `turbine` may use it. The reason is in `daemon-analysis.md` §9:
Reed-Solomon needs every block still present, so a rescue fetches
practically the whole file. As the answer to a 4 MB range request that is
not a repair but a denial of service against one's own account.

---

## 9. Verification

Per the project's rule: a foreign reference for every building block,
and tests that need a tool skip cleanly and do not run under `-short`.

| Building block | Reference | Check |
|---|---|---|
| WebDAV behaviour | macOS `mount_webdav` (present) | mount the library, list a directory, read from the middle of a file |
| WebDAV behaviour, second opinion | `rclone` or `litmus`, if installed | the same path |
| Link format | the examples on nzblnk.info | classic links are parsed **and** classified as foreign |
| Range across the tree | the existing `zipaes` tests | `httptest` against a fake source, no network |
| Concurrency | `go test -race` | two simultaneous ranges on the same entry |

No self-comparison: holding a self-generated PROPFIND against a
self-written parser proves nothing. The hard lesson of this project: a test
that compares two of our own computations proves consistency, not
correctness. It applies here just as it did to the PAR2 set.

---

## 10. Not in this step

- **Read-ahead.** Spec §8.6 asks for it (SHOULD, 5–10 segments), and with
  eight connections it is the lever that turns "plays" into "plays
  smoothly". But built without a measurement it is guesswork: the pool
  first, then measure where it stalls, then a number that comes from the
  measurement.
- **Write access.** The four methods stay at `os.ErrPermission`. A WebDAV
  one drops tokens into would be a second way in next to the link — one too
  many.
- **FUSE.** Stays where `daemon-analysis.md` §9 put it: afterwards, and only
  where it is cheap (Linux, pure Go). Built since as `turbine mount`
  (`fuse-design.md`).

---

## 11. Order of implementation

Two stages, and after the first it is already usable:

**A — library, WebDAV, pool.** `library`, `dav`, `pool`, the two changes in
`shared`, `turbine dav` and `turbine login`. In this stage the library file
is maintained by hand — the format is exactly the link, so "by hand" means
copy and paste. It ends with a mount that holds, and the foreign reference
from section 9 has run.

**B — the way in.** `handler`, `turbine open`, `turbine register`, the
notification per system and the macOS bundle. This stage no longer touches
the WebDAV part; it only writes to the same file. Implemented 2026-09-18.

The split is not a formality: stage B is the only one that behaves
differently per system and whose failures only show on that system. It
should not be in the way when something in A stalls.
