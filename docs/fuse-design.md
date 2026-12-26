# FUSE for turbine — design

**As of 2026-09-25.** Takes the one item `webdav-design.md` §10 left for
later — "FUSE, afterwards, and only where it is cheap (Linux, pure Go)" —
and turns it into a design.

**Goal:** Plex on the Synology scans a folder and plays from it, and the
folder is the library. No download, no second tool, no `rclone`.

Plex cannot use a WebDAV share as a library; it needs a directory. On the
NAS that leaves `rclone mount` against `turbine dav` — two processes, a tool
to install on DSM, and rclone's own buffer and cache on top of the read-ahead
— or a mount of our own. This is the mount of our own.

---

## 1. What the spike established

A throwaway `go-fuse` mount with one 30 s video, run on the DS920+
(DSM 7.4.1, kernel 4.4.302, x86_64). No code survives from it.

| | |
|---|---|
| mount | as an ordinary user through `fusermount` 2.9.9, no root |
| protocol | FUSE 7.23; `go-fuse` v2.11.0 handles it |
| `allow_other` | works: `/etc/fuse.conf` carries `user_allow_other` |
| read size | at most 128 KB (`max_read=131072`) |
| Plex | scans and plays as its own user (the `PlexMediaServer` user) |
| repeat reads | none: with `FOPEN_KEEP_CACHE` the kernel's page cache served playback and seeking |

**The one obstacle was not FUSE.** Plex got `Permission denied` on `stat()`
of the mount point as long as it lay in a share whose DSM ACL does not
grant `PlexMediaServer` access. Moved into a share that does, it worked.
The ACL is read with `/usr/syno/bin/synoacltool -get /volume1/<share>`.

**One finding with weight:** seconds after the scan, a second Plex process
read the rest of the file — every byte once. For 30 s that is nothing; for
a film it would mean every new title is downloaded whole as soon as Plex
finds it. Which Plex setting causes it is measured before the documentation
states anything (§7).

---

## 2. Decisions

### 2.1 `hanwen/go-fuse/v2`

Pure Go, no cgo, so `make synology` still builds one static binary. Ran on
the NAS unchanged. `bazil.org/fuse` is the alternative and is less
maintained; an earlier study reached the same verdict.
The new dependency pulls in `golang.org/x/sys`.

### 2.2 Linux only

`internal/turbine/mount` builds under `//go:build linux`. Elsewhere `turbine
mount` says that FUSE is not available there and points to `turbine dav`
with `rclone mount`. macFUSE needs a kernel extension and WinFsp needs cgo
(`daemon-analysis.md` §9); neither is cheap.

### 2.3 A shared layer under both front ends

Today `dav.FS` holds two things: what any front end needs — the library as
a tree, refreshed on folder access; size and time of an entry from its
token; the cache of recently opened readers (`keep = 4`); `Pooled` — and
what only WebDAV needs. The first part moves into its own package:

```
internal/turbine/shelf   library → tree, entries, reader cache, Pooled
internal/turbine/dav     WebDAV front end on shelf   (shrinks)
internal/turbine/mount   FUSE front end on shelf     (new, linux only)
```

Both stay under `internal/turbine`: `pmpwrk` needs none of it. The layer
rule (`shared` knows neither side, the sides do not know each other) is
untouched.

### 2.4 Separate processes now, one process possible later

`turbine mount` and `turbine dav` are separate commands, each with its own
pool. `shelf` is cut so that both front ends can hang off one `shelf` and
one pool in one process — what a DSM package will want (§8) — but the
combined command is not built now.

---

## 3. The file system

**Tree and names.** Exactly as in `dav`: paths come from the library, the
title `t` with `/` as folders. A film has the same path under `mount` as
under `dav`. A version 2 entry (Spec §13) is a folder, and the folders and
files inside it follow the archive's directory, fetched on the first look
inside and kept in memory within a bound. They take the token's `Created`
as their time. Their inodes follow the rule below: a file's from its full
path and the token, a folder's, inside an archive as elsewhere, from its
path alone.

**Read-only.** Mounted with `ro`; every writing operation answers `EROFS`
besides.

**Attributes.**

| | file | folder |
|---|---|---|
| mode | `0444` | `0555` |
| owner | the process's user and group | the same |
| size | `FileSize` from the token | — |
| time | `Created` from the token | modification time of the library file |
| links | 1 | 1 |

The spike left links at 0 and times at 1970; neither is acceptable to
tools that take them at their word.

**Stable inode numbers.** A folder's is derived from its path, a file's
from its path and its token, so a file stays the same file to Plex when the
library is reread. The path keeps two titles carrying the same link apart —
each reports one link, and a tool that recognises files by inode would
otherwise take them for one. The token makes a line re-pointed to another
link another file: the page cache must not serve the old link's bytes under
the old number.

**Caching.** A file never changes — the token fixes every byte — so files
are opened with `FOPEN_KEEP_CACHE` and their attributes are valid for an
hour. The kernel's page cache then serves a second read without `turbine`
or Usenet seeing it. A *name*, though, is valid for one second only, for
files as for folders, and every lookup rereads the library (one `stat`
when nothing changed): a title re-pointed to another link must become
another file within a second, not within the hour. A missing name is not
cached at all, so a new link appears within a second.

**Rereading the library.** As in `dav`: on every access to a folder, never
on access to a file. The logic lives in `shelf`, so both front ends behave
alike. An entry that disappears gives `ENOENT` on the next lookup; files
already open keep reading.

