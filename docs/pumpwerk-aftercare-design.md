# pmpwrk's aftercare view — design

**2026-10-25.** Agreed in conversation. Sub-project 6, the last of the new
pmpwrk interface ([shared-webui-design.md](shared-webui-design.md) §6). Builds
on the aftercare (`internal/pumpwerk/daemon/aftercare.go`,
[daemon-analysis.md](daemon-analysis.md)), the health check
(`internal/pumpwerk/health`), the check with a second provider
([pumpwerk-second-provider-design.md](pumpwerk-second-provider-design.md)),
the tray ([pumpwerk-tray-design.md](pumpwerk-tray-design.md)) and the mock's
"Nachsorge" artboard (mock of 2026-10-08); where they differ, this design
holds.

**Why:** the uploaders who use pmpwrk upload a lot — many films a day — and
mostly have no aftercare process of their own. The one question they have
about an upload is: *is it, technically, completely up there?* They do not
want to look at every upload to learn that, and they do not want to be
bothered unless something needs them.

**Goal:** pmpwrk answers that question per upload with a traffic light,
shows only what needs attention, repairs what it is allowed to repair on its
own, and tells the uploader — on the page, on the desktop, through a script
on a NAS — when an upload needs a person.

**Success:** with a thousand uploads in aftercare, the page says in one line
how many are fine and lists only the few that are not; an upload that turns
red is reported once — at least once, if pmpwrk is killed while reporting
(§9) — through every way the setup has; a red upload's page
says why in one sentence, shows whether it can still be saved, and offers the
button that would save it.

**Anti-goals:** a list of a thousand green rows; a notice every week for the
same red upload; a repair that downloads tens of gigabytes without someone
asking for it.

## 1. The traffic light

Each finished upload (`done`) has one colour, computed from what the job
already records (no new check):

| colour | when | meaning |
|---|---|---|
| **green** | the last check at the upload server found everything, and — with the second-provider check on — the second provider confirmed it | complete |
| **yellow** | not checked yet; or the second provider's confirmation is still waiting; or something is missing and pmpwrk will repair it on its own (automatic repost on, source unchanged, cap not reached) or a repost is due or running | pmpwrk is on it |
| **red** | something is missing and nothing will repair it on its own: automatic repost off, the source gone or changed, the cap reached, the last repost failed, or not repairable at all; or the second provider has a *problem* or is *unchecked* (second-provider design §2) | needs a person |
| **grey** | red, and someone pressed "Acknowledged" | known, left as it is |

Failed, stopped and rejected jobs have no colour: they are not uploads in
aftercare, the jobs page already shows them.

"Acknowledged" holds until the finding changes: a later check that finds a
different number missing, or everything, gives the upload its colour back.

Defaults stay as they are: automatic repost off, automatic rescue from PAR2
off (`Aftercare.AutoRescue` stays as it is — whoever turned it on keeps it,
and then "source gone, PAR2 suffices" is yellow), checks once a week. The
uploader turns automatic repost on if they want pmpwrk to heal on its own;
this design adds rescue as a button (§3).

*Decided while writing (my calls):*

- **Only PAR2 parts missing, source gone** (decided by the user): red, with
  its own sentence — "*n* PAR2 parts missing; the film itself is complete, but
  its repair cushion is thinner and cannot be restored without the source".
  No repair button applies (a rescue rebuilds segments, not PAR2); it stays
  red, notified once, until someone acknowledges it.
- **Waiting for the 24 hours.** Missing, automatic repost on, but the last
  repost less than 24 hours ago: yellow, and the round checks the upload again
  once the 24 hours are over, not only after the weekly interval — otherwise
  "pmpwrk is on it" would be a week of doing nothing.
- **What an acknowledgement holds:** the finding at that moment — segments
  and PAR2 parts missing at the upload server, whether the source is there,
  the second provider's state and its missing count. Any of these changing
  gives the upload its colour back.

## 2. The aftercare tab

A new tab **Aftercare** between "Source" and "Settings", the mock's
"Nachsorge".

**Top line:** the counts per colour, green first, as plain words and
numbers: "412 complete · 3 being handled · 2 need you · 1 acknowledged".

