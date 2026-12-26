# pmpwrk's new interface, core — design

**2026-10-08.** Agreed section by section. Sub-project 2 of the new pmpwrk
interface ([shared-webui-design.md](shared-webui-design.md) §6). Builds on
`internal/shared/webui` (sub-project 1), [daemon-analysis.md](daemon-analysis.md)
(the service) and [web-design.md](web-design.md) (turbine's interface, whose
look and manner pmpwrk now takes). The mock agreed on 2026-10-08 shows the
pages; where this design and the mock differ, this design holds.

**Goal:** pmpwrk can be run from the browser alone — on a NAS and on a
desktop — without anyone opening `pmpwrk.conf`, except by choice. Jobs can be
cancelled, retried and reordered, a finished upload hands out its `nzblnk:`
link, token and NZB, the source directory works manually or automatically,
and the settings are a page.

**Not here:** the header strip with pause, throughput curve and time
estimates (sub-project 3), the tray (4), the check with a second provider
(5). The aftercare view with its traffic light and its "Aftercare" tab
is in [pumpwerk-aftercare-design.md](pumpwerk-aftercare-design.md).

## 1. Pages

The frame is `webui`'s: name `pmpwrk`, tabs **Jobs**, **Source**,
**Settings**, login and quit pages from `webui`.

- **Jobs** `/`
  - **Running:** file, size, progress bar, "n of m articles · PAR2 alongside
    (x %)", button **Cancel**.
  - **Queue:** drag handle, position, name, size, "Remove from the queue".
    Without script, ↑/↓ buttons as a form do the same.
  - **Finished:** everything that has ended, newest first. A finished upload
    has a copy menu (§5); a failed or stopped one has **Retry**; a rejected
    one shows its reason only. The line says in text what the last aftercare
    check found (the coloured dot comes with sub-project 6).
- **Source** `/source`: the source directory, the switch **Manual |
  Automatic**, the files in it with their state (§4), and the sentence that
  uploaded files move to the done directory and nothing is ever deleted.
