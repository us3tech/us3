# A web interface for turbine — design

**2026-09-26.** Agreed section by section; implemented on branch `web-ui`.

**Goal:** Someone who watches — not someone who uploads — runs `turbine`,
opens a page in the browser, pastes a link, enters their news server once,
and sees whether things work. No terminal, no flags, no knowledge of how the
upload side works.

---

## 1. Who it is for

`turbine` users are viewers. Most will never have heard of `pmpwrk`, and the
interface must not need it:

- No terms from the upload side: no *segment*, *generation*, *PAR2*,
  *repost*, and no pointer to `pmpwrk`.
- Status is told in a viewer's words: "Tears of Steel: a short stretch at
  37 % was missing and was skipped." A viewer cannot repair that; only the
  uploader can.
- Setting up the news server reads like a mail client: server, user,
  password, and a "Test connection" button.

The final stage, not built now: a macOS app, a Windows `.exe` and a Linux
binary that start with a double click, show a tray icon (hideable in the
settings), and open the interface when started a second time instead of
running twice. `github.com/gogpu/systray` (MIT, pure Go, no cgo on any
system) is the first candidate; it is young (v0.3.0, August 2026), so a
spike on all three systems comes first. Nothing in this design may stand in
that stage's way.
That stage is designed in [desktop-design.md](desktop-design.md).

---

## 2. Decisions

### 2.1 One service: `turbine serve`

A new command serves the interface, WebDAV and — on Linux, when configured —
the FUSE mount from one process, with one connection pool and one `shelf`.
The account's connection limit then counts once (`fuse-design.md` §2.4).
`turbine dav` and `turbine mount` stay as they are.

- One address: the interface at `/`, WebDAV at `/dav/`. `turbine dav` keeps
  serving at `/`, so existing mounts keep working.
- `turbine` with no arguments starts `serve`. Help is `turbine help`,
  `--help`, `-h` or `-?` (zsh needs `'-?'` quoted; the help says so).
- A second start finds the running instance and opens its interface in the
  browser instead of starting again (§2.4).

### 2.2 Settings in a file, flags only override

Port, mount folder, WebDAV on/off and the interface language live in a
settings file in the configuration directory, editable from the interface;
the news server and its connections stay in the access file, which
`turbine dav` and `turbine mount` read too. Flags override the file for one
run. A double click passes no flags, so nothing may depend on them.

Default port **8765** — clear of Plex, DSM and the usual 8080.

### 2.3 Changing the news server while running

Saving new server settings swaps the pool without restarting WebDAV or the
mount. `shelf` reaches the pool through a switchable indirection; a read in
flight finishes on the pool it started on.

### 2.4 Instance file

On start the service writes its address to a small file in the
configuration directory and removes it on exit. A second start reads it,
checks that `turbine` really answers there, opens the browser and exits.
A stale file (crash) is detected by that check and overwritten. Opening the
browser per system builds on `internal/turbine/handler`.

### 2.5 No protection by default, a password on request

Deliberately different from `turbine dav`, which refuses to listen on the
network without a password (`webdav-design.md` §5.1). The audience runs a
home network, and a mandatory password there is only a hurdle.

Without a password anyone on the network can see the library, add links and
change the news server settings. What is built in regardless, because it
costs nothing:

- The news server password is never shown, not even masked; the field can
  only be overwritten.
- The interface shows titles, never tokens. One exception, on an explicit
  request: `POST /library/link` (same session and cross-origin protection as
  every other POST) answers with one entry's nzblnk link when the viewer
  chooses "nzblnk link" in the copy menu. No page renders a token or a link.
- Playing goes through play tickets, never the password
  ([playback-design.md](playback-design.md) §1.3): `POST /library/play`
  and `GET /library/play.m3u` (session like every other request; the POST
  also has cross-origin protection, the GET relies on the `SameSite=Strict`
  session cookie, and without a password it is open, bounded by the ticket
  cap) hand out an address `/play/<ticket>/<path>`. The
  ticket — 128 random bits, one film, valid 12 hours after its last use,
  gone with a restart or a new password — is the only permission `/play/`
  asks for. No log line carries one.
