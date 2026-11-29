# Spike: read-ahead — how far, and does it pay?

`webdav-design.md` §10 parked read-ahead with a condition: "built without a
measurement it is guesswork: the pool first, then measure where it stalls,
then a number that comes from the measurement." The pool is in. This is the
measurement.

No code survives from this spike. Measured on macOS 26 (Darwin 25.6),
arm64, against a real read host for the network figures and against a
stand-in for everything else.

## What the network costs

A throwaway NNTP client, standard library only, read-only, fetching foreign
articles of segment size from `alt.binaries.test`. Nothing was posted.

| | |
|---|---|
| dial + TLS + AUTHINFO | 208–348 ms |
| round trip to the first response line | min 25 ms, median 31 ms, max 98 ms |
| one connection, payload | ~125 Mbit/s |
| four connections | 256 Mbit/s |
| eight connections | 315 Mbit/s |

A 375 KB segment therefore costs about **57 ms**: 31 ms waiting for the
server, 26 ms of transfer. The dial cost is why the pool keeps connections.

## What a client actually asks for

The stand-in serves a real stream — a 40 s clip at 30 Mbit/s (144 MB, 395
segments) run through `zipaes.Writer`, cut into articles, handed back with
the latency above. The reader is the real `zipaes.Reader`; only the network
is simulated.

| Client | Request size |
|---|---|
| ffmpeg over HTTP | 32 KB — 4629 of 4636 reads |
| macOS WebDAV mount (`x/net/webdav`, same stack as `turbine dav`) | 100–150 KB ranges, serially, 58 ms apart |

**Both are smaller than one 375 KB segment.** Every read touches exactly one
segment, so fetching the segments of a range in parallel — Spec §8.4 —
cannot help: there is never more than one. Read-ahead is the only lever.

## What it is worth

Reading the whole film as fast as the link allows. Real time is 40 s.

Read-ahead depth, at eight connections:

| ahead | duration | wait per segment (median) |
|---|---|---|
| 0 | 23.0 s | 57 ms |
| 1 | 22.2 s | 55 ms |
| 2 | 11.2 s | 1 ms |
| 4 | 5.6 s | 0 |
| 8 | 2.8 s | 0 |
| 16 | 2.8 s | 0 |

Connections, at a read-ahead of eight:

| conns | duration |
|---|---|
| 1 | 22.3 s |
| 2 | 11.1 s |
| 4 | 5.5 s |
| 8 | 2.8 s |

The speed-up is **min(depth, connections)**, and neither alone is enough.
Today's 1.7x margin over real time is not comfort: it holds for a 30 Mbit/s
film on a 31 ms link, and nothing worse. A 60 Mbit/s remux, or a link twice
as far away, stalls.

**A depth of one buys nothing** (22.2 s against 23.0 s). Pulling in the next
segment only when the current one is asked for keeps the pipeline exactly
one deep; the follower is fetched while the current segment is, and by the
time it is wanted the one after it has not been started. The depth has to be
refilled on every access, not advanced by one.

## What it costs when the guess is wrong

Segments transferred against segments actually read:

| Access pattern | transferred | never read |
|---|---|---|
| straight through | 395 | 0 — 0 % |
| ten seeks across the film | 369 | 16 — 4 % |

A seek wastes at most one depth of segments and then runs sequentially
again. **No sequential-access detection is needed**; Spec §8.6 says
read-ahead is for sequential patterns, but guessing wrong is cheap enough
that recognising the pattern would cost more than it saves.

## Where it hurts

Read-ahead beyond the pool's width buys no throughput but delays real reads,
because the prefetchers hold the connections a real read then queues behind:

| depth / connections | duration | worst wait |
|---|---|---|
| 8 / 8 | 2.79 s | 57 ms |
| 16 / 8 | 2.77 s | 85 ms |
| 32 / 8 | 2.77 s | 176 ms |
| 8 / 1 | 22.26 s | 376 ms |

The worst wait triples while the duration does not move. A real read that
misses the prefetched window — the first segment, or a seek — pays it.

## Recommendation

1. **Read ahead as deep as the pool is wide**, refilling the window on every
   access rather than advancing it by one. With the default of eight
   connections that is eight segments, inside the 5–10 of Spec §8.6.
2. **Never deeper than the pool.** It buys nothing and costs a real read up
   to three times its wait.
3. **Do not detect sequential access.** Blind read-ahead wastes 4 % on a
   seek-heavy pattern and nothing on a sequential one.
4. A prefetch must not turn a missing segment into a stream-breaking run
   (Spec §8.1) — it is a guess, and a guess that misses is not a gap.

