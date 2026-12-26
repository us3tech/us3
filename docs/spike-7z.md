# Spike: a folder as one encrypted 7z stream

Question: can a second container format carry **several files** — a film
with its sidecars, a season, an audiobook of 230 tracks — and still keep
everything the single-file ZIP of Spec §4 gives: file names hidden, every
byte reachable without downloading the rest, one pass over the source, a
stream that is reproducible byte for byte, and an archive a classic
downloader unpacks by itself?

ZIP cannot: its file names are plaintext. A TAR inside the ZIP hides them,
but a downloader in automatic mode unpacks the ZIP and leaves a `.tar`
behind. RAR5 could, but interleaves its file headers with the data (no
index without walking the archive), puts the data CRC *before* the data,
and is a proprietary format. This spike examined 7z.

## Method

Nothing was posted. A throwaway writer (Python, about 120 lines) produced
7z archives from the format description; `7zz` judged them. A throwaway
reader then worked on the archive cut into 384,000-byte segments, with a
fetch callback that counted the segments it asked for.

The writer uses the method 7-Zip itself picks for `-mx0 -mhe -p`: **Copy +
7zAES, one folder per file**, header encrypted. (A reference archive made
by `7zz` shows the same: 4 files, 4 blocks, `7zAES:19`.)

## Layout

```
[start header]                32 bytes, plaintext
[file 0, AES-256-CBC]         size rounded up to 16
[file 1, AES-256-CBC]         …
[header, AES-256-CBC]         names, sizes, IVs, CRCs; rounded up to 16
[pointer]                     plaintext: position and size of the header,
                              KDF rounds, salt, IV — nothing about the files
```

The start header holds position, size and CRC of the pointer. In 7z terms
the pointer is the `EncodedHeader`.

## Findings

- **The head depends on names and sizes only.** Start header and pointer
  are computed before the first content byte is read. This works because
  the pointer is written **without a digest of the header it points to**;
  7-Zip accepts that. With the digest, the start header would depend on
  the file CRCs and could only be written after the last file.
- **File CRCs are kept.** They sit in the encrypted header at the end and
  are collected during the pass. A classic unpacker verifies every file.
- **AES blocks and articles line up.** The start header is 32 bytes and
  every file is padded to 16, so each file starts on a 16-byte boundary of
  the stream, as articles do (Spec §1.2, block size).
- **Random access costs one cipher block.** CBC needs the 16 bytes before
  the read position. Only a read that starts inside the first AES block of
  an article needs the previous article as well.
- **The listing costs two articles**, the first and the last, fetched in
  parallel: the total size is in the token, so the last article is known.
  With 230 files the header was 33 KB.
- **Small files first.** The writer sorts by size; subtitles and NFO then
  arrive with article 0.