**List:** red uploads first, then yellow, newest first within a colour; each
row the upload's name, its one-sentence reason (§3) and when it was last
checked; the name links to the upload's page. Green and grey uploads are not
listed — the count says enough; a link "Show all" lists every upload with its
colour, for the rare case someone wants to look one up. A finished job's name
on the Jobs page links to its aftercare page as well.

**Header strip:** while anything is red, the strip on every page shows the
red count, linked to the tab ("2 uploads need you").

## 3. An upload's page

`/aftercare/{id}`, as the mock's artboard, without the history:

- **Head:** name and the colour with its sentence, e.g. "12 segments missing
  at post.example.net; the source is gone, PAR2 can still repair it", "The repost
  failed: *error*", "9 articles missing at news.second.example.net 24 h after
  the upload", "Complete".
- **Facts:** uploaded at, size and articles, the source (there, changed,
  gone), last check; token with the copy buttons the Jobs page has.
- **Where something is missing:** one strip per provider (upload server, and
  the second provider when the check is on), the file from start to end,
  each cell a run of articles, missing ones marked. Below, the **PAR2
  cushion**: "*n* blocks missing — PAR2 covers up to *m*", as a meter; red
  when the loss exceeds it, with "no longer repairable".
- **Repair:** only the buttons that apply:

| case | button |
|---|---|
| source unchanged and something missing | **Repost missing** — also with automatic repost off |
| a version 2 directory segment down to one copy | **Repost missing**, with or without the source (§5) |
| source gone or changed, PAR2 suffices | **Rescue from PAR2**, with the sentence that it fetches practically the whole upload from Usenet |
| always | **Check now** — both providers, without waiting for the weekly round |
| red | **Acknowledged** |

**Repost missing** and **Rescue from PAR2** run a fresh check first and post
what that check finds missing, as the automatic repost does — never from the
stored ranges, which may be a week old; posted articles cannot be taken back.
**Check now** checks the upload server, and the second provider as well —
while the second provider's confirmation is still waiting, its result counts
as a confirmation attempt (second-provider design §2, with its grace), so a
check an hour after the upload cannot make it red.

A button is a person's decision: a manual repost does not wait the 24 hours
the automatic one waits after the last repost, but it keeps the cap
(`Aftercare.MaxReposts`). Each starts in the background and the page says so
("Reposting …", "Checking …"); while paused, a repost or rescue is deferred
as the automatic one is (header design §1), and the page says that too. The
job keeps who deferred it: after the continue, a button's repost goes out by
the button's rules — also with automatic repost off, and with the aftercare
itself off, since the page said it would follow; a repair button pressed
meanwhile brings its own rules. **Repost missing** never rescues and
**Rescue from PAR2** never reposts from the source: when the fresh check
finds the other case, the button posts nothing and the page shows the new
finding with its button. While an upload runs — a paused one too, since it
still holds its connections — **Check now**, **Repost missing** and **Rescue
from PAR2** are refused with a sentence, as the round never checks beside an
upload (§5); "deferred while paused" is the pause without a current upload.
**Acknowledged** reads nothing and stays allowed.
Checks and repairs go through the same lock as the aftercare and the
confirmation (second-provider design §10), one at a time.

## 4. Notices

When an upload **turns red** — not again while it stays red, not when it is
acknowledged — pmpwrk tells. *Turning red* is noticed where a finding is
made: after an aftercare check, a confirmation check, a repost or a rescue —
not when a setting changes and not at start. A setting that makes many
uploads red (automatic repost off, a lower cap) shows on the page at once;
each upload's notice follows at its next check. Uploads already red when
this version first starts count as notified, so an upgrade sends nothing.
Several uploads turning red in one round are one tray notification (a long
round sends one every 15 minutes, §9); the script runs once per upload. pmpwrk tells:

- **The page:** the header strip's count (§2).
- **The tray,** on a desktop with the tray shown: a notification
  "pmpwrk: *name* needs you — *reason*"; several at once in one round become
  one notification "*n* uploads need you".
- **A script:** a new key `Script.Notice` (empty by default) names a script
  that runs once per upload turning red, with the post-script's environment
  plus the event `red` and the reason (`US3_EVENT=red`, `US3_REASON`). It can
  send a mail, a Telegram message, a webhook — pmpwrk knows none of them.
  Same timeout and output handling as the other scripts (docs/scripts.md).