**Reading.** `READ` goes to `zipaes.Reader.ReadAt` from the shared reader
cache. Read-ahead (Spec §8 item 6) and filling a definitive loss (Spec §8.1)
come with `Pooled` and apply unchanged. `go-fuse` serves requests
concurrently; the reader is built for that.

**A hard error is `EIO`, never a short read.** A short read is how a file
ends. `spike-fehlstellen.md` found that a WebDAV mount passes a failed
range on as one, and ffmpeg then reports success with half a film. Under
FUSE the error reaches Plex as an error. This becomes a rule in the spec
(§6).

---

## 4. Running it

**Start.** The target folder must exist and be empty; otherwise the start
fails with a message that says which. A dead mount left by a crash
("transport endpoint is not connected") is released with `fusermount -u`
first and then mounted again — otherwise the folder stays unusable after
every crash until someone steps in by hand.

**Stop.** On `SIGINT`/`SIGTERM`: unmount, then close the pool. If Plex has
a file open, the unmount fails with `EBUSY`; then a lazy unmount (`-z`)
follows. The folder disappears at once, the process ends, and Plex's next
read fails. The alternative is a process that hangs while the NAS shuts
down.

**Paths as flags.** `-library` exists; `-access` for the access file joins
it, on `mount` and `dav` alike. Nothing depends on `HOME` or on a terminal
— the DSM task scheduler needs that now, a package later.

**Connections.** `mount` and `dav` run as separate processes with separate
pools. When both run, their `-connections` together must stay within the
account's limit. That is documented, not enforced.

**Logging.** `slog` to stderr, with the same events as `dav`
(`segment_missing_filled`, `library_line_skipped`, …) plus `mounted` and
`unmounted`.

**Autostart on DSM.** A triggered task "boot-up" in the task scheduler,
under the user's own account, not root. The recipe goes into the
documentation together with the ACL note from §1.

---

## 5. Plex

Documentation, not code:

- Plex notices changes through `inotify`, which reports nothing on FUSE.
  New titles appear on the periodic scan or one started by hand.
- The mount must lie in a share whose ACL grants `PlexMediaServer` access.
- What Plex reads after a scan, and which setting stops it, is stated only
  once measured (§7).

---

## 6. Spec

A new **§8.2 File-system access**, in both language versions:

- A reader serving through a file-system interface MUST report a read it
  cannot serve as an error and MUST NOT return fewer bytes than asked for
  except at the end of the file.
- It MAY let the operating system cache the content without limit: a
  token fixes every byte.

---

## 7. Tests

**`shelf`.** The `dav` tests for the library and the reader cache move
with it and must pass unchanged — that is what shows the split to be a
rearrangement and nothing else.

**`mount`, against the real kernel.** A test mounts a temporary folder over
the NNTP stand-in carrying a real uploaded stream, and checks:

- the file through the mount is byte-identical to the source, including
  ranges in the middle;
- attributes as in §3; writing gives `EROFS`;
- a link added to the library appears without a restart;
- a definitively lost segment reads as zeros; a hard error gives `EIO`,
  not a short read.

The foreign reference here is the kernel itself: it decides what a program
such as Plex actually gets to see. Without `/dev/fuse` the tests skip
cleanly, and they do not run under `-short`. On macOS they run in Docker
with `--device /dev/fuse --cap-add SYS_ADMIN`, through a `make test-linux`
target. Whether FUSE works inside Docker Desktop's VM is the first step of
the implementation.

**Acceptance on the NAS.**

1. *What Plex reads.* The spike's throwaway mount with a large local video,
   no Usenet: how much Plex reads after a scan, and which setting —
   video preview thumbnails, intro and credit detection, extensive media
   analysis — stops it. Written up as `docs/spike-plex.md`.
2. *`turbine mount` against Usenet.* Plex scans and plays a real title.
   That needs a new small test upload to `alt.binaries.test` — the last
   token is gone — and is asked for before it happens.

---

## 8. Not now: a DSM package

A `.spk` is the later goal. Nothing here stands in its way: DSM 7 runs a
package as its own user rather than root, as the spike ran; the binary is
static; stop is a signal. What it adds is its own project — credentials
without a terminal (an install wizard or a small web page), a way to add
links on a NAS that has no browser to hand them over, a share the package
creates with an ACL for Plex, and one process serving `dav` and `mount`
(§2.4). A package user may use `fusermount` like an ordinary user: shown on
2026-11-14 with a throwaway `.spk` on the DS920+ (DSM 7, kernel 4.4).
Run as `run-as: package` — its own user in group `synopkgs`, no
capabilities — `turbine mount` mounted through the setuid `fusermount`
with `allow_other`, another user could read the folder, and stopping the
package unmounted it cleanly. The package's `var` directory lies at
`/volume1/@appdata/<package>`. Installing an unsigned package needs only
"Manual install" in Package Center; DSM 7 has no trust-level setting.

---

## 9. Order of implementation

1. FUSE inside Docker on macOS: `make test-linux`, a trivial mount.
2. `shelf` split out of `dav`; the `dav` tests pass unchanged.
3. `-access` on `dav`.
4. `internal/turbine/mount` with its kernel tests.
5. `turbine mount`: start, stale mount, stop, lazy unmount.
6. Spec §8.2 in both versions.
7. Acceptance on the NAS, both parts; README, `webdav-design.md` §10, the
   DSM recipe.