- **Salt and IVs are derived**, one IV per file. The key derivation
  (2^19 rounds of SHA-256, 7-Zip's default) runs once per archive.
- **A wrong password fails in the header**, not at a check value: 7z has
  none. 7-Zip reports a header error or asks whether the password is
  wrong.

## Checks

| Check | Reference | Result |
|---|---|---|
| Integrity, file CRCs included | `7zz t` | "Everything is Ok" |
| Unpacked tree: sub folder, empty file, empty folder, non-ASCII name | `7zz x`, compared with the source | identical |
| Wrong password | `7zz t` | rejected |
| File names without the password | search for the names in ASCII and UTF-16; `7zz l` | not found; listing refused |
| Two runs | byte comparison | identical |
| Start header and pointer from `stat` alone | compared with the written archive | identical |
| Listing over segments | segments fetched | first and last of 14 |
| 300 random ranges of a 5 MB file | the source file | 300/300 |
| Last 10 bytes of the film | segments fetched | 1 of 14 |
| Subtitle file | segments fetched | article 0 only |
| Read starting in an article's first AES block | the source file | correct, 2 articles |
| 230 files in sub folders | `7zz t` | "Everything is Ok", 230 files |
| 230 files, listing over segments | segments fetched | first and last of 164 |

## A classic downloader

SABnzbd 5.1.3 (container image) downloaded a set from a local stand-in
news server, so nothing was posted: a 32.5 MB archive of two video files,
an NFO and three subtitles in a sub folder, PAR2 at 10 %, 99 articles, the
password as `<meta type="password">` in the NZB.

| Run | Result |
|---|---|
| All articles present | Quick Check OK, unpacked with the password from the NZB, tree identical to the source, no `.7z` or `.par2` left |
| 3 data articles answer 430 | "repair is required", repaired, unpacked, tree identical |
| Same, NZB without the password | repaired, then "Unpacking failed"; the `.7z` stays in the incomplete folder |

NZBGet 26.3 (container image, bundled 7-Zip 26.02) took the same articles
from the same stand-in:

| Run | Result |
|---|---|
| All articles present | unpacked with the password from the NZB, tree identical to the source |
| 3 data articles answer 430 | repaired 3 blocks, unpacked, tree identical |
| Same, NZB without the password | repaired, then status `WARNING/PASSWORD`: "Corrupt file or wrong password"; the `.7z` stays in the intermediate folder |

### Go writer

On 2026-12-12 the same runs used the writer in `internal/shared/sevenz`
driven by `upload.Run` (`TestExportV2ForDownloaders`, build tag `manual`),
with the articles served exactly as the uploader posted them (the stand-in
news server hands each exported article out byte for byte, headers
included): a 31.5 MB
stream of one 30 MiB video file, an NFO, two subtitles in a sub folder, an
empty file, an empty folder and a non-ASCII name; block size 375 KiB, PAR2
at 10 %, 82 data and 14 PAR2 articles, the password from the NZB. Same
container images, SABnzbd 5.1.3 (7-Zip 26.01, par2cmdline-turbo 1.5.0) and
NZBGet 26.3 (bundled 7-Zip 26.02); "3 data articles answer 430" drops
segments 2, 29 and 56.

| Run | Result |
|---|---|
| SABnzbd, all articles present | Quick Check OK, unpacked 6 files/folders with the password from the NZB, no `.7z` or `.par2` left; tree **not** identical: SABnzbd's deobfuscation ("renamed 2 subtitle file(s)") moved both subtitles out of `Subs/` to `Bergwanderung.Bergwanderung.de.srt` and `.en.srt` next to the video, contents unchanged |
| SABnzbd, 3 data articles answer 430 | "repair is required", repaired, unpacked; same subtitle renaming, otherwise as above |
| SABnzbd, same, `deobfuscate_final_filenames` off | repaired, unpacked, tree identical including the empty file and the empty folder |
| NZBGet, all articles present | unpacked with the password from the NZB, tree identical including the empty file and the empty folder |
| NZBGet, 3 data articles answer 430 | health 96.3 %, fetched 3 recovery blocks, "Repair complete", unpacked, tree identical |

What SABnzbd did: after unpacking, it renamed the two subtitles and moved
them out of `Subs/` next to the video, leaving `Subs/` empty; their contents
are unchanged. Its log lists the unpacked files under their original paths
(`Subs/Bergwanderung.de.srt`), so the move is a later post-processing step,
not the archive. The setting behind it is `deobfuscate_final_filenames`. The
SABnzbd configuration used for the spike does not set it; it is on by
SABnzbd's default. With the
setting off, the tree is identical to the source. Why it touched this set
and not the spike's is a guess, unverified: this set has a single video
file, the spike's had two. The archive itself unpacks to the source tree in
all runs.

## Reading in turbine

On 2026-12-12 turbine read a version 2 upload end to end, in process.
`TestAcceptance` and `TestAcceptanceMount` (build tag `manual`,
`internal/turbine/web`) start a stand-in news server that holds exactly the
articles `upload.Run` posted: both generations of the directory segments, no
PAR2, since turbine never reads it. They write a library with that entry and
a version 1 entry beside it, and start turbine's interface as `cmd/turbine`
wires it: the shelf over the pooled opener with its gap hooks, the library
pages, play tickets, WebDAV under `/dav/`, and on Linux the FUSE mount. The
handler of `turbine stream` runs beside it on its own pool. The test is the
client. The binaries themselves were not started, because they register
with the desktop. Writer and reader meet in a directory, because
`internal/turbine` may not import `internal/pumpwerk`, test files included
(`internal/shared/layering`).

The folder: a 60 s H.264/AAC clip made with ffmpeg (`testsrc2`, 1280×720,
a 440 Hz tone; 38,524,655 bytes), an NFO, two subtitles in `Subs/`, an empty
file, an empty folder; the entry and the video are both named `Gipfel über
Zermatt`. Block size 375 KiB, PAR2 at 10 %: a 38,525,581-byte stream in 101
data articles, of which segments 0 and 100 are directory segments and were
posted twice, and 16 PAR2 articles.

```sh
US3_EXPORT_DIR=/abs/export US3_EXPORT_SRC=/abs/folder \
  go test -tags manual -run TestExportV2ForDownloaders ./internal/pumpwerk/upload
US3_ACCEPT_EXPORT=/abs/export US3_ACCEPT_SRC=/abs/folder \
  go test -tags manual -v -run 'TestAcceptance$' ./internal/turbine/web
```

`US3_ACCEPT_HOLD=60s` keeps the interface open on 127.0.0.1 after the WebDAV
checks, for a client outside the test; `US3_ACCEPT_DAMAGED=/abs/file.mkv`
keeps the video as played in check g. The mount half needs Linux and
`/dev/fuse`. It ran as root in a container (`golang:1.27-bookworm`, arm64,
`fuse3` installed, `--device /dev/fuse --cap-add SYS_ADMIN`), with the same
variables and `-run TestAcceptanceMount`.

The tests assert every result in the table below except those marked
*observed*: article counts that read-ahead and the cache make vary from run
to run (the ranges cover the runs of 2026-12-12), timings, and what was
checked by hand during `US3_ACCEPT_HOLD` or on the `US3_ACCEPT_DAMAGED`
file.

| Check | Measured |
|---|---|
| a) Source | 5 files and an empty folder; the video starts at stream offset 368 |
| b) Library page | the version 1 entry has a play button, the folder entry is a link to its folder without one; **0** articles fetched |
| b) Folder page | 200, every file listed, a play button on the video only; each directory article (segments 0 and 100) fetched once, nothing else |
| b) Subfolder pages | `Subs` lists its two subtitles, `Extras` nothing |
| b) Play ticket, bytes 0 to 65,535 | 206, equal to the source; *observed:* 2 articles |
| b) 2,000 bytes across the boundary of segments 39 and 40 | 206, equal; *observed:* 15 or 16 articles, read-ahead included |
| b) Last 4,096 bytes | 206, equal; *observed:* 0 or 1 article |
| b) Whole file | 200, `video/x-matroska`, 38,524,655 bytes, SHA-256 equal; *observed:* 94 to 101 articles, by what the ranges before left in the cache, 0.5 to 0.8 s over loopback |
| c) PROPFIND Depth 1 on the entry and on its subfolders | 207; 5 members in the entry, 2 in `Subs`, 0 in `Extras`; every size correct; `Extras` and `Subs` collections |
| c) GET of each file | 5/5 equal to the source |
| c) Clients outside the test | *observed:* `curl -X PROPFIND -H 'Depth: 1'` 207 with the same list; `curl -r` 206 for 2,000 bytes across segments 39/40 and for the last 4,096 bytes, both equal; whole file SHA-256 equal; `ffprobe` on the WebDAV address reads 60.021 s; `ffmpeg -ss 30` decodes the frame stamped 00:00:30.000 |
| d) `ls -la` of the mount | the folder and the version 1 file; **0** articles |
| d) `find` in the entry | all 5 files with their sizes, `Subs`, `Extras`; each directory article fetched once |
| d) `dd bs=4096 skip=4705 count=64` on the video, before any other read of it | 262,144 bytes equal; *observed:* 10 articles |
| d) `sha256sum` of every file | 5/5 equal |
| d) Shutdown | the mount is gone from `/proc/self/mountinfo` |
| e) `stream` handler | a folder; its list names every entry; the one media file is the video; opening fetched each directory article once; 100,000 bytes across segments 39/40 206, equal |
| f) 20 concurrent PROPFINDs on a freshly started turbine | all 207; each of the 2 directory articles fetched **once** |
| g) Segments 10, 40 and 70 deleted, whole file played again | 200, full length; bytes differ inside the three segments and the 16 bytes CBC carries into the next one (Spec §13.9), 0 outside (*observed:* 1,147,046 inside); the gap log names segments 10, 40 and 70, each under `Gipfel über Zermatt/Gipfel über Zermatt.mkv`; 3 notices on the status page; each lost segment asked for in generations 0 to 8 |
| g) The damaged file in ffmpeg | *observed:* decodes to the end, 60 s, 1,295 of 1,500 frames, 11 error lines (the source: 1,500 frames, none) |
| h) Segment 0 deleted in both generations, the turbine that had opened the folder | folder page 200, **0** articles: it keeps the directory per token (Spec §13.8, step 5) |
| h) Same, turbine started again | the library page lists the folder; the folder page answers 502 with "The contents of this folder could not be fetched from the news server. Try again in a moment."; PROPFIND 502; WebDAV GET of the video 502; the version 1 entry plays, 2,000,000 bytes equal; *observed:* the lost segment asked for by each of the three requests, in generations 0 to 8 |
| h) The last segment deleted in both generations | the same as for segment 0 |
| h) Only generation 0 of segment 0 deleted, turbine started again | folder page 200; generation 0 asked, then generation 1; *observed:* 3 articles (generation 0 answering 430, generation 1, segment 100) |
| h) Only generation 1 of segment 0 deleted | folder page 200; generation 1 never asked for; *observed:* 2 articles |
| i) Article restored, same turbine, both variants | folder page 200, PROPFIND 207, the video over WebDAV equal: the failure was not remembered |

