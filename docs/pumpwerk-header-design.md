# pmpwrk's header strip and pause — design

**2026-10-17.** Agreed section by section. Sub-project 3 of the new pmpwrk
interface ([shared-webui-design.md](shared-webui-design.md) §6). Builds on
sub-project 2 ([pumpwerk-ui-design.md](pumpwerk-ui-design.md)), the service
([daemon-analysis.md](daemon-analysis.md)) and turbine's status page
([web-design.md](web-design.md) §5). The mock v13 of 2026-10-08 shows the
strip; where this design and the mock differ, this design holds.

**Goal:** an upload can be paused and resumed — from the page, the REST
interface and the command line — at an article boundary, without anything
posted twice and without losing the stream or the PAR2 work done so far. A
strip on every page shows what the service is doing: state, one bar per
connection, throughput over the last five minutes, and how long the file
and the queue still take.

**Success:** pausing and resuming in the middle of a large file posts every
article exactly once and yields the same PAR2 set as a run without a pause;
the numbers shown match what actually goes out.

## 1. Pause in the service

**Meaning:** paused, nothing goes to Usenet. That holds the running upload,
keeps the next job from starting, and keeps the aftercare from starting a
repost. What only reads goes on: the source directory still enqueues new
files in automatic mode, and the aftercare still checks while no job is
running; a paused upload still holds its connections, and the aftercare
never runs beside an upload.

**State:** `Service` holds `paused`, `pausedSince` and a channel `resumed`,
made anew at each pause and closed at resume — the pattern of `changed`. The
pause is state, not configuration: it lives in `pause.json` in the state
directory beside `queue.json`, holding `{"since": "<RFC 3339>"}`; without
the file the service runs. It survives a restart, as NZBGet's does.
An unreadable `pause.json` at start means paused, with a warning in the log:
when in doubt, post nothing — posted articles cannot be taken back.

**Operations:** `Pause()` and `Continue()` (`Resume` is taken: it rebuilds the
queue at start) are idempotent — a second pause
keeps its `since`. Each notifies through `changed` and logs `paused` or
`continued`. A failed write of `pause.json` does not undo the pause: it holds
in memory at once, and the error is returned so the page can show it; only
a restart would forget it then.

**Effect:**

- `next` takes no job off the queue while paused; `Run` waits for `wake`,
  and `Continue` wakes it.
- The running job waits at the gate of its connections (§2) for `resumed`
  or the end of its context. Cancel during a pause ends it as `stopped`, as
  today. A graceful stop during a pause sets it back to `pending`; after the
  restart it stands first in `queue.json` and starts only on resume — then
  through the bitmap, with PAR2 computed again, which a restart cannot
  avoid.
- Retry and new files enqueue as usual while paused; nothing starts.
- The aftercare starts no repost while paused: it logs the repost as
  deferred and tries again in its next round. A repost already running
  waits at the gate like an upload.
- `pmpwrk repost` runs without the service and does not know the pause. The
  pause belongs to the service.

**Interfaces:**

- `Status` gains `Paused bool` and `PausedSince time.Time`, and `Repost`
  (`ID`, `Name`, `Posted`, `Total`) while an aftercare repost runs. Durations in
  the JSON of `/api/status` are nanoseconds with the suffix `_ns`.
- REST: `POST /api/pause` and `POST /api/resume` answer 204; `GET
  /api/status` carries `paused`.
- Command line: `pmpwrk pause` and `pmpwrk resume` through the existing
  client; `pmpwrk upload -w` shows "paused" instead of a standing bar.
- `/metrics`: `us3_paused`, a gauge of 0 or 1.

## 2. The connection wrapper

The pause and the measurements sit in a wrapper around the connection, in
the service. `internal/pumpwerk/upload` stays unchanged — its stream, its
passes and the determinism tests that carry the repair path (Spec §6, §9.1)
are not touched.

`Service.dial(ctx, cfg)` returns an `upload.Poster`; `runJob`, `repost` and
`rescueAndRepost` take it instead of calling `d.poster(cfg.Server)` directly.
Each call wraps one real connection in a `lane` (`daemon/lanes.go`), which
satisfies `upload.Articles`. The context is the job's, so a cancel reaches
a wrapper waiting at the gate.