- **Settings** `/settings`, cards in this order:
  - **Upload server** (§3), with **Test connection**;
  - **Source**: mode, source directory, done directory, settle time;
  - **Aftercare**: interval (0 turns the checks off; a negative value does not
    load), repost automatically, rescue from PAR2
    automatically, at most n reposts;
  - **Protection** (`webui`'s card);
  - **API token**: shown, copyable, **Generate new**;
  - **Language** (`webui`'s card);
  - **This computer** (`webui`'s card): for now only **Quit pmpwrk**; the
    tray switch comes with sub-project 4.

The field "file on the server" of the old page is dropped. A file outside
the source directory goes up with `pmpwrk upload`.

Live parts listen to one EventSource stream, `/events`. It reports "this
part changed" and the running job's progress. The script sets the progress
bar itself; a list that changed is fetched again as an HTML fragment from
the server, so only the server renders.

## 2. Packages

| Package | Holds |
|---|---|
| `internal/pumpwerk/web` (new) | handlers, templates, `pumpwerk.css`/`pumpwerk.js`, the event stream; uses `webui`, `webui/auth`, the daemon and the config |
| `internal/pumpwerk/api` | the REST interface and `/metrics`, bearer token only, as today; its embedded page (`web/`, `app.js`) is removed |
| `internal/pumpwerk/config` | + the line-preserving writer (§3), the file created at first start, the origin of every value |
| `internal/pumpwerk/daemon` | + the persistent queue and `Move`, the manual mode of the watcher, the status `stopped`, taking over changed settings at run time |
| `internal/shared/nzblnk` (new) | `Link`, `ParseLink`, `String`, `Path` from `internal/turbine/library/link.go`; turbine keeps an alias |
| `cmd/pumpwerk/serve.go` | default path in the config directory, first start without a file, instance file and probe via `appfile` |

One mux: `/api/` and `/metrics` check the bearer token and nothing else;
everything else goes through `webui/auth`'s guard, inside
`http.NewCrossOriginProtection()` like turbine's.

## 3. Settings and `pmpwrk.conf`

The page writes `pmpwrk.conf` — one file, one truth, the NZBGet way
(pmpwrk's file already has NZBGet's form).

- **Writing:** `config.Save` changes only the value on the line of each
  changed key; indentation, comments and order stay. A missing key is
  appended at the end. Written atomically (`appfile.WriteAtomic`), mode 0600.
- **Hand edits win:** before writing, pmpwrk compares the file's content with
  what it loaded or last wrote itself, so two saves in a row go through. If
  someone edited it since, nothing is written and the card says "pmpwrk.conf
  was changed by hand — restart pmpwrk to use it."
- **Locked values:** a value whose text holds `${…}` is shown read-only, raw
  and resolved — "`${US3_ACCESS}` — from the environment", "`${MainDir}/in`
  → `/volume1/us3/in`". Only the file changes it. One rule for every such
  value, so the page never replaces a derivation with a literal behind the
  user's back. The secrets — `Server.Pass`, `Server.Access`, `Api.Token`,
  `Web.Password` — show only their raw text, never what it resolves to. A
  name set neither above nor in the environment stays as written; the page
  says "not set in the environment" instead of presenting that text as a
  value. A locked switch shows its text in place of the switch; a locked
  shared card (language, protection) is shown with its controls disabled.
  A locked key handed back to `Save` counts as unchanged only when it is its
  raw text, byte for byte; anything else — its resolved value included — is
  refused. Accepting the resolved value as "unchanged" would let anyone at
  the page guess a secret and learn from the answer whether the guess was
  right.
- **Validation first:** `Save` checks every value before it writes, so a
  failed save leaves the file as it was; the error stands at the card,
  worded in the viewer's language with the field's label as its subject
  ("Port must be between 1 and 65535."); `Load` holds a hand-edited file
  to the same ranges and names the line. Besides ranges, empty required
  keys and values that do not read, `Save` refuses what the file cannot
  carry: a line break or another control character (a tab is fine), `${`
  (it would be resolved at the next load), and a `#` first or after a
  space or tab (the rest would read as a comment). The done directory may
  not be the source directory, not under another name either — a link to
  it, or another case of its name on a volume that ignores case: an
  uploaded file would land in the source again as "film (2).mkv" and, in
  automatic mode, go out a second time — and posted articles cannot be
  taken back.

**New keys:**

| Key | Values | Missing means |
|---|---|---|
| `Watch.Mode` | `auto`, `manual` | `auto` — an existing installation behaves as before |
| `Web.Password` | argon2id hash as turbine's, empty for none | no password |
| `Web.Language` | as turbine's | the browser decides |
| `Upload.Format` | `1`, `2` — how a single file goes up; a folder is always `2` (Spec §13) | `1` |

The queue order is state, not configuration: `StateDir/queue.json` (§4).

**On the page:** upload server (post host, read host, port, connections,
user and password — or `Server.Access`, locked when it is `${…}` — group);
source; aftercare. **Only in the file**, and the upload card says so in one
sentence: block size, PAR2 share, `Upload.MaxRecoveryMB`, `Upload.From`,
`Upload.Retries`, the scripts, `Api.Bind`, `StateDir`.

**The stored password stays with its server** (as turbine's,
[web-design.md](web-design.md) §6.1): changing the post host, the read host
or the user name with the password field left empty asks for the password
again and writes nothing — the same for **Test connection**. When the login
itself is locked (`Server.Access` or `Server.Pass` written with `${…}`) and
holds a stored password, it cannot be typed again on the page, so the hosts
and the user name change only in the file as well; otherwise whoever reaches
the page could send the login from the environment to a server of their own.
The card then shows those hosts and the user name as text, not as inputs a
save would refuse; an empty host reads "(not set)", and a test without a
host says to set it in the file instead of asking for it.
A locked login without a password has no password to leak and does not
hold the hosts. When `Server.Access` is a literal, the card writes user and
password back to it as `user:pass`; otherwise it writes `Server.User` and
`Server.Pass`. A user name with no password stored and none typed is
refused, with a notice at the card: the page never writes the password back
into the form, so one that was only tested would otherwise be lost without a
word. A user name and a password both empty (a server without login) saves.

**Test connection** dials the post host over TLS, as the service posts —
pmpwrk has no switch for plain connections — and logs in with what the form
holds, without saving it. The answer is quoted as the server gave it, never
the credentials. A server without TLS on that port gets pmpwrk's own
sentence ("The server does not offer TLS on this port.") instead of
turbine's hint at an SSL switch pmpwrk does not have. With script the
result is shown in the card in place, as turbine's
([web-design.md](web-design.md) §4), and a password typed for the test
stays in its field for the save.

**When a change applies** — said as a hint at each field:

| What | Applies |
|---|---|
| server and upload | from the next job; the running one is not interrupted |
| source mode, source directory, settle time | at once — the watcher restarts |
| done directory | at the next move |
| aftercare | from its next round |
| password, language, a new API token | at once |
| `Api.Bind`, `StateDir` (file only) | after a restart |

The daemon reads settings through one snapshot under its lock instead of the
shared `*config.Config` it holds today, so a save and a running job never
see half a configuration.

**First start without a file.** `pmpwrk serve` without `-c` uses
`pmpwrk.conf` in the config directory (`US3_CONFIG_DIR`, else the system's
`us3` folder — the same directory as turbine's). `pmpwrk upload` without
`-c` reads the same file, or after a first start it would find neither the
service's address nor its token. If the file is missing, `serve` writes it
and carries on:

- `MainDir` is the folder `pmpwrk` in the config directory; `InDir`,
  `DoneDir`, `StateDir` as `${MainDir}/in`, `${MainDir}/done`,
  `${MainDir}/state` as in `pmpwrk.conf.example`. The source and done
  folders are created at once (mode 0700), so the first source page has
  somewhere to look;
- today's server defaults, no credentials;
- `Api.Bind = 127.0.0.1:8666`, so a fresh desktop installation is not open
  to the network;
- a random `Api.Token`;
- `Watch.Mode = manual`, because posted articles cannot be taken back and
  nothing should go out on a desktop unasked;
- comments that explain the keys, from the example file.

`MainDir` is editable on the page; the three paths derived from it are locked
by the rule above. Changing it moves the derived `StateDir` at the next
start, and the jobs stay behind in the old one: with an `InDir` written as a
literal path, automatic mode then enqueues every file still in the source
again — stopped, failed, uploaded but not moved — as new jobs with new
tokens, and posts them a second time. It is left that way: it takes a
literal `InDir` beside a derived `StateDir`, which a first start never
writes, and pmpwrk cannot tell a state directory moved on purpose from a
fresh one; whoever moves `MainDir` moves the state folder with it. Jobs
are accepted without credentials but posting fails until the server is
set; the jobs page says "No upload server set up yet" and links to the
card. `-c` names another file as today; a named file that is
missing is still an error, so a typo on a NAS does not create a fresh
configuration next to the real one.

Beside turbine's in the same directory, pmpwrk keeps names of its own: the
instance file is `pmpwrk-instance` (turbine's is `instance`), the probe a
second start asks is `/_pmpwrk` with the header `X-Pmpwrk`
([web-design.md](web-design.md) §2.4).

## 4. Queue, cancel, source

**Persistent queue.** The daemon keeps the order in `d.queue` as today and
writes it atomically to `StateDir/queue.json` on every change — enqueue,
take, move, remove. The file names the job being worked on first, as long
as it is not finished, then the queue: a graceful stop (SIGTERM, Quit, a
reboot) sets the interrupted job back to pending, and it comes first at the
next start just as one that was running at a crash does. `Resume` reads it;
a job that was running when pmpwrk stopped comes first; pending jobs missing
from it (a crash between creating a job and writing the file) are appended
by creation time; ids without a pending job are dropped. A job leaves the
file only once its end is on disk, so a crash never leaves a pending job
the file has forgotten — `Resume` would take it for a fresh one and upload
it.
`Move(id, pos)` moves pending jobs only; the running job is not part of the
list. A job taken from the queue is the current one in the same step, so it
is never missing from both the queue and the running slot, not even for a
moment a page could catch.

**Cancel and remove.** Today both end as `rejected` with an explaining text,
so "turned down by the service" and "stopped by you" differ only in prose.
New status **`stopped`** for both; jobs stored before keep theirs. Progress
stays in the bitmap; **Retry** continues there. Retry is offered for
`failed` and `stopped`, not for `rejected` — a wrong extension stays wrong.
The daemon itself refuses Retry for `done` and `rejected` with a sentence,
and the API answers that with 404 as before. Retry checks and flips the
status in one step and refuses a job that is queued or running, so a double
click queues it once — a second entry would post it after a cancel, and
posted articles cannot be taken back. Remove takes the job out of the queue
at once, saves `stopped`, and only then rewrites `queue.json`; a job that
has started in the meantime it leaves running, since only Cancel stops one
and the page that sent the remove may be stale. The worker
runs only a job whose stored status is still `pending`. A resumed or
retried job's progress starts from what the bitmap already holds, and its
total is known from the start, not only once a new token is made.

**Source, automatic** — as today: a file lands, settles, is enqueued; a file
the service cannot take becomes a `rejected` job.

**Source, manual.** The watcher keeps running and tells growing files from
settled ones, but enqueues nothing and records no rejections. The page lists
every file at the top level, without partial and hidden files (the watcher's
rule), each with a state:

| State | Can be added |
|---|---|
| still being written | no |
| new | yes |
| in the queue · position n / uploading | no |
| stopped / failed | Retry |
| uploaded — its job is done, but the file is still here (no done directory, or the move failed) | no |
| cannot be uploaded: reason (checked directly, e.g. an extension without a code; no job is created) | no |

A folder at the top level is a row like a file, its size the sum of its
files and the number of files beside it; it is added the same way and
becomes one version 2 job (Spec §13). A folder that still holds a partial
file is "still being written", as a file is. The job's page names the
folder with its number of files and says how many entries the upload left
out (links, special files, hidden names).

A file whose link target leaves the source directory is not uploaded and its
row shows the reason: nothing outside the source directory is ever read on
the page's behalf, and posted articles cannot be taken back. The same is
asked again right before a job opens its file. "+" exists in manual mode
only; in automatic mode the watcher enqueues and a second way in would make
a second job.

A finished upload moves to the done directory as today and leaves the list;
one that stays (no done directory, or the move failed) shows "uploaded", so
it is not offered again as new. Files are added one by one ("+") or as a
selection; both go through `Enqueue`.

The mode is the same setting in two places: the source page has two buttons
**Manual | Automatic** that post as a form, the settings page a switch
"Enqueue new files on their own" that saves at once — the shared script
saves switches immediately but not radio buttons.

**Manual → automatic** enqueues every "new" file at once. The page says so
before the switch ("3 new files will be enqueued then"); no confirmation,
in keeping with autosave.

## 5. Copy menu

A finished upload's menu offers:

- **`nzblnk:` link** — built with `internal/shared/nzblnk`, title the source
  file name without its extension (US3 spec §11.1, §11.3); a folder keeps
  its whole name, since a version 2 token carries no extension (§13.1);
- **Token**;
- **Download NZB** — `GET /jobs/{id}/nzb`, written by `internal/shared/nzb`
  with password, group and poster of the job. The sender belongs to the job
  like its group: it is set when the job is enqueued, so a later change of
  `Upload.From` does not make the NZB name someone who did not post it. Jobs
  stored before the sender was kept fall back to `Upload.From`.

Link and token are fetched when clicked (`POST /jobs/{id}/link`, like
turbine's `POST /library/link`), not written into the page: they stay out of
the HTML, the browser's history and screenshots of the page. Neither goes
into a log (US3 spec §11.4).

## 6. Access

- The guard is `webui/auth`'s: cookie `pmpwrk_session`, realm `pmpwrk`;
  public are `/static/`, `/login`, `/logout` and the probe.
- `/api/` and `/metrics` bypass the guard and check only the bearer token,
  as today. Without a password the interface is open to the network, the API
  is not: scripts and `pmpwrk upload` still need the token.
- Without a password the bar shows "No password – reachable by anyone on the
  network", linked to the Protection card. When `Api.Bind` listens on a
  loopback address only (or `localhost`), the notice says this computer
  only. The shared frame learns this through an optional interface on its
  state, so turbine, which does not implement it, keeps its notice as it
  was. At start, `serve` says on the console that the interface is open to
  the network whenever there is no password and the bind is anything but
  loopback — a wildcard, a LAN address, a host name — not only for the
  wildcard.
- **Generate new** writes `Api.Token` to the file and applies at once; the
  card is locked when the token is `${…}`.

## 7. Errors

- A save that fails says why at its card ("Port must be between 1 and
  65535") and writes nothing.
- Retry on a running job, moving a job that is no longer pending, adding a
  file that has meanwhile become a job: a notice at the row, not an error
  page. It works without a script: the form's answer redirects to
  `/?job=<id>&notice=<kind>` or `/source?file=<name>&notice=<kind>`, and the
  page sets the sentence at that row. An action started from the source
  page returns to the source page and the file's row, not to the jobs page.
- The test connection quotes the server's answer, never the credentials.

## 8. Proof

- **`pmpwrk.conf`:** expected output before and after a save — comments,
  alignment, `${…}`, `#` in a password, a missing key, CRLF; `Load` after
  `Save` reads the same values; a hand edit between load and save makes
  `Save` refuse. The foreign reference is `pmpwrk.conf.example`: a round trip
  that changes nothing leaves it byte-identical.
- **Queue:** enqueue, move, remove, restart with and without `queue.json`,
  a crash between creating a job and writing the queue.
- **Source:** both modes with the `watch` test pattern — a growing file, a
  wrong extension in manual mode that must not become a job, the switch to
  automatic enqueuing the new files.
- **Pages:** snapshots as turbine's (`httptest`, fixed host, twice with
  fresh servers): jobs in every state, source in both modes, settings with
  and without locked values, login, quit, English and German.
- **In a browser** (`internal/shared/browsertest`): the cards' autosave,
  reordering by drag and by keyboard, the copy menu putting link and token on
  the clipboard, cancelling a running job against `nntptest`, the live
  progress bar over EventSource.
- **NZB:** the downloaded file equals `pmpwrk nzb` for the same token; by
  hand, SABnzbd accepts it.
- **Layering:** the layering test gains a `cmd` row; `nzblnk` moving out of
  turbine is what lets pmpwrk use it at all.
- **`TestPostScriptGetsTheToken`:** the suspected cause was the test script
  writing with `printf … > file` while the test reads as soon as the file
  exists — empty under load. Measured, the cause was another: under load the
  post-script starts late, and the file did not exist yet when the test's
  2 s wait ended; an empty read was never observed. The fix covers both:
  the script writes to a temporary file and renames it, so a file that
  exists is whole, and the test waits up to 10 s. Then 50 runs under
  `-race` without a failure.
- **Due from sub-project 1:** `auth.New` and `webui.New` check their
  configuration and return an error for a missing field instead of
  panicking; own tests for `Logout` and for `HomeHost` refusing; pmpwrk locks
  the main thread in `init` as `desktop.(*Shell).Run` requires (needed by
  the tray in sub-project 4, harmless before).
- **By hand on the Mac:** first start without a file, set up through the
  page, a small real upload to `alt.binaries.test` with
  `From = probe@example.invalid`, copy the link, open it in turbine, play it
  — the round trip that tests both tools against each other.

The old page (`internal/pumpwerk/api/web`, `app.js`, its fonts and CSS) is
removed, not left beside the new one; catalog entries only it used leave the
catalog. `docs/design-system.md` stays as the record it is.

## 9. Not in this design

Pause and the header strip, time estimates, the tray, the second provider,
the aftercare view and notices, editing block size, PAR2 share and scripts
on the page, uploading files from outside the source directory through the
browser.

## 10. Decided while planning

This design left these open; they were settled while planning and building,
and the sections above follow them.

1. **Where pmpwrk lives.** `pmpwrk.conf` in the config directory both tools
   share, `MainDir` its folder `pmpwrk`, the instance file
   `pmpwrk-instance`, the probe `/_pmpwrk` with `X-Pmpwrk` (§3). One
   directory for both tools, but no name either could take from the other.
2. **`serve` and `upload` without `-c`** read the same file in the config
   directory (§3); otherwise `upload` would find neither address nor token
   after a first start.
3. **The login on the card** goes back where it came from: a literal
   `Server.Access` gets `user:pass`, one written with `${…}` is locked,
   otherwise `Server.User` and `Server.Pass` (§3). The page never moves a
   login from one form into the other behind the user's back.
4. **The password stays with its server,** as turbine's: a changed host or
   user name with an empty password field asks for the password again;
   with a locked login and a stored password, the hosts change only in the
   file (§3). Otherwise the page could send the stored password to a
   server of someone else's choosing.
   A user name saved with no password stored or typed is refused too, so a
   password that was only tested is not lost silently.
5. **Locked secrets never show their value.** `Server.Pass`,
   `Server.Access`, `Api.Token` and `Web.Password` show their raw text only;
   other locked values show raw and resolved, or "not set in the
   environment" (§3). One rule for every locked value, so the page never
   replaces a derivation with a literal.
6. **A locked value is unchanged only as its raw text** (§3). Accepting the
   resolved value too would make the save an oracle for guessing a secret.
7. **The file carries only what it can read back:** control characters
   other than a tab, `${`, and a `#` that would start a comment are refused
   (§3). A tab is let through: like a space it only matters before a `#`,
   and that case is refused as a comment.
8. **The done directory is never the source directory** (§3): an uploaded
   file would reappear in the source and, in automatic mode, go out again —
   and posted articles cannot be taken back.
9. **Refusals are typed** (key and reason) and worded by the page in the
   viewer's language with the field's label as subject (§3, §7), so one
   check serves the console in one language and the page in another.
10. **Hand edits win, in the spec's words:** the card says "pmpwrk.conf was
    changed by hand — restart pmpwrk to use it." (§3). A save right after a
    save is not a hand edit; pmpwrk compares with what it last wrote.
11. **A first start creates the source and done folders** (§3), so the
    first source page shows an empty folder rather than an error.
12. **Test connection uses TLS**, as the service posts, and a server
    without TLS gets pmpwrk's own sentence instead of turbine's SSL-switch
    hint (§3). pmpwrk has no SSL switch; the mock's is dropped.
13. **Poster and reader get the server settings they dial with,** so a
    running job keeps the server it began with even when it has to
    reconnect after a save (§3: the running one is not interrupted).
14. **The job being worked on first after a crash or a stop** (§4):
    `queue.json` names it first until it is finished. Taking it out of the
    file put a job paused by a graceful stop last, because the rule for
    jobs missing from the file appends them.
15. **A job taken from the queue is current at once** (§4), so no page
    and no event ever finds it in neither list.
16. **Retry takes `failed` and `stopped` only;** the daemon refuses `done`
    and `rejected` with a sentence, the API answers 404 as before (§4).
17. **Progress after resuming** starts from the bitmap, with its total set
    (§4); a resumed job used to show "0 of 0".
18. **"Uploaded" in the source list** for a file whose job is done but which
    is still there (§4). The state table assumed the move always happens.
19. **Links and symlinks:** a file whose link target leaves the source
    directory is not uploaded, and the check is repeated right before a job
    opens its file (§4); "+" exists in manual mode only. Nothing outside the
    source directory is read on the page's behalf.
20. **The mode in two places:** a switch "Enqueue new files on their own"
    on the settings page, two buttons *Manual | Automatic* on the source
    page (§4). The shared script saves switches at once, radio buttons not.
21. **The sender belongs to the job,** like its group; the NZB and every
    repost take both from the job, older jobs fall back to `Upload.From`
    (§5).
22. **Notices at the row without a script,** through a redirect that names
    the job or the file; from the source page back to the file's row (§7).
23. **The progress event carries the finished line** in the page's
    language; the script only sets bar and text, so only the server words
    anything (§1).
24. **Times** are shown as `2006-01-02 15:04` in the local zone (UTC in
    tests, so snapshots do not depend on the machine).
25. **"This computer only"** reaches the shared frame through an optional
    interface on its state; turbine does not implement it and stays byte
    for byte as it was (§6). The console warns about an open interface for
    every bind that is not loopback.
26. **Reading a server's answer** (`Classify`, `Explain`) moved from turbine
    to `internal/shared/webui`; both tools test their connection with it
    ([shared-webui-design.md](shared-webui-design.md) §3).
27. **Template files with a shared name are refused** by `webui.Templates`:
    an app file called like a shared one used to replace it silently.
28. **`nntptest` takes posts and can hold them** after a given count, so a
    browser test can cancel a running job and a snapshot can show one,
    without a real server.
29. **The expected outputs of `Save`** stand as literals in the test table,
    where CRLF and a missing final line break are visible, not in files
    under `testdata/` where they are not.
30. **Retry is one step and refuses a queued job; remove saves `stopped`
    before it rewrites `queue.json`; the worker skips a job no longer
    `pending`** (§4). A double retry left the job in the queue twice, and
    the second entry posted it after the user had stopped it.
