# Spike: a gap while streaming — abort or zeros?

Tests what Spec §8.1 rests on: when a segment is gone from every
generation, is it better to abort the running response, as
`webdav-design.md` §8 had it, or to serve its bytes as zeros?

No code survives from this spike. Measured on macOS 26 (Darwin 25.6),
arm64, with VLC 3 and ffmpeg 7.

## The setup

A stand-in server serves one file through `http.ServeContent`, the same way
`turbine dav` does, with one 360 KB stretch either zeroed or unreadable.
The unreadable case reproduces today's behaviour: the read fails,
`ServeContent` stops mid-206 and the connection dies.

The clip is 90 s of H.264 at 38 Mbit/s (430 MB), in MP4 and, remuxed
without re-encoding, in Matroska. At that rate 360 KB is about 75 ms of
video. The gap was placed at 15 % … 85 % of the file, never in the header.

A run counts as *played* when VLC reaches the end of its given run time,
and as *stopped* when it ends early. Every run was checked at the server
to make sure the gap was actually served — a reader that never touched it
would prove nothing.

## What's proven

| Reader | Gap as zeros | Gap as abort |
|---|---|---|
| VLC, MP4 | ✅ 6 of 6 played | ❌ 0 of 1 — ends at the gap |
| VLC, Matroska | ⚠️ 11 of 16 played | ❌ 0 of 1 — ends at the gap |
| ffmpeg demuxer, Matroska | ✅ 16 of 16 | not measured |

Filling never made a run worse than aborting did.

**The abort ends the film.** VLC retried the range about 60 times, each
time 512 bytes further along, took the repeated failure for end of file and
stopped playback at the gap — 45 s into a 90 s clip:

```
Failed to read 235551 bytes sample at 215392114 → EOF reached → end of playlist
```

For `turbine` those 60 retries would be 60 fresh generation searches, about
540 pointless article lookups for a segment that is certainly gone. That is
what the session-wide memory of a lost segment in Spec §8.1 is for, and it
is worth having whether or not the gap is filled.

**What it costs when it works.** The decoder loses 2 to 34 frames, i.e.
0.07 to 1.1 s. More than the 75 ms the gap covers, because a container
resynchronises at its next structural boundary rather than at the next
byte. In MP4 a single frame was badly damaged (10.7 dB PSNR against the
original), the rest of the file decoded unchanged.

**Matroska in VLC is a coin toss, and the coin is nailed down.** Its
demuxer reports the zeros as `Dummy Element at unexpected position...
corrupted file?` and skips to the next upper element. Where that works, the
film runs on; where it doesn't, it looks for the cues, finds nothing usable
and reports end of file:

```
Dummy element too large or misplaced at 215654400... skipping to next upper element
→ find KaxCues FIXME → EOF
```

Which of the two happens depends on the position, not on chance: the same
offset fails reproducibly, whether VLC plays into it or seeks there first.
Offsets at 50 %, 55 %, 65 % and 80 % failed; 15 %, 20 %, 25 %, 30 %, 35 %,
40 %, 45 %, 60 %, 70 %, 75 % and 85 % played through. Presumably it depends
on whether the gap swallows a cluster header or only block payload — that
was not established.

**The ffmpeg demuxer survives every position**, which matters because Plex,
Jellyfin and Infuse read through it rather than through VLC's own.

## What a cleverer fill does not buy

Since the reader knows the container from the token's extension, a fill
that Matroska reads as empty space suggests itself. Three were measured
against the same fifteen positions:

| Fill | VLC played |
|---|---|
| zeros | 11 of 15 — fails at 50, 55, 65, 80 % |
| `0xFF` (a valid EBML number, unlike `0x00`) | 11 of 15 — fails at 40, 45, 55, 80 % |
| a chain of 8-byte Void elements, ending flush with the gap | fails at all four |
| one Void whose size reaches to the next cluster | fails at all four |

Same rate, different positions: `0xFF` rescues 50 % and 65 % and breaks
40 % and 45 %, which zeros survive. So the content of the fill does not
decide the outcome — the position does.

The reason is that a demuxer that runs into the gap is usually inside a
block whose size came from the lost bytes. It consumes the fill as payload
and resumes reading elements at an offset nobody can compute without those
bytes. A valid element placed *somewhere* in the gap only helps if the
demuxer happens to look at it. A Matroska parser inside `turbine` would
not know the lost sizes either, so it could not place one better.

Zeros stay: no container knowledge in the streaming path, and nothing to
gain from any of the alternatives.

## Why zeros are safe here

The plaintext is AES-CTR: the keystream depends on the position, not on the
preceding bytes, so a missing stretch damages only itself. Streaming never
reads the AE-2 HMAC either (Spec §8, item 6), so nothing verifies the file
as a whole. Both stop being true for the legacy export, which is why
Spec §8.1 forbids filling there.

## The same question through a WebDAV mount

The measurements above went through HTTP, where VLC retried the failing
range about sixty times before calling it the end of the file. A mount goes
through the kernel's WebDAV client instead, and it was an open question
whether that client retries the way a player does.

It does not. A stand-in WebDAV server (`x/net/webdav`, the same stack
`turbine dav` uses) served a real 144 MB clip with one window at the 50 %
mark that always fails:

| Reader | Attempts on the bad window | Result |
|---|---|---|
| `dd`, 1 MB blocks across the window | 2, 41 ms apart | short read, exit 0, no error |
| ffmpeg, whole file | 1 | stops at 20.06 s of 39.93 s |

The control run over the same mount without a failing window plays all
39.93 s, so the stop belongs to the gap, not to the mount.

**The mount barely retries at all — and that makes it worse, not better.**
The failure surfaces as a short read, which every reader above it takes for
the end of the file: ffmpeg reports success and silently delivers half the
film. Over HTTP the film at least ends loudly. So a hard read error ends the
film on both paths, and the filling of Spec §8.1 carries the mount exactly
as it carries the HTTP reader.

## Open

Only VLC and ffmpeg were measured, both on macOS. Infuse, Plex's own
player, Windows' and Synology's players are untested.

Whether a gap that hits a Matroska cluster header is what separates the
failing positions from the surviving ones was not verified.

Only one gap at a time was tried. Two or three adjacent gaps, which the
recommended limit of 4 in Spec §8.1 would still fill, were not tried.