**`Post`:**

1. **Gate:** while paused, wait for `resumed` or `ctx.Done()`; on cancel,
   return `ctx.Err()` — `upload` ends the job as it does today. The gate
   sits before the article is sent, so the pause falls between two
   articles. Workers block, the job channel fills, the segmenter and PAR2
   wait with it — the stream stays where it is.
2. **Reconnect:** after more than 30 s at the gate, close the old
   connection and dial anew before sending. A server drops an idle
   connection; this way that drop does not cost one of `upload`'s
   attempts. A failed dial is a real error and goes the usual retry way.
3. **Send and measure:** record start and size of the article before
   sending, duration and bytes after.

**Slots:** `Server.Connections` slots; a new wrapper takes the lowest free
one, `Close` frees it. When `upload` dials again after an error (`Close`,
then `Poster`), the new connection lands on the same slot, so the bars do
not jump. Per slot: whether an article is in flight, since when, its size,
and a smoothed rate in bytes per second (exponential mean over the slot's
recent articles).

**For the page,** per slot `{busy, full, elapsedMs, expectedMs}`, `expectedMs`
being size over the slot's rate. Relative times keep the page's clock out
of it.

**Counter:** one atomic byte counter over all slots — article bytes on the
wire — read by the sampler (§3). `/metrics` gains the counter
`us3_bytes_posted_total` over uploads and reposts; `us3_bytes_uploaded_total`
keeps counting source bytes of completed uploads.

## 3. Throughput and time estimates

**`internal/shared/rate` (new):** the ring of turbine's `status`. `Count(n)`
counts atomically, `Sample()` moves the count into the ring, `Run(stop)`
calls `Sample` at its tick, `Values()` returns bytes per second. Window and
tick are parameters: turbine 60 × 1 s, pmpwrk 60 × 5 s. turbine's `status`
keeps its notices and embeds the ring.

**The curve moves to `internal/shared/webui`:** the template `ui-curve`,
its script and `CurveScale` leave turbine. turbine's status page has since
traded the curve for bars ([web-design.md](web-design.md) §5.3); it keeps
only `CurveScale`, so bars and curve share one scale. The curve is now
pmpwrk's alone, and its rules are these:

- It is inline SVG with a few lines of script, no library.
- It **glides**: the path holds one point beyond the right edge and slides
  left by one step per tick on `requestAnimationFrame`, so a new value
  enters from the right instead of the whole curve jumping, and the right
  edge is never left empty.
- It is **smoothed monotonically** (Fritsch–Carlson): round, but never
  below zero or above a value actually measured — a plain spline would
  overshoot and show throughput that never happened.
- The scale (`CurveScale`: 1.15 × the peak, at least 1 MB/s) follows a new
  peak gradually.
- Without a script it stands as rendered, in straight segments.

**The number beside the curve** is the latest 5 s value of the wire rate —
what goes out now. While paused it is 0 and the curve runs on flat.

**Time estimates**, kept by the service:

- **Basis:** the source rate R of the running job — source bytes per active
  second. Only the articles of this run count (not what the bitmap held at a
  resume); paused time is left out. PAR2 and the yEnc overhead are in R
  already, so the same R serves the queue.
- **This file:** open articles over the article rate of this run.
- **Queue:** this file's estimate plus the sizes in the queue over R, with
  the number of files.
- **Per queue row:** that one file's estimate, not the running sum.
- **Running for:** wall time since the run started; while paused, "paused
  since …" instead.
- **No estimate yet:** until the run has been active for 30 s and posted
  20 articles, "estimating …".
- **No job running:** the queue uses R of the last job, kept in memory
  only; after a restart there is none, and the page shows "–".
- **Format:** below 10 min with seconds ("4 min 12 s left"), above in hours
  and minutes ("1 h 38 min left"); queue estimates read "about". Worded on
  the server, through `i18n`.

`Status` gains `Rate`, `RunningSince`, `FileETA`, `QueueETA` and
`QueueETAs`; durations are `time.Duration`, 0 meaning no estimate. The page
computes nothing.

## 4. The strip on the page

