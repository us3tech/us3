# pmpwrk's check with a second provider — design

**2026-10-25.** Agreed in conversation. Sub-project 5 of the new pmpwrk
interface ([shared-webui-design.md](shared-webui-design.md) §6). Builds on
the aftercare (`internal/pumpwerk/daemon/aftercare.go`,
[daemon-analysis.md](daemon-analysis.md)) and the health check
(`internal/pumpwerk/health`).

**Why:** the uploaders who use pmpwrk ask for it as a must-have. The
provider an upload was posted to serves its own articles at once; that
proves nothing about the rest of Usenet. Only when a second account at a
provider on a different backbone serves every article is it plain that
the providers have synced it. Each uploader has a different second
provider, so the server is theirs to set.

**Goal:** after every finished upload pmpwrk asks the second provider for
each article until all are there, and records that as the upload's proof:
"confirmed at *host*, *duration* after the upload". If articles are still
missing there when a grace period has run out, the upload counts as having
a problem, the way an upload with missing parts does.

**Success:** a small real upload to `alt.binaries.test` through the first provider is
shown as confirmed at `news.second.example.net` (another backbone) within the
grace period; with the check off, pmpwrk behaves and writes exactly as
before.

**Off unless turned on.** Without a second server, or with the switch off,
nothing of this runs and the pages show nothing of it.

## 1. Configuration

One second server, beside the upload server (`Server.*`). More than one is
not needed now; if uploaders ask, it can come later.

| key | default | meaning |
|---|---|---|
| `Second.Check` | `no` | the switch |
| `Second.Host` | empty | the second provider's reading host |
| `Second.Port` | `563` | always TLS, as `Server.*` |
| `Second.Access` | empty | `user:pass` in one piece, as `Server.Access`; `${SECOND_ACCESS}` or similar |
| `Second.User`, `Second.Pass` | empty | the alternative spelling, as for `Server.*` |
| `Second.Connections` | `4` | connections for one check |
| `Second.GraceHours` | `24` | how long an upload may take to arrive there |

The check runs only with `Second.Check = yes` and a host. The 24 hours are
a guess: the uploaders will say what they expect, and the key lets that
change without a release.

`first.conf` and `pmpwrk.conf.example` carry the keys, commented. A
configuration without them reads as before; `Config.String()` gains one
line for the second server, the password masked like the first.

## 2. Confirmation after an upload

**Start:** when a job ends `done` while the check is on, it waits for its
confirmation. Jobs finished before the check was turned on are not
confirmed retroactively; the aftercare checks them at the second provider
from their next round (§3).

**Schedule,** counted from the job's `Finished`: at 15 minutes, 1, 3, 6, 12
and 24 hours, then every 24 hours, up to the grace period; a last check
falls exactly on its end. With `GraceHours` below 24 the steps past it are
dropped. Every check asks for every article — segments and PAR2 parts —
through `health.Check` with a dial to the second host; that already looks
through the generations (Spec §6), so a repaired segment counts as there.
A check costs about 50 bytes per article (`STAT`).

**Outcomes:**

- **All there:** the job is *confirmed*: host, the time of the check, and
  its distance from `Finished`. No further confirmation checks.
- **Missing, grace not over:** the job keeps *waiting*, with the number
  missing and the next check's time.
- **Missing when the grace is over:** the job has a *problem*: the number
  missing at the second provider. This stands beside missing parts at the
  first provider; sub-project 6 turns both into its traffic light.
- **Not reachable** (connection, login, TLS): the check does not count as
  a finding. It is tried again at the next step. If the grace ends without
  one check that went through, the job is *unchecked*, with the reason —
  not a problem with the upload, a problem with the second account.
  *Builder's reading, decided:* any error `health.Check` returns counts as
  "did not go through", a connection dropped mid-check included; the check
  gives no partial findings and stays as it is, shared with the aftercare.
  The next step repeats the whole check.

**No repost for it.** An article missing only at the second provider
cannot be fixed through the first: the first has it and refuses the same
Message-ID as a duplicate, so nothing new goes into the network. Here a
person decides.

**Beside the rest:** confirmation runs on its own connections at the
second provider, so it runs beside an upload and during a pause — it only
reads. It runs one check at a time, as the aftercare does. It survives a
restart: what it needs is in the job (§4); a step missed while pmpwrk was
down is made up at once.

