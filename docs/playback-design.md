# Playing a film from the library — design

**2026-10-03.** Agreed section by section. Built on branch `playback`. Builds on
[web-design.md](web-design.md) (the library page §4, protection §2.5 and
§6.1) and on the library's copy menu, which already builds the stream
address `/dav/<path>`.

**Goal:** A play button next to every film in the library. Pressing it
plays the film **on the device that shows the web interface** — the Mac
whose browser has turbine on the Synology open, a Windows laptop in the
LAN — not on the machine turbine runs on. turbine on a NAS cannot start a
player on the viewer's device; everything is set off from the browser.

## 1. Decisions

### 1.1 Three ways to play, chosen per device

The libraries are mostly MKV (HEVC or H.264, AC3/DTS audio). Browsers play
little of that — Safari no MKV at all, Chrome some MKV with H.264, rarely
AC3/DTS — so an external player is the normal case:

| Way | What a press does | Where it works |
|---|---|---|
| **Playlist** (default) | downloads `<title>.m3u` holding the play address; the system opens it with its default player | everywhere: VLC on Windows and macOS, IINA, mpv, MPC-HC |
| **IINA** | opens `iina://weblink?url=<play address>` | macOS with IINA installed; offered only when the browser reports macOS |
| **Browser** | plays the play address in a `<dialog>` with `<video controls autoplay>` | the browser's own formats (MP4/H.264/AAC, WebM) |

Desktop VLC registers no `vlc:` scheme (checked in its `Info.plist` on
macOS; Windows registers none either), so VLC is reached through the
playlist. IINA's `iina://weblink` is documented and registered in its
`Info.plist`.

The choice belongs to the viewing device, not to turbine: it is kept in
the browser's `localStorage` (key `turbine.player`), not in the settings
file. A Mac can stand on IINA while a Windows laptop stands on Playlist.

### 1.2 Where the choice is made

The settings page gets a card **"Playback on this device"** with three
radio buttons — Playlist (VLC & others), IINA (shown on macOS only),
Browser — and the line "Applies only to this browser on this device." It
saves on change, without a form post; there is nothing on the server to
save. Without JavaScript the card shows only the sentence that the choice
needs script, and play works as Playlist. Its radio buttons are hidden in the markup; the sentence
stands in a `<noscript>`. The card sits after Shares and is there with
WebDAV off too, since the choice is the device's, not the service's. A note under IINA says it must
be installed: a browser cannot tell whether a scheme has a handler, and a
press without IINA does nothing.

The library shows a single play button per film (Lucide `play`, label in
`aria-label`/`title`), first among the entry's buttons.

### 1.3 Play tickets instead of the password

`/dav/` asks for HTTP Basic auth once a password is set (web-design.md
§6.1). That breaks every way to play: VLC asks for user and password for
each film, IINA/mpv do not ask and fail, `<video>` sends no credentials
because the interface signs in with a cookie. The password must never go
into an address either.

So playing goes through a **play address with a ticket**:

    http://<host>/play/<ticket>/<path, each segment URL-encoded>

- **The ticket** is 128 random bits (base64url), held in memory with the
  library path it was issued for and its expiry.
- **It is valid for one film only** — a request whose path differs from
  the ticket's is refused — and **for 12 hours after its last use**, so a
  film with pauses keeps playing. A restart of turbine forgets all
  tickets.
- **A new password** — set, changed or removed — **forgets all tickets
  too**, as it ends all sessions: a ticket handed out while the interface
  was open must not outlive the password set to close it. **At most 1024
  tickets** are kept; a new one pushes out the least recently used, since
  without a password anyone on the network can ask for them.
- **`/play/` needs no password and no session**: the ticket is the
  permission. It is the one exception in `guard` besides the public paths
  (web-design.md §6.1). `GET /play/{ticket}` without a path is a second
  route that answers 404, so the mux does not redirect `/play/<id>` to
  `/play/<id>/`.
- **It serves the file as `/dav/` does** — the same shelf lookup, `GET`
  and `HEAD`, range requests for seeking — but nothing else: no listing,
  no `PROPFIND`, no writes.
- **One way for all three players**, also without a password: one path,
  tested once, instead of `/dav/` here and tickets there.
- **The host is the request's `Host`**, so the address is the one the
  viewer reached turbine under (`synology.local:8765`, an IP, `localhost`). The scheme is `http`, or `https` when the request reached
  turbine over TLS itself.

A ticket is bound to no device: whoever gets the address within its
lifetime can stream that one film. That is the price of a playlist file in
a downloads folder or a URL handed to IINA; it is limited to one film and
expires.