**Template** `strip` in `internal/pumpwerk/web`, on every page right after
`ui-top` — Jobs, Source, Settings; not on login and quit. As in the mock:
the round pause/resume button, title and line, the connection bars with "n
of m connections active", `ui-curve` with the throughput, and the grid of
this file, queue, running for. Below about 720 px the bars and the curve
are left out (`display: none`); button, state, rate and estimates stay.

**States,** every text through `i18n`:

| State | Title | Line |
|---|---|---|
| uploading | "Uploading · *file*" | "Article *x* of *y* · group *g*" |
| aftercare repost | "Reposting · *file*" | "Article *x* of *y*" |
| paused | "Paused" | "Goes on at the next article, nothing is posted twice", then "since *hh:mm*" |
| ready | "Ready" | "The queue is empty" or "*n* files waiting" |

When ready, every bar lies flat.

**Without a script** the button is a `<form method="post">` to `/pause` or
`/resume`, behind `CrossOriginProtection` and the guard like every form,
redirecting back to the page it came from (checked with `webui/auth`'s
`inside`, no open redirect). With the script, `pumpwerk.js` takes the form
over with `fetch` and waits for the event. A failed write of `pause.json`
shows as a notice under the strip.

**`/events`** keeps its events and gains two:

- `changed` now also fires on pause and resume; the page fetches the
  fragment `/strip` again, so button and title change. The server alone
  renders, as with the lists.
- `strip`, once a second while something runs or is paused, and once more
  when all has come to rest (§7, item 9): JSON with the
  finished texts in the page's language — line, rate, this file, queue,
  running for — and `lanes: [{busy, full, elapsedMs, expectedMs}]`. The existing
  `progress` for the running card stays as it is.
- `sample`, every 5 s: all 60 curve values in bytes per second,
  comma-separated like turbine's `data-samples`, handed to the shared curve
  script.

**The bars:** each runs a CSS animation with period `expectedMs` and delay
`-elapsedMs` — after one article comes the next. Every `strip` event sets
period and phase again, so the guess never runs more than a second ahead.
With `expectedMs` below 250, or under `prefers-reduced-motion`, the bar
stands full instead of flickering. One-hertz events alone would show
arbitrary fill levels; this is why the page animates.

**Accessibility:** the button's `aria-label` is "Pause the upload" or
"Resume the upload". Only the title sits in an `aria-live="polite"` region,
so a change of state is announced, not every second. Bars and curve are
`aria-hidden`; their meaning stands beside them as text.

## 5. Proof

- **Pause in the run** with the fake poster: pause in the middle, resume —
  every article goes out exactly once, and the PAR2 set is byte-identical to
  that of a run without a pause. Cancel during the pause ends the job as
  `stopped`. A fake connection dead after the pause: the wrapper dials anew
  and `upload` loses no attempt. Slots stay stable across a reconnect.
- **Persistence:** pause, restart, nothing starts; resume, the job goes on
  from its bitmap. An unreadable `pause.json` starts paused.
- **Aftercare:** no repost begins while paused; it follows in the next
  round.
- **Estimates:** a fake clock — R without paused time, the threshold of 30 s
  and 20 articles, "–" after a restart, the format bounds.
- **`rate` and the curve:** turbine's status tests unchanged, its snapshots
  byte for byte.
- **REST and command line:** pause, resume, status; `pmpwrk pause` against
  a test server. `promtool` over `/metrics` with the new metrics.
- **Pages:** snapshots of the strip in all four states, English and German.
- **In a browser:** pause by click and the button changes; the form without
  a script; the curve never above a measured value and always reaching the
  right edge; the bars
  take period and phase from the event.
- **By hand, against the real Usenet:** a small upload to
  `alt.binaries.test` with `From = probe@example.invalid`, paused for more
  than a minute in the middle and resumed, then `turbine stream` gives the
  file back byte for byte.

## 6. Not in this design

The tray (sub-project 4), the second provider (5), the aftercare view, its
traffic light and notices (6), a per-job speed limit, scheduled pauses
inside pmpwrk (a cron job with `pmpwrk pause` does that), throughput history
beyond five minutes.

## 7. Decided while planning

This design left these open or erred; they were settled while planning and
building, and the sections above follow them.

1. **Checks rest while a paused upload holds its connections.** The
   aftercare never checks beside an upload, and a paused upload is still
   one. §1's "the aftercare still checks" holds only while no job is running.