**After a repost** by the aftercare, the reposted articles are new to the
network: the job waits for its confirmation again, schedule and grace
counted from the end of the repost (`SecondSince`), whatever its state was.
That holds for every repost that actually posted — from the source and the
PAR2 rescue alike — not for one only deferred (`RepostDue`).

**Settings changed:** switching the check off stops further checks; the
jobs keep their state, but the pages hide the second line while the check
is off. Switching on, or changing the host, starts no new confirmation for
jobs already confirmed or with a problem; a job still waiting continues at
the new host. The grace is wall-clock time: if it ran out while the check
was off, the catch-up check decides at once — the articles had their time,
whether anyone looked or not.

**Leaving a state:** *problem* and *unchecked* are findings, not verdicts.
A later check that goes through and finds every article — an aftercare
round (§3) — makes the job confirmed, with that check's time; the line
then gives the real distance, so a late article stays visible.

## 3. Aftercare

With the check on, each aftercare round of a job also checks the second
provider, after the first — except for a job still *waiting*: that one is
the confirmation's (§2), and the aftercare leaves its second state alone
(a fresh job has no `LastCheck` and comes up in the aftercare within
minutes, long before its grace ends). Nor in a round that reposted: the
repost has just put the job back to waiting.

Otherwise the finding is stored beside the first's: a confirmed job that
later misses articles at the second provider has a problem, without a
grace period — it already had its time. A job with a problem or unchecked
becomes confirmed if all are there (§2, leaving a state), and otherwise has
a problem. A job that was never confirmed (finished before the check was
on) is confirmed by this check if all are there, and otherwise has a
problem. A check that does not go through changes nothing and is logged.

The automatic repost still follows the first provider's finding only (§2,
no repost for it).

## 4. State

The job (`state.Job`) gains, all `omitempty`:

- `SecondState`: `waiting`, `confirmed`, `problem`, `unchecked`; empty
  when the check never applied to this job.
- `SecondHost`: the host the state refers to.
- `SecondMissing`: articles missing at the last check that went through.
- `SecondLastCheck`: time of the last check that went through.
- `SecondConfirmed`: time of the confirming check.
- `SecondSince`: the point the schedule counts from — `Finished`, or the
  end of the last repost.
- `SecondError`: the reason of the last check that did not go through.

The JSON of `/api/jobs` carries them as the job does today.

## 5. The pages

**Settings:** a card "Second provider" after "Upload server": the switch,
host, port, user and password (or the locked `${…}` line, as the upload
server shows it), connections and grace hours, a "Test connection" button
that dials the second host with what the form holds and writes nothing,
and Save. It reuses the upload server card's parts. A hint says what the
check is for in one sentence and that it only reads.

**Jobs, finished list:** a done job with a `SecondState` shows a second
line under its aftercare line:

| state | line |
|---|---|
| waiting | "Waiting for *host*: *n* articles not there yet; next check at *hh:mm*." — at the first steps before any check: "Waiting for *host*; first check at *hh:mm*." |
| confirmed | "Confirmed at *host* *duration* after the upload." |
| problem | "*n* articles missing at *host* *duration* after the upload." |
| unchecked | "Not checked at *host*: *reason*." |

All of them through the catalog, English and German, as whole sentences.
The problem line uses the warning colour the page already has for a
failed job. No traffic light, no buttons and no notification here; those
are sub-project 6.

## 6. Log

`slog` events, English: `second_check` (id, host, missing, duration),
`second_confirmed`, `second_problem`, `second_unreachable` (id, host,
error). The credentials never appear, as for the first server.

## 7. Proof

**Automatic,** against a fake reader as the aftercare's tests use:

- the schedule: the steps for 24 hours, for less and for more, and the
  catch-up after a restart;
- all there → confirmed with the right distance; missing → waiting; still
  missing at the end → problem; never reachable → unchecked; reachable
  late → its finding counts;
- an unreachable check is never a finding;
- confirmation runs while an upload runs and while paused;
- a repost starts the waiting again;
- the aftercare's second check: confirmed → problem, never confirmed →
  confirmed or problem, problem or unchecked → confirmed; a waiting job
  and a round that reposted left alone; the repost decision unchanged;
- grace run out while the check was off → the catch-up decides; the
  second line hidden while off;
- the configuration keys with defaults, `${…}` in `Second.Access`, and a
  file without them;
- the settings card: switch, save, test, locked access; the jobs lines in
  both languages;
- with the check off, the existing tests unchanged.