Not shown:

- A person watching the video in a browser. The closest is ffmpeg decoding
  it over WebDAV, and decoding the damaged copy through to the end.
- A desktop WebDAV client such as Finder, Explorer or a media server; only
  curl and ffmpeg spoke to the share.
- The mount on a Linux machine of its own and as an ordinary user with
  `fusermount`; it ran as root in a container on a virtual machine.
- The binaries: what `cmd/turbine` adds around the interface (flags, the
  access file, the tray, its own listener) was not part of the run.
- A real news server, with its latency and connection limit; the stand-in
  answers over loopback.
- A run of lost segments too long to fill (the read gives up, Spec §8.1).

## What changes against the ZIP stream

- **The tail can no longer be rebuilt from the token.** Spec §8 lets a
  reader regenerate 274 of the 284 overhead bytes locally. Here only the
  32 bytes at the start and the pointer are derivable once the listing is
  known; the encrypted header carries names and CRCs. If its articles are
  lost beyond what PAR2 repairs, the offsets are gone with it. A v2 has to
  decide whether to protect it further (a second copy under its own
  message IDs, for instance).
- **The token no longer describes the content.** It can carry the stream
  size, but not the list of files; a reader fetches two articles before it
  can serve the first byte.
- **PAR2 is unaffected.** The file ID needs the MD5 of the first 16 KiB
  (Spec §7.3), and those are start header plus file data, known as early
  as today.

## Not shown

- A second, independent 7z reader. Only 7-Zip judged the archives.
- Files above 4 GiB, and archives whose header spans more than the last
  two articles.
- Timestamps and attributes: the writer stores none.
- The same in Go, inside the one-pass pipeline with PAR2 alongside: shown
  since, see "Go writer" above.

The spike's header carried the CRCs in the folder record but had no
SubStreamsInfo, so 7-Zip never verified the file CRCs: a wrong CRC or a
file decrypted under the wrong IV still tested as "Everything is Ok".
The format now carries an empty SubStreamsInfo (`08 00`), with which
7-Zip takes the folder CRCs as file CRCs and checks them (Spec §13.4).
