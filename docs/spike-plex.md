# Spike: what Plex reads from a mounted library

`turbine mount` fetches only what is read. So the question for a Plex user
is what Plex reads on its own: while scanning, and in its nightly
maintenance window. Every byte read there is a byte fetched from Usenet.

No code survives from this spike. Measured on a DS920+ (DSM 7.4.1, kernel
4.4, x86_64) with Plex Media Server 1.43.3, all library settings left at
their defaults, 2026-09-26/27.

## The setup

Two mounts side by side in `/volume1/video`, both scanned by the same
Plex as movie libraries:

- **A probe mount** — a throwaway `go-fuse` filesystem serving one real
  1.66 GB video from local disk, logging every `OPEN` and `READ` with
  offset, size, uid and pid. No network involved; it shows *what* Plex
  reads.
- **`turbine mount`** — the real thing, serving Tears of Steel (584 MB) and
  a 7.8 MB test clip from Usenet. It keeps no read log; the process's
  `rchar` from `/proc/<pid>/io` shows *how much* it read, sockets included.

All reads came from a single user, `PlexMediaServer`.

## Adding a title

| When | What Plex read from the 1.66 GB probe |
|---|---|
| adding the library (scan) | 64 KB + 128 KB at the start, 68 KB at the end — **260 KB** |
| later scans and refreshes | opens only, no reads: the page cache served them |

Adding a title costs a few hundred kilobytes. That matches what
`docs/synology.md` already says, and playback and seeking were instant.

## The night

Baseline taken at 14:11: probe log at line 18, `turbine` at `rchar` 14,950.
Read back at 17:33 the next day.

| When | What | Read |
|---|---|---|
| 05:17:07–05:17:14 | one scanner process (pid 6312) on the probe | **the whole file, 1.66 GB**, sequentially in 64–128 KB reads, 7 s |
| 05:17 | Plex's logs: "Deep Analysis" (`--analyze-deeply`) and "Chapter Thumbnails" for newly added items | — |
| 06:47 | Plex's logs: "Credits" detection on the test clip, through the `turbine` mount | — |
| over the night | `turbine` | **~810 MB** (`rchar` 809,507,971) |

The probe proves the pattern: in the first maintenance window after a
title is added, a scheduled task reads **the entire file once**. The only
tasks logged at that minute were deep media analysis and chapter
thumbnails; deep analysis reads the whole file for its bitrate profile, and
the 7-second sequential sweep fits it better than thumbnail extraction
does. `turbine` read about 1.4 times its library overnight — one full pass
over Tears of Steel plus protocol overhead, the credits detection on the
clip, and whatever the log cannot attribute (see below).

## Recommendation

Adding titles is cheap; the first night is not. Each new title is fetched
from Usenet in full once, in the maintenance window. For most accounts that
is harmless — it is one viewing's worth of traffic, and it runs while nobody
watches. Where it matters (a metered account, a large backlog added at once,
or the connection limit shared with viewers at night), turn these off
**for the library on the mount**:

- in the library's advanced options: video preview thumbnails, chapter
  thumbnails, intro markers and credits markers;
- server-wide, under Settings → Scheduled Tasks: "Perform extensive media
  analysis during maintenance" — this one cannot be limited to one library.

Menu labels vary between Plex releases; the names above describe the
options rather than quote them.

What is lost: seek-bar previews, "skip intro/credits" and Plex's own
bitrate estimate, which it only uses to choose a transcode.

## What this does not prove

- **The settings were not switched off one by one.** Which task read the
  file is inferred from Plex's logs at the same minute, not measured
  setting by setting. Turning them off is the recommendation; whether each
  one alone stops the full read is untested.
- **`turbine`'s night is not time-resolved.** `rchar` is one counter for the
  whole period from 14:11 to 17:33 and includes any daytime playback after
  the baseline and NNTP overhead; it confirms the order of magnitude, not
  which task read how much.
- One Plex version, one NAS, three titles. Plex changes its scheduled tasks
  between releases.