2. **A deferred repost is kept on the job** (`state.Job.RepostDue`), not only
   in memory: otherwise the aftercare would look at the job again only after
   `Aftercare.IntervalHours` (168 h by default), and a restart would forget
   it. After the continue, the next 15-minute round takes it, whatever the
   interval, with a fresh check. `RepostDue` is also cleared when AutoRepost
   is off.
3. **`Status.Repost`** (`ID`, `Name`, `Posted`, `Total`) carries the state
   "Reposting"; without it the strip would know nothing of a repost.
4. **Durations in the JSON of `/api/status` are nanoseconds** with the suffix
   `_ns` (`file_eta_ns`, `queue_eta_ns`, `queue_etas_ns`): Go encodes
   `time.Duration` so, and the name states the unit.
5. **`Service.Freeze(at)`** is the one test hook for other packages: the
   clock stands and the throughput is not sampled. The snapshots of
   `internal/pumpwerk/web` need both; otherwise "running since" and the rate
   would hang on the test's run time.
6. **Pause and continue without a script** redirect to the form field
   `back`, checked with `auth.Inside` (no open redirect). Without a script
   they return to the tab's address (Jobs, Source, Settings), never to a
   POST-only path.
7. **`GET /strip?from=<path>`** returns the strip as a fragment. The script
   swaps only its state and texts, not the curve and the bars, which it runs
   itself. After a swap of the state part the live title node is kept and only
   its text changes, so screen readers announce the change; a failed fetch
   falls back to a plain form post, and a non-ok answer (an expired session,
   say) reloads the page. Like `/events`, `/strip` answers a missing session
   with 401 rather than the login redirect, which `fetch` would follow to a
   200 that swaps nothing; the script reloads on it too.
8. **The Lucide symbol `pause`** joins `play` in `internal/shared/webui` as
   `ui-icon-pause`.
9. **`strip` is sent only while something runs, is reposted or is paused,**
   and until the lanes are idle and the rate reads 0 — then once more, with
   flat bars, "0 of *m* connections active" and the rate at 0: no swapped
   part of `/strip` holds bars, connection count or rate, so without that
   last event they kept their last running second. Each stream also sends one
   `strip` at its start, for a page older than its stream (a reconnect after
   the job ended). Otherwise "Ready" is at rest; its changes are reported by
   `changed`. The lane keys
   in the event are `busy`, `full`, `elapsedMs` and `expectedMs`; a busy lane
   with no measured rate yet (expected 0) stands full, like one below 250 ms.
10. **`sample` carries all 60 values** (comma-separated), the same form as
    turbine's `data-samples`; a lost event is healed by the next one.
11. **The strip comes through `webui.Page.Strip`** (`template.HTML`) between
    `</header>` and `<main>`; left empty, turbine's page stays byte for byte.
    The quit page inlines `ui.css` and so carries the shared `.curve` rules;
    turbine's own pages stay unchanged.
12. **Pause and continue run under their own lock** (`pauseMu`), the file
    write included. Otherwise a late `WriteAtomic` could overtake a quick
    continue and the next start would be paused.
13. **The gate checks again after waking:** if a new pause comes between the
    continue and the send, the lane waits on. Otherwise one article per
    connection would slip into the new pause. A redial after a long pause
    goes back to the gate before sending, for the same reason.
14. **Two notices for two failures.** A failed write of `pause.json` shows
    "The pause holds, but it could not be saved; a restart would forget it.";
    a continue that cannot remove it shows "The upload goes on, but the saved
    pause could not be removed; a restart would pause again."
15. **While paused with a job current,** the "Running for" row reads "paused
    since hh:mm" (§3); the state line keeps "Since hh:mm" (§4).
16. **`us3_bytes_posted_total` reads the throughput ring's total,** which
    grows at each 5 s sample, so it lags by up to 5 s.
17. **A repost and an upload never post side by side.** The round checked
    at its start, but a health check can take long, and a continue or a new
    file meanwhile starts the next job. So the repost claims its turn under
    the lock the queue takes jobs under: with a job running (or paused) it
    is deferred like one during a pause (`RepostDue`), and a later round
    takes it once no job runs; once claimed, the queue starts nothing until
    the repost ends, and its end wakes the queue.