### 1.4 Play needs WebDAV

Tickets read from the same file source as `/dav/`, and serving films over
HTTP is what the WebDAV switch stands for. With WebDAV off there is no
play button and `/play/` answers 404, as the copy menu has no stream link
then.

## 2. Endpoints

| Endpoint | Protection | Answer |
|---|---|---|
| `POST /library/play` (form `path`) | like every POST: session when a password is set, cross-origin protection | `text/plain`: the play address with a fresh ticket; 404 for an unknown path or a folder or with WebDAV off; `Cache-Control: no-store` |
| `GET /library/play.m3u?path=…` | like the library page: session when a password is set (a GET, so the download link works without script) | `audio/x-mpegurl`, `Content-Disposition: attachment; filename="<title>.m3u"`, body `#EXTM3U`, `#EXTINF:-1,<title>`, the play address with a fresh ticket; 404 as above |
| `GET`/`HEAD /play/<ticket>/<path>` (and `GET /play/<ticket>`, always 404) | the ticket | the file with ranges; 404 for an unknown or expired ticket, a path other than the ticket's, or WebDAV off |

The filename in `Content-Disposition` is the entry's title (last path
segment, without extension) with both `filename` and `filename*` (RFC
6266) so umlauts survive. The `#EXTINF` title is the same; line breaks are
impossible in a title (library.Link.Path cleans every level through
`safeRune`).

## 3. The browser side

- **Playlist:** the play button is a plain link to
  `/library/play.m3u?path=…` without `download`: the server's attachment
  header makes it a download. It works without script.
- **IINA:** script posts to `/library/play`, then sets
  `location.href = "iina://weblink?url=" + encodeURIComponent(address)`.
  On a failed post the button shows the error state the copy menu uses.
- **Browser:** script posts to `/library/play` and opens a `<dialog>` with
  `<video controls autoplay src=address>` and a close button. On the
  video's `error` event the dialog replaces the video with "This browser
  cannot play this file. Choose ‘Playlist’ in the settings to play it with
  VLC." Closing the dialog pauses the video and drops its `src`, so the
  stream stops; the Close button and the dialog's close event (Escape) both do it.
- Script reads `turbine.player` from `localStorage` in a `try` (private
  windows throw); a missing, unknown or unreadable value means Playlist,
  and IINA on a non-Mac means Playlist too.

## 4. Logging

No log line carries a ticket, as none carries a token
(spec/US3-SPEC.en.md §9, item 5): a ticket is a capability like a token.
The `/play/` handler logs failures with the library path only, never
`r.URL.Path`. Any request logging that exists or comes later must redact
`/play/<ticket>/`.

## 5. Tests

- **Tickets:** a fresh ticket serves its film; an expired one (injected
  clock) and an unknown one get 404; a ticket for film A asking for film B
  gets 404; use extends the lifetime; WebDAV off → 404.
- **`/play/`:** ranges work (`Range: bytes=…` → 206 with the right bytes);
  `HEAD` works; `PROPFIND`/`PUT` are refused; no password needed while one
  is set.
- **`/library/play` and `.m3u`:** need the session when a password is set;
  cross-origin POST refused; the `.m3u` body and `Content-Disposition`
  (umlaut title); the address uses the request's host; folders and
  unknown paths → 404.
- **Logging:** a play request leaves no ticket in the log.
- **Pages:** the play button is present only with WebDAV on, is a download
  link to the `.m3u` in the markup, carries an `aria-label`; the settings
  card is present, its controls hidden without script and the sentence in a
  `<noscript>`.
- **Real browser** (the package's CDP harness): the settings card stores
  `turbine.player`; with Browser chosen, play opens the dialog and a small
  MP4 starts playing; an unplayable file shows the sentence; closing stops
  the stream.
- **By hand:** Playlist with VLC on macOS with a password set (no prompt);
  IINA on the Mac; Playlist with VLC on Windows (alpha).

## 6. Not in this design

Transcoding, subtitles beyond what the player finds itself, a resume
position, casting to a TV, players other than IINA by scheme (added when
one registers a usable scheme), a `vlc:` handler of our own. Honouring `X-Forwarded-Proto`/`-Host` from a
TLS reverse proxy in front of turbine: behind one, the play address would
name `http` and the proxy's upstream host only if the proxy rewrites
`Host`.

## 7. Known risks for the check by hand

- `.m3u` with umlauts in `#EXTINF` may show wrongly in some Windows
  players (MPC-HC).
- Safari may block or ask about `iina://` after the asynchronous POST.