## Against real Usenet

The stand-in was later checked against the real thing. A 26 MB clip (68
segments of 375 KB plus 11 PAR2 articles) was posted to `alt.binaries.test`
and read back through `turbine stream`, which sets the read-ahead depth from
the connection count. Four passes each, whole file, as fast as the link
allows:

| connections | passes (s) | median |
|---|---|---|
| 1 | 5.21 / 3.45 / 3.76 / 3.82 | 3.8 s |
| 8 | 1.30 / 0.73 / 0.55 / 0.81 | 0.77 s |

A factor of **5**, against the 8 the stand-in predicted. The first pass of
each set is the slowest — the pool still has to dial, at 200–350 ms per
connection — and with only 68 segments the run-up weighs heavily: the window
is not full until the eighth segment. The stand-in ran 395 segments, where
that cost disappears into the average.

Throughput lands at 270 Mbit/s over eight connections, close to the 315
Mbit/s that raw NNTP managed, so little is lost to yEnc, CRC and AES. On one
connection it is 55 Mbit/s rather than the 125 Mbit/s a bare connection
reaches, which is the same finding from the other side: without read-ahead
the per-segment round trip is dead time nothing fills.

So the direction and the mechanism hold against real Usenet; the factor is
smaller than the stand-in suggested for a file this short.

## Several streams, one pool

`dav` keeps up to four readers (`keep = 4`), each reading ahead as deep as
the pool is wide. Films read at the same time therefore overbook it. Each
stream is 30 MB, read as fast as the link allows:

| streams | depth each | wall | worst wait |
|---|---|---|---|
| 1 | 8 | 684 ms | 58 ms |
| 2 | 8 | 1.242 s | 57 ms |
| 2 | 4 | 1.242 s | 57 ms |
| 4 | 8 | 2.373 s | 169 ms |
| 4 | 2 | 2.382 s | 57 ms |

Throughput divides fairly either way — the pool caps the total, so four
films take four times as long as one, and fastest and slowest finish within
a millisecond of each other. Splitting the depth costs nothing measurable
(2.382 s against 2.373 s).

What it buys is the worst wait: **169 ms against 57 ms**, a third. That is
the overbooking finding again, now between streams rather than within one.
A fixed share per reader is no answer, because it would hold a single
stream, the common case, to an eighth of the pool.

### A shared budget, built and dropped

The obvious fix is a prefetch budget shared by all readers of one share: the
whole pool to one stream, a split to four. It was built — a semaphore of
pool width that a prefetch draws from without waiting, skipped when empty —
and measured on the same stand-in (8 connections, 57 ms a segment, four
30 MB streams, as fast as the link allows):

| four streams | worst wait | p99 |
|---|---|---|
| no budget | 174 ms | 116–162 ms |
| shared budget | 116 ms | 113 ms |
| shared, split evenly among readers holding a slot | 116 ms | — |
| shared, split among readers seen in the last second | 116 ms | — |
| shared, next segment always started | 115 ms | 114 ms |
| fixed depth 2 per reader | 58 ms | 57 ms |

No budget gets below two round trips. Fixed depth 2 does because every
stream always has its next segment in flight, so a read joins a running
fetch; a shared pot cannot promise that — whichever stream refills first
takes the slots, and a read whose next segment was turned away queues its
own fetch behind a full pool. The one that works is the fixed share already
ruled out.

Then the same four streams at a player's pace instead of flat out, starting
0.7 s apart:

| four streams at | no budget | shared budget |
|---|---|---|
| 30 Mbit/s each | worst 23 ms, p99 1 ms | worst 23 ms, p99 1 ms |
| 80 Mbit/s each | worst 79 ms, p99 2 ms | worst 44 ms, p99 1 ms |

**The overbooking is an artefact of reading flat out.** At a film's bitrate
the pool has slack and the budget changes nothing. It starts to matter only
at four times 80 Mbit/s — 320 Mbit/s, more than the 315 Mbit/s eight
connections to that provider deliver — where the link, not the pool, is the limit.
The budget was therefore not merged: code in the read path for a load the
line cannot carry.

## What this does not prove

- One film, 26 MB, one evening, one route to the provider. The factor depends on
  the round trip, and a worse link makes read-ahead matter more, not less.
- Several streams were measured against the stand-in only, not against
  Usenet: that would have meant posting a second film for one number.
- The paced run is the stand-in again, with players simulated as steady
  readers. A real player reads in bursts to fill its buffer; a burst of four
  at once sits between the two tables.