- Without a password a quiet notice says "No password — reachable by anyone
  on the network", with a button to set one.

A password, once set, protects the interface and WebDAV alike; `/play/` stays open to a valid ticket.

### 2.6 Server-rendered pages, JavaScript only on top

Go templates render the pages; forms post and redirect. A small script keeps
the status page live over Server-Sent Events, adds the library's filter
and copy menu, which are hidden in the markup and simply absent without
script, and plays a film with IINA or in a dialog when this device's choice
says so. The play button itself is a download link to a playlist and works
without script; the settings card "Playback on this device" needs script and
says so without it. Everything else works without JavaScript. No build step, everything embedded with
`go:embed` — as in `pmpwrk`'s interface.

Rejected: a JSON API with a single-page app (about twice the code, state in
the browser) and htmx (a foreign library for three pages).

### 2.7 The look: "Paper" and "Dusk"

Our own design, drawn in plain CSS in `internal/shared/webui/assets/static/ui.css`:
light "Paper" — a warm off-white page, white cards with a hairline border
and no shadow, one blue accent — and, when the system is dark, the dimmed
"Dusk" — soft greys instead of black, which looked harsh and showed
colour-management edges on OLED. The system's colour scheme alone picks
one; there is no switch. The tokens (colours as HSL components, the
radius) and their values live in `ui.css`; the ones that stayed keep their
names (`--background`, `--primary` …), so an app's stylesheet keeps working
when the values change. `--muted` and `--warning` were retired: `--raised`
and `--warning-bg`/`--warning-text` took their places. It no longer follows
shadcn/ui.

Every text reads at 4.5:1 or better against what lies beneath it, in both
schemes; a disabled button is the one exception (a browser test checks
every page).