**By hand,** with `SECOND_ACCESS` and `US3_ACCESS` in the environment,
`Second.Host = news.second.example.net`: one small
upload (a few MB) to `alt.binaries.test`, `From` `probe@example.invalid`;
the job shows waiting, then confirmed. The test connection on the card
with a wrong password shows the failure. The problem path is proven by the
tests, not by hand: it would need an article that never arrives.

## 8. Not in this design

More than one second provider. The traffic light, notifications on a
problem, buttons and the per-check history (sub-project 6). Reposting to
the second provider. A metric for confirmations (`/metrics`) — it can come
with sub-project 6's view of the same states.

## 9. Left to the builder

Where the confirmation loop lives (its own goroutine beside `Aftercare`,
or the aftercare's loop with a shorter tick); how the second dial is built
from `Reader` (it takes a `config.ServerConfig`, so a copy with the second
host and credentials does); the field order in the card; the German texts.

## 10. Decided while planning

This design left these open or erred; they were settled while planning and
building, and the sections above follow them.

1. **One more field, `SecondTried`:** the time of the last attempt, also a
   failed one. Without it the next step cannot be told after an attempt that
   did not go through. This adds to §4.
2. **A mutex, `checkMu`, serialises the checks:** the whole `CheckJob` of the
   aftercare (the repost included), each confirmation check with its save,
   and `cleanUp`'s save of the moved source. Each reads the job fresh from
   the store after taking the lock, so none overwrites another's fields;
   `cleanUp` moves the file outside the lock and takes it only to re-read
   the job and save the new `Source`. A confirmation waits for a running
   repost to finish. A repost the pause holds keeps the lock, so the
   confirmation waits until Continue, and its catch-up then decides (a step
   missed meanwhile is due once, §2). Uploads do not take the lock, so the
   confirmation still runs beside an upload and during a pause without a
   repost (§2).
3. **`CheckJob` checks the second provider only if the first went
   through.** If the first fails, `CheckJob` ends with that error, as it
   does today. This adds to §3.
4. **A confirmation round takes every job that is due,** one after the
   other, on a one-minute tick. The aftercare still takes one job per
   round. This adds to §2.
5. **Turning the check on without a host is refused.** The card says "Enter
   the second provider's host to turn the check on." In the file,
   `Second.Check = yes` without a host means off (`On()` is false). This
   adds to §1.
6. **Error texts are redacted** before they go into `SecondError` or the
   log: the second account's password and a user name of 3 characters or
   more become `********`. A shorter user name stays, since replacing it
   would star out its letters all over the text. This adds to §4 and §6.
7. **The duration "after the upload"** is written by `span()` from
   `strip.go` up to 48 hours, above that as "%d days" through the catalog.
   This adds to §5.
8. **`Config.String()` names the second server only when it is on,** so the
   output without it stays byte for byte as it was. This corrects §1.
9. **The login logic of the server card is shared** (`loginOf`) instead of
   copied for the second card. The server card stays byte for byte as it
   was.
10. **A locked `Second.Access` (`${…}`) refuses a host change on the page,**
    as the upload server's login does: otherwise the page would send the
    stored credentials to any host typed there (`docs/web-design.md` §6.1).
    With `${…}` access (or `Second.Pass`) the host and the user are set in
    `pmpwrk.conf`, and the card shows them as text, not as inputs; an empty one reads "(not set)", and turning
    the check on without it says to set the host in the file. This adds to §5.
11. **The card writes `Second.Access` as `user:pass` only when
    `Second.Access` already holds a non-empty value;** otherwise
    `Second.User` and `Second.Pass`, as the upload server card does. This
    adds to §5.
12. **A repost or rescue that fails ends `CheckJob` with its error;** the
    second provider is not checked in that round. This adds to §3.
13. **`second_unreachable` is logged at every attempt that does not go
    through,** not only at a transition. This adds to §6.
14. **In `process`, a job ending `done` takes the live configuration**
    (`Service.Config()`) to decide whether it waits for confirmation, since
    the switch applies at once. This adds to §2.
15. **A grace lowered below a check already made ends the wait:** a
    waiting job with no step left after `SecondTried` is due at
    `SecondSince` plus the new grace. That time has passed, so the next
    round decides, as for a grace that ran out while the check was off.
    This adds to §2.
16. **While waiting, the line shows why the last attempt failed:** with
    `SecondError` set it reads "Waiting for %s: the last check did not go
    through (%s); next check at %s." A trailing period of the error text is
    dropped there and in "Not checked at %s: %s.", so the line never ends
    in "..". This adds to §5.