- **The log:** `aftercare_red` (id, name, reason).
- **`/metrics`:** `us3_uploads{colour}` gauge — green, yellow, red, grey —
  so whoever runs Prometheus alerts there (docs/metrics.md).

## 5. The aftercare round

Today a round checks **one** due upload every 15 minutes: at most about 670
a week, too few for a thousand uploads on a weekly interval. A round now
checks **every** due upload, one after another, until none is due or an
upload starts. It still never runs beside an upload (the connection count is
computed for one operation); a round an upload interrupts goes on at the next
tick.

A version 2 upload whose directory segment is down to one copy (Spec §13.7)
gets its second copy as part of the repost: it rides on the switch, the cap
and the 24 hours, so with automatic repost off it waits for **Repost
missing**. A copy needs neither the source nor PAR2, so the rule on lost
articles does not hold it back: when the lost articles in the same finding
may not be repaired (the source is gone and automatic rescue is off), the
copy goes out alone. A copy deferred by the pause goes out after it like any
deferred repost; one held back by the 24 hours after a repost waits for the
upload's next regular check. The upload's page says how many directory
segments are down to one copy and offers **Repost missing** for them,
whatever became of the source.

## 6. State

The job gains what the page needs and the check already computes:

- the lost segment and PAR2 indexes of the last check at each provider, as
  ranges (a few runs, not one entry per article), for the strips;
- the PAR2 cushion of the last check: data blocks lost and recovery blocks
  still there, **in blocks on both sides**. `health.Report.LostRecovery` counts
  PAR2 *articles* today, not blocks (the unit trap `repairState`'s comment
  warns about); the builder converts lost PAR2 articles to the recovery
  blocks they carry through the PAR2 geometry, or, if that is not exact,
  labels the meter in articles on both sides — never a mix;
- the last repost's error, if it failed;
- the acknowledgement: when, and the finding it acknowledged — the one the
  person saw; a check that changed it in between leaves nothing to
  acknowledge;
- who deferred a repost: the aftercare or a button (§3);
- whether the red notice was sent for the current red, so a restart does not
  send it again, and whether a finding's notice is still pending, so a
  restart sends it (§9 item 18).

The colour itself is computed, not stored.

## 7. Proof

**Automatic:** the colour for every row of §1's table, the second provider on
and off; acknowledged holds until the finding changes; a notice once per
turn to red, through tray, script and log, none for yellow, none again after a
restart; the round checks every due upload and stops for an upload; the
buttons — repost with automatic repost off, the cap, no 24 h wait, rescue
only by the button, deferred while paused; the strips from stored ranges; the
counts and the list order; the tab, the strip's red count; the metric; every
new text in English and German.

**By hand:** an upload from sub-project 5's acceptance, made red by a check
against a token whose articles were never posted (nothing posted to Usenet
for this); the page, the notice in the tray, a `Script.Notice` script that
writes its environment to a file; "Acknowledged"; "Check now".

## 8. Not in this design

The per-check history with its forecast (later); automatic rescue from PAR2;
repairs at the second provider; mail, Telegram or webhooks inside pmpwrk;
more than one second provider.

## 9. Decided while planning

This design left these open or erred; they were settled while planning and
building, and the sections above follow them. Items 1 to 7 are the plan's
decisions, the rest came up while building.

1. **The colour comes from `Job.Repairable`,** determined at the last check,
   not from an `os.Stat` on every page load. This adds to §1.
2. **The reason is a value, not a text:** `Reason{Kind, N, M, Host, Err}`.
   The page, the tray, the script and the log each make the sentence in their
   own language; script, log and tray use `Web.Language`, otherwise the
   service's. This adds to §3 and §4.
3. **First start of this version:** if the marker file `notices` is missing
   from the state directory, every red upload counts as notified
   (`RedNotified`), then the file is written, so an update sends nothing. This
   adds to §4.
4. **The tray is told through a hook,** `Service.SetOnRed(func([]Notice))`. It
   is called once per event with all uploads that turned red there; an
   aftercare round collects them and calls it at the end, after the lock is
   released, and in a long round every 15 minutes (item 18). Script and log run in the daemon itself. This adds to §4.