The font is Manrope (variable, SIL OFL 1.1), embedded as `woff2`;
monospace is the system's (`ui-monospace, SFMono-Regular, Menlo,
monospace`). No external requests. `docs/design-system.md` does not apply
to `turbine`.

The interface speaks English and German through the existing catalog; the
browser's language decides unless the settings fix one.

---

## 3. Layout

```
internal/turbine/web       the interface: handlers, turbine's templates, CSS and script (go:embed)
internal/turbine/status    what the status page shows: connections, throughput, notices
internal/turbine/settings  turbine's settings keys and defaults
internal/turbine/library   + rename and remove entries (Append exists)
internal/turbine/dav       + a constructor that takes an existing shelf
internal/turbine/shelf     + a byte counter, two gap callbacks (web wires them to status)
internal/shared/webui      the shared look, frame, login and quit pages, cards (shared-webui-design.md)
internal/shared/webui/auth the password hash, sessions and the guard
internal/shared/appfile    the settings format, atomic writes, the instance file and its probe
cmd/turbine/web.go         the command (serve.go already holds what dav and mount share)
```

What both tools need lives under `internal/shared` ([shared-webui-design.md](shared-webui-design.md)); the layer rule holds and is a test (`internal/shared/layering`).

---

## 4. The pages

The bar: "turbine" on the left, three tabs — **Library · Status · Settings**
— as pills on a track in the middle, and on the right, without a password,
a short pill **Unprotected** that leads to the protection card; the full
sentence (reachable by anyone on the network, or from this computer only)
is its tooltip. On a narrow window the bar wraps. While a warning stands on
the status page, the Status tab carries a dot (with "There is a warning."
for screen readers). The dot is set when the page loads; it does not
follow the live stream — a page loaded later shows the change.

**Library** (start page)

- The headline asks "What would you like to watch?".
- A large field "Paste a link" with "Add". The title, in a field labelled
  "File as", comes from the link and can be changed before saving; it
  follows each new link until the viewer types one of their own (a title
  the browser restored that matches the link still counts as taken from
  it). A classic NZBLNK link without a US3 token is declined plainly: "This
  is not a US3 link." While a link that looks like a US3 link is in the
  field, the script shows "Link recognised" beside it, announced to screen
  readers; it is a hint only — the server still reads and judges the whole
  link.
- Above the list, "Library" with a summary: the number of titles and their
  total size.
- Entries as rows with title and size, each led by a tile: the first letter
  of the name on one of eight colours, picked by the FNV hash of the name,
  so a title keeps its colour across restarts and machines. Folders (from
  `/` in the title) fold open and show how many entries they hold,
  subfolders included. Per entry: **Rename** and **Remove** (with a
  confirmation), as Lucide icons (ISC) with the words as `aria-label` and
  tooltip.
- A filter above the tree, shown by script only: it matches the folder path
  and title, case-insensitively, hides other entries and folders left empty,
  and opens folders with matches. Without script the page is the plain list.
- A copy menu per entry, also script-only: **Stream link**
  (`<origin>/dav/<path>`, offered only while WebDAV is on, never with
  credentials in the URL) and **nzblnk link** (fetched from
  `POST /library/link` on click, §2.5). It closes after a choice, on Escape
  and on a click outside; the button shows a check mark for 1.5 s, or an
  error state. Writing uses the async clipboard API in a secure context
  (`ClipboardItem` with the promise, so Safari keeps the click's permission
  across the fetch) and a hidden textarea with `execCommand("copy")` over
  plain http on a LAN. Known limit: over plain http on a LAN, Safari and
  iOS may refuse the nzblnk copy, because the textarea fallback runs after
  the fetch and the click's permission is gone by then; the stream link is
  unaffected.
- A play button per entry, first among its buttons: a pill with Lucide
  `play` and the word "Play", offered only while WebDAV is on: a download link to
  `/library/play.m3u`, which the system opens with VLC or another player.
  With IINA or Browser chosen on this device, the script opens IINA or
  plays the film in a dialog instead (playback-design.md §3).
- A version 2 entry is a folder with the size of its stream. Its name opens
  `/library/browse`, a page per folder inside the archive; the library page
  itself never fetches a directory (Spec §13.8). Rename, Remove and the
  nzblnk link belong to the entry alone, not to the files in it. A video
  there gets the play button, every file the stream link; subtitles and
  other files are listed but not played. A directory the news server does
  not deliver is a sentence with 502, not an empty list, and a play address
  inside such an archive answers 502 rather than 404.
- In a viewer's words, naming no product: "Media servers show new titles
  after their next library scan."
- Conflicts in plain words. `library.Append` numbers a taken title, and
  the page says so: "There is already a film under this name; this one is
  now called 'Title (2)' and can be renamed."

**Status**

- Connections in use and free, as a bar; throughput over the last minute.
- The WebDAV address to copy; the mount folder, if active.
- Notices: the last 50 events, e.g. "Tears of Steel: a short stretch at 37 %
  was missing and was skipped." The position is a percentage — turbine does
  not know a film's running time. A gap too long to skip: "Tears of Steel
  cannot be played from 37 % on — the file is incomplete on Usenet."
  Notices live in memory and are gone after a restart; the log keeps them.
- Everything live over Server-Sent Events.

**Settings**

- News server: server, port, SSL, user, password (overwrite only),
  connections. "Test connection" dials and reports success or the server's
  answer in plain words ("User name or password wrong"). With script the
  test posts the card with `Accept: application/json` and gets the result
  alone (`{"answer", "text"}`, or `{"error", "text"}` with 422 for a form
  refused before dialling), shown in the card in place: the page is not
  loaded again, so a password typed but not yet saved stays in its field.
  If no result comes back (a session that has ended answers 401), the card
  says so in a sentence and keeps every field; the form is not posted
  again. Without script the page comes back as before, its password field
  empty.
  Saving swaps the pool while running.
- Shares: interface port (takes effect after a restart, and says so), mount
  folder (Linux only; checked to exist and be empty), WebDAV on/off.
- Playback on this device: Playlist (VLC & others), IINA (macOS only),
  Browser. Kept in the browser's `localStorage` under `turbine.player`,
  not in the settings file; it saves on change.
- Protection: set, change or remove the password.
- Language: from the browser, or fixed here.
- This computer: the tray and the system switches (desktop-design.md §4).

A switch or a choice applies as it changes; what is typed keeps its
button. With script, the WebDAV switch, the switches of "This computer" and
the language take effect at once — their Save buttons are hidden — while
news server, password, port and mount folder still wait for theirs. A
switch posts its card as loaded, so a port typed but not confirmed stays
unsaved; the answer is the settings page as the system now holds it, so a
refused switch springs back and shows why beside the card. A switch counts
as saving its card: the WebDAV switch also retries a standing mount (§6.2),
and the other switches go as the page last showed them, so a change made
outside turbine since then is set back. The language applies when picked
with the pointer, from the keyboard on Enter or on leaving the list. Without
script every card posts with its button, as before.

---

## 5. Status

### 5.1 What is counted

- **Connections:** `pool.Pool` gets `Stats() (size, busy, idle int)`, read
  under the mutex it already has. The pool reports nothing on its own; the
  status page asks.
- **Throughput:** an atomic byte counter around the `SegmentFunc` in
  `shelf.Pooled` — what arrives from the news server, not what goes out to
  the player. "How fast is my server?" is the question a viewer asks when
  playback stutters, and a read served from the cache fetches nothing.
  `status` samples the counter once a second and keeps the last 60 values.
- **Gaps:** `shelf` gets two callbacks of its own, `OnGap(name, segment,
  total)` for a filled gap (fed by the existing, deduplicated `OnFill`) and
  one for a read aborted under Spec §8.1, which today surfaces only as an
  error from `Read`. `shelf` does not import `status`; `web` wires the two
  together. The percentage is `segment/total`; inside a version 2 entry
  both count within the file the notice names, not within the stream.
- **Notices:** a ring of 50, stored as structured events (time, kind,
  title, percentage), not as sentences. They are translated when shown, so
  a German browser does not see English notices recorded before it came.
  The `slog` lines stay as they are, next to it.

### 5.2 How it reaches the browser

One endpoint, `/status/events`, sends **server-rendered HTML fragments**
from the same templates the page is first rendered with; the script only
swaps them in. One place renders, no JSON format beside the templates.
Connections and throughput go out once a second, a new notice at once.
Without JavaScript the page shows the state as of loading.

### 5.3 What it looks like

The headline says how things stand: "Running smoothly." while no warning
stands, "Status" beside one. Below it each standing warning (news server,
mount folder) is a warning box with an icon and a sentence; the one about
the mount folder links to that setting ("Change folder"). The headline
follows a warning live, as part of the `notices` fragment. The dot on the
"Status" tab follows only when a page is next loaded — the bar is not
re-rendered over the stream, and that is intended.

The tiles sit in a grid of columns at least 300 px wide:

- **Throughput** spans the full width: the number of the last second,
  beside it peak and average of the last minute ("Peak 6.0 MB/s · average
  2.1 MB/s"), beneath it **60 bars**, one per second, 160 px high. Their
  scale is the one the curve used (`webui.CurveScale`: 1.15 × the peak, at
  least 1 MB/s, so an idle minute stays flat instead of magnifying noise).
  The older bars are in the soft accent, the newest in full accent; a line
  in monospace marks "60 s ago" and "now". The heights ease to their new
  value; the number counts towards its own.
- **Connections** as busy / size, beneath them one segment per connection
  up to 16, the busy ones in accent. Above 16 the segments grow too thin to
  tell apart, and a single bar takes their place.
- **Loaded since start** in GB.
- **WebDAV address**, when WebDAV is on, as a dark card with the address in
  monospace and a light copy button. Where the library is mounted follows
  below the grid.

The notices are cards of their own under a heading, each with a tag for
its kind — "Gap", "Incomplete", "Server", "Folder" — the sentence, and the
time on the right. Gap and Incomplete take the warning colours.

Bars and segments drop their transitions under `prefers-reduced-motion`.
Without JavaScript the page shows everything as of loading.

---

## 6. Protection, errors, tests

### 6.1 Protection

**Where the password lives.** As an argon2id hash in the settings file, in
the usual encoded form `$argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash>`
(`golang.org/x/crypto/argon2`, already a dependency; the parameters are
RFC 9106's second recommendation). Plain text beside the news server
password would protect nothing more from whoever can read the directory —
but viewers reuse passwords, and a hash keeps the one for their mail
account unreadable.

**Verifying it.** argon2id is slow on purpose and WebDAV clients send the
password with every request. So a verified password is remembered in
memory as its SHA-256 until the password changes or the service stops. A
failed attempt is never remembered: each one costs a full argon2id, which
is the brake on guessing. At most one argon2id runs at a time — each takes
64 MiB, and a burst of wrong attempts must not take the memory.

**The interface:** a login form, then a session cookie — 32 random bytes,
`HttpOnly`, `SameSite=Strict`, `Path=/`. Sessions live in memory: they end
with a restart or a change of password.

**WebDAV:** Basic Auth with the same password; any user name is accepted,
so Plex, Finder or Explorer do not fail on a name nobody knows. `Auth =` in
`access` stays what it is — `turbine dav`'s protection, untouched by
`serve`.

**Play addresses:** `/play/<ticket>/<path>` is the one path `guard` lets
through without a session or Basic Auth besides the public ones: the
ticket is the permission ([playback-design.md](playback-design.md) §1.3).
It answers only `GET` and `HEAD`, only while WebDAV is on, and only for the
ticket's film. A new password forgets every ticket, as it ends every
session. The host check without a password applies to it as to every path.
No log line carries a ticket; any request logging must redact
`/play/<ticket>/`.

**What holds without a password as well**, because it costs nothing:

- A `POST` whose `Origin` or `Sec-Fetch-Site` names another site is
  refused. Without it any web page the viewer opens could add links to the
  library or change the news server behind their back.
- Changing the news server's host requires entering its password again.
  Otherwise whoever reaches the interface could point the stored password
  at a server of their own.
- The password is never shown, tokens are never shown (§2.5).

**Only without a password:** a request is answered only if its `Host`
(without the port) is an IP address, `localhost`, a name without a dot, or
ends in `.local`, `.lan`, `.home.arpa` or `.internal` — not `.fritz.box`,
since `.box` is a public top-level domain.
Anything else gets `421 Misdirected Request` and a sentence saying to open
turbine by the machine's address or to set a password — on every path,
`/dav/` included. The reason is DNS rebinding: a page on another site can
point a name of its own at this machine, and the browser then counts that
page's requests as same-origin, so the `Origin` check above never sees
them. Such a name is always a public one. With a password set, any name is
answered: the password is the protection, and a name of one's own in front
of turbine keeps working. One exception, for the Synology package: with
`US3_TRUST_ANY_NAME=1`, which only the package's start script sets, every
name is answered without a password as well. Owners open DSM by a domain
of their own, and nothing secret can carry the tile past this check: DSM
serves a package's `ui/config` to anyone on the LAN without a login. The
owner trusts the home network and keeps the password optional; DNS
rebinding stays possible until one is set, and the package must not be
exposed to the internet
([synology-package-design.md](synology-package-design.md) §5.2). pmpwrk
has no such option.

### 6.2 Errors

**Library file.**

- Rename and remove change only their line; comments and lines written by
  hand stay. The file is written to a temporary file and moved over the old
  one, so there is never half a file. Right before the move the original is
  checked for a change since it was read — `turbine open` may have appended
  a link from the browser meanwhile — and if it changed, the step starts
  over. A small window remains; it is not worth a lock.
- A file that cannot be written (permissions, full disk): the page says so
  above the form in plain words — "The library could not be saved: no
  permission to write." — and the pasted link stays in the field.

**News server refuses.** One translation of server answers into viewer
sentences, shared by "Test connection" and the status page:

| Answer | Sentence |
|---|---|
| `481`, `482` | User name or password wrong. |
| `502` with "auth" in the text (a real provider: "Authentication Failed" on a wrong login) | User name or password wrong. |
| `502` otherwise, or "connections" in the text | The server does not allow that many connections — set fewer. |
| dial error | The server cannot be reached. |
| no NNTP greeting: not a status line, a greeting other than `200`/`201` (bar the rows above), or a reply that does not parse | This does not look like a news server. |

The server's own text is quoted only for an answer after a valid greeting
(the login). Anything else could be the banner of another service in the
network, and "Test connection" would read it out.

In service this becomes a **standing notice** at the top of the status
page, not only an entry in the ring. It goes once a connection succeeds
again.

**Mount folder.** Missing at start or failing to mount: the service runs
on with interface and WebDAV, and the status page carries the standing
notice "Mount folder /… is not available." It is tried again when the
settings are saved, not in the background. A folder that vanishes in
service (an ejected volume) ends the same way once FUSE returns.

**Port taken.** If `turbine` answers there, the second start opens its
interface and exits (§2.4). If something else answers, the service exits
with a clear message in the log and on stderr. After a double click nobody
sees that; the tray stage will show a dialog (desktop-design.md §3.4). Until then this is accepted
rather than falling back to another port silently — that would break the
WebDAV address Plex has stored.

### 6.3 Tests

Unit tests for the ring, the sampling, the library rewrite racing an
append, argon2id and the cache of verified passwords, the answer
translation and the handlers over `httptest`. Every new message gets its
catalog entry at once.

Foreign references, each skipping cleanly when absent and not running
under `-short`:

| What | Reference |
|---|---|
| forms, login, cookie rules, SSE fragments arriving, the bars and the headline following the stream, the play dialog and the playback choice | a real Chromium browser over the DevTools protocol |
| Basic Auth on `/dav/` (right, wrong, missing), the SSE wire format | `curl`, `curl -N` |
| Finder with our Basic Auth | `mount_webdav` — documented skip: it takes no password without a real terminal, so a script cannot drive it (`TestFinderMountsTheLibraryWithThePassword`) |
| the encoded hash | the `argon2` command line tool, if installed |
| the answer translation | the real news server, with an **invented** user name — expects `481`/`482` without risking a lockout of a real account |

**The browser driver** is a small DevTools client of our own in test code,
modelled on a driver from another project of the author's: connect over a
WebSocket, `evaluate`, `click` as a user gesture, wait for an expression
instead of fixed sleeps, a screenshot into the system's temp directory on
failure — `t.TempDir()` is gone by the time anyone reads the failure. The
WebSocket comes from `golang.org/x/net/websocket` — `x/net` is already in
`go.mod` for WebDAV, so nothing new is added. The test starts the browser
itself: `US3_BROWSER`, else Chrome, Chromium or Brave in their usual
places, else the Playwright cache; `--headless=new
--remote-debugging-port=0 --user-data-dir=<t.TempDir()>`, and the port read
from `DevToolsActivePort`. Rejected: `chromedp` (a new dependency for a
few calls), `safaridriver` (macOS only, needs sudo once), Playwright (a
Node stack in a Go project).

---

## 7. Order of implementation

Each step leaves `turbine dav` and `turbine mount` working and the tree
green.

1. **Counting:** `pool.Stats`, the byte counter and the two gap callbacks
   in `shelf`, the switchable pool indirection (§2.3).
2. **Library:** rename and remove with the rewrite of §6.2.
3. **Settings:** the settings file, the argon2id hash with its cache, the
   instance file (§2.4).
4. **The skeleton:** `web` with templates, CSS and font; `turbine serve`
   and `turbine` without arguments; WebDAV under `/dav/` over the shared
   shelf; the mount on Linux. The DevTools driver comes with it, so every
   later page is checked in a browser from its first day.
5. **Library page.**
6. **Status:** `status`, the SSE stream, the tiles and the curve.
7. **Settings page:** news server with "Test connection" and the answer
   translation, shares, language.
8. **Protection:** login, session, Basic Auth, the `POST` check.
9. **The remaining references:** `curl`, `mount_webdav` with a password,
   the news server with an invented user.