5. **The buttons run in the background** (their own goroutine, `checkMu`). A
   second click on the same upload while the first runs is a note on the page
   ("Already running"), not a second action. This adds to §3.
6. **A security gap closed on the way:** scripts inherited `SECOND_ACCESS`
   and every other variable that `Server.Access`, `Server.Pass`,
   `Second.Access`, `Second.Pass`, `Web.Password` or `Api.Token` read through
   `${…}`, because the script package knew only fixed names. It now also
   drops the names the configuration resolved from the environment for those
   six keys, and keeps doing so after a settings save. docs/scripts.md says what a script gets.
7. **An upload without a check** (`LastCheck` zero) is yellow, as is one whose
   repost is running or due (`RepostDue`). This adds to §1.
8. **The cushion has two sides, and both are blocks.** The data side maps the
   lost segments to blocks by the PAR2 geometry's `M` (segments per data
   block). The existing check divided the segment count by the number of data
   blocks instead, which undercounts when `M` is above one and let a rescue
   start that could not succeed; that bug is fixed here. The recovery side
   counts the blocks each posted PAR2 article carries, checked against
   par2cmdline. This corrects §6, which allowed a fallback to articles.
9. **The constructor is `state.RangesOf`** (the name `Ranges` is the type). This
   adds to §6.
10. **For the kinds `repairing` and `repost_off` the reason carries both
    counts,** segments and PAR2 parts missing (`N`, `M`), so the sentence is
    right when only PAR2 parts are missing; the cap keeps its own pair, the
    reposts so far and the cap. This adds to §3.
11. **A confirmation round and an aftercare round each announce their red
    uploads once,** as one list, not one call per upload. A confirmation
    attempt that did not go through and is not final is no finding and
    settles nothing; only a finding can turn an upload red. This corrects the
    wording of §4.
12. **The second provider's red wins over "not checked yet":** an upload with
    no check at the upload server but a problem at the second provider is red,
    not yellow, so that a switched-off aftercare cannot hide it. This
    adds to §1.
13. **The round checks the due uploads with the oldest check first** (never
    checked first), so a thousand uploads are all reached over the interval.
    This adds to §5.
14. **The buttons refuse while an upload runs,** a paused one included, since
    it still holds its connections and the connection count is computed for
    one operation; the page shows the sentence. "Deferred while paused" means
    a pause without a current upload. `RepostBy` records who deferred a repost,
    and a deferred button repost keeps the button's rules after the continue.
    This adds to §3 and §5.
15. **Acknowledging writes in the background,** holding the finding the person
    saw (`Fingerprint`); a check that changed it meanwhile leaves nothing to
    acknowledge, and a double click is quiet. This adds to §1 and §6.
16. **`RepostError` is also cleared when a check finds everything complete,**
    not only after a repost that worked. This adds to §6.
17. **The strip link comes and goes live.** The strip always carries the
    link's element, hidden and empty while nothing is red, so the strip's
    refresh shows it when an upload turns red and removes it when the last
    red is acknowledged or repaired. This adds to §2.
18. **A notice is marked only after it went out.** A finding that turns an
    upload red collects the notice; `RedNotified` is stored after the script
    ran and the tray was told, and only if the job is still red then. The
    finding also stores `NoticePending`, cleared with the mark: a quit in
    between sends the notice at the first aftercare round after the restart
    (its first tick, when the tray is in place), not at the job's next check
    hours later; at worst it goes out twice, never not at all. A job made red
    by a setting has no pending notice and stays quiet at the restart, as
    §4 says. Until its notice is out the job is not collected again. A round hands its notices on
    at its end and, when it runs long, at least every 15 minutes, so the
    first red of a round over a thousand uploads does not wait hours for the
    tray: "one notification per round" is one per round or per 15 minutes of
    a long round. At shutdown pmpwrk waits up to 30 seconds for the rounds and
    the buttons' actions, so a check that finished gets its notice out. This
    corrects §4 and §6.
19. **Findings from before this version are unknown, not green.** A job
    checked by an earlier version has a `LastCheck` but no ranges and no
    cushion. `FindingsKnown` (upload server) and `SecondFindingsKnown`
    (second provider) mark findings this version computed; without them the
    page shows "Shown after the next check." in place of the strip and the
    cushion. This adds to §3 and §6.
