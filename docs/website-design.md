# us3.tech, the project website — design

**2026-11-15.** Agreed in conversation, section by section, with clickable
mockups on a design canvas. Their sources (`start.html`, `pmpwrk.html`,
`spec.html`, `help.html`, `changes.html`) are not part of this repository; they hold the agreed **German copy
word for word** and the look. Where this document quotes copy in short, the
mockup is the full text. They are canvas files, not site templates: images
point at `/_blob/…` uploads, which map to the files of §5.4, and placeholders
like `[DATUM]` or `[org]` stand for §9's data and §10's config. Where a mockup
and this document disagree, this document binds.

**Goal:** US3 becomes a public open-source project, and `us3.tech` is its
home. Three kinds of visitor land there and each finds their way in one
look: someone who wants to **watch** downloads turbine; someone who wants to
**upload** learns what pmpwrk does; someone who wants to **implement** the
format reads the specification.

**Why now:** the owner wants to publish US3 under AGPL. A repository alone
reaches developers; the viewers who get a link and only want turbine need a
page that speaks to them, and the format needs a stable address others can
cite.

---

## 1. Who it is for

Everyone from the young tech nerd to the retired one. The page assumes some
technical curiosity on purpose: a visitor enters a news server account and
lets an unsigned app start. It does not try to reach someone who has never
heard of either. It does not need a computer-science degree either — turbine
was built to be simple, and the page says so plainly.

The end user of turbine does not care how it works. They heard "go to
us3.tech, get turbine", they pick their system, they download. Copy for them
names what they do (install, enter account, click a link, watch), never how
the system does it (tokens, segments, articles, range requests).

## 2. Goals, non-goals, anti-goals

**Goals**

1. A start page that explains US3 in three sentences and opens three doors:
   turbine (first and widest), pmpwrk, the specification.
2. Downloads per platform, with the right package preselected and the
   alternatives one click away.
3. The full specification in German and English under a fixed, versioned
   address, generated from `spec/*.md` so it can never differ from the
   repository.
4. Every page in German and English.
5. Release facts (version, date, file names, sizes) come from the release
   itself, not from hand edits.

**Non-goals**

- No user accounts, no forms, no comments, no search.
- No blog. "What's new" is a changelog, nothing more.
- No hosting of the binaries on the site; they stay release assets.
- No imprint and no privacy page: US3 is a private project, the owner's
  decision. Footers of the mockups that still link them do not bind.

**Anti-goals** — the site fails even if it works when:

- **It reads like a piracy tool.** US3 is dual-use, like BitTorrent. Nothing
  may suggest films from studios: no film titles, no scene release names,
  no posters, no "free", no indexer or search, no "movies" where "videos"
  will do. Examples are the visitor's own material — a drone flight, a
  wedding, a graduation short film. The aim (private archives of hobby
  filmmakers, drone pilots) is carried by the examples, never stated as a
  claim. One sober sentence says what US3 is not (§6.6).
- **It advertises someone.** No product or provider names the project is
  not paid for: no Plex, Infuse, VLC, no Usenet provider. "Media server",
  "player", "Usenet provider" instead. Platform names and logos of the
  systems turbine runs on (Windows, macOS, Synology) are the exception —
  they name where the download goes.
- **It looks generated.** No gradient washes, glass, glow, emoji, icons in
  coloured circles, superlatives, or invented numbers.
- **It tracks.** No analytics, no cookies, no third-party requests at all —
  fonts included (§5.2).

## 3. Approaches

| | Hugo (chosen) | Own Go generator | Astro / Eleventy |
|---|---|---|---|
| Templates | Go `html/template` plus Hugo functions | Go `html/template` | JSX / Nunjucks |
| Two languages, linked pages, `hreflang` | built in | to write | plugins |
| Spec headings, anchors, TOC | built in, render hooks | to write | plugins |
| Sitemap, RSS for the changelog, minify, fingerprinting | built in | to write | built in |
| New toolchain | one binary, pinned | none | Node and npm |
| Contributors know it | widely | nobody | widely |

The own generator was first preferred for "no new tool". It lost because
Hugo's templates are the same Go templates, the spec files already carry
Hugo's language suffix (`US3-SPEC.md`, `US3-SPEC.en.md`), and the features a
hand-written generator would grow (i18n, anchors, TOC, sitemap) are several
hundred lines nobody else would know. Node is ruled out: it would bring an
npm tree into a pure Go repository.

## 4. Structure and addresses

The site lives in the US3 repository under `site/`, next to the code and the
spec it publishes. English is the default language at the root, German under
`/de/` — an international open-source project is found in English first.
*(Builder's call made here, not discussed: if the owner prefers German at
the root, only `defaultContentLanguage` and the copy of the switcher
change.)*

| Page | English | German |
|---|---|---|
| Start | `/` | `/de/` |
| pmpwrk explained | `/pmpwrk/` | `/de/pmpwrk/` |
| Installing turbine | `/help/` | `/de/hilfe/` |
| What's new | `/changes/` | `/de/neu/` |
| Specification | `/spec/` | `/de/spec/` |
| Specification as Markdown | `/spec/index.md` | `/de/spec/index.md` |
| Make an NZB (§6.6) | `/nzb/` | `/de/nzb/` |

The specification has no version in its address: one document describes
every format version side by side (version 2, the folder, is section 13 and
leaves version 1 untouched), so a `/spec/v2/` would announce a replacement
that does not exist. Its first address, `/spec/v1/`, stays as a redirect;
the alias template (`layouts/alias.html`) carries the fragment over, since
a meta refresh alone drops it and old links point at sections. Every page links its counterpart in the other language;
the switcher in the header goes there, not to the start page.

Header on every page: the US3 mark (fingerprint S) and the US3 wordmark as
SVG — both cut from the owner's logo, no typeset text — then *Watch*,
*Upload*, *Specification* (German: *Anschauen*, *Hochladen*,
*Spezifikation*), then the language switch. No source-code link in the menu;
the footer carries it. The header has a plain background, never the
pattern.

Footer on every page: "US3 is open source under AGPL-3.0; the specification
under CC BY 4.0. Source on GitHub.", and a link to *Make an NZB* (§6.6).

## 5. Look

### 5.1 Colours

Dark only. One accent, a calm blue taken from the logo's blue; the logo's
other colours appear only in the logo and in the small row of coloured
dashes above "How US3 works".

| Token | Value | Use |
|---|---|---|
| `--bg` | `#0e0f12` | page |
| `--bg-band` | `#121418` | alternating sections |
| `--surface` | `#16181d` | tiles, panels |
| `--panel` | `#111317` | download panel inside a tile |
| `--line` | `#23262d` / `#2c3038` | rules / borders |
| `--text` | `#eceef1` | |
| `--text-2` | `#c4c9d1` | body copy |
| `--text-3` | `#a3a9b3` | labels, notes |
| `--accent` | `#35a9dc` | primary buttons, active tab; text on it `#0b1620` |
| `--accent-text` | `#7fcdef` / links `#8fd3f4` | eyebrows, links |

### 5.2 Type

Montserrat (headings, 600–800), IBM Plex Sans (body), IBM Plex Mono (file
names, code, eyebrows). All SIL OFL. **Self-hosted** as WOFF2 under
`site/static/fonts/` — loading them from Google's servers sends every
visitor's IP to Google, which German courts have held to need consent. The
mockups use the Google URL only for convenience.

Section headings are a step lighter than the hero (700, "Built to last" 600).

### 5.3 The honeycomb

Embossed hexagonal plates behind the hero and the three tiles, fading out
downwards, and once more, fully faded, behind "Built to last". A 69.28 ×
120 px SVG tile: per plate a top-to-bottom gloss of 1.2 % white, a top-left
highlight edge of 3 % white, a bottom-right shadow edge of 55 % black. It
should be visible on a good monitor and gone on a poor one. Not behind the
header.

### 5.4 Assets

All in `site/assets/brand/`, outlines only, no embedded fonts:

| File | Source |
|---|---|
| `us3-mark.svg` | the fingerprint S, cut from `gfx/US3-logo_for_dark_bg_1000px.svg` (`#Fingerprint`, viewBox 0 0 400 556) |
| `us3-wordmark.svg` | the `#US3-Logo` path of the same file, fill `#eceef1`, viewBox 491 8 337 135 |
| `us3-logo.svg` | the whole logo without its black `#Background` rect |
| `turbine.svg` | the app wheel's seven blades in the colours of the S, grey ring, black tile like `pmpwrk.svg`; the glossy NAS icon stays `build/desktop/turbine/nas.svg` |
| `turbine-wordmark-tm.svg` | `build/desktop/turbine/wordmark-tm-white.svg` |
| `pmpwrk.svg` | `gfx/pmpwrk-icon.svg` |
| `honeycomb.svg` | §5.3 |
| platform glyphs | inline SVG: Windows as four squares (drawn, Microsoft's logo is not in Simple Icons), Apple and the Synology wordmark from Simple Icons (CC0) |

The derived logo files are generated once and committed; the original stays
the source.

## 6. Pages

Copy below is the German as agreed; the English is a translation of it, not
a rewrite.

### 6.1 Start

1. **Hero.** Eyebrow "Offenes Format · Open Source". Heading "Videos im
   Usenet ablegen. Verschlüsselt. Abspielbar ab der ersten Sekunde." Body
   "US3 ist ein offenes Format. Eine Datei wird zu einem AES-256-ZIP und
   liegt verteilt auf vielen Artikeln im Usenet. Ein einziges Token sagt, wo
   sie liegen und wie sie aufgehen." Buttons "turbine laden" (to the turbine
   tile) and "Spezifikation lesen". The large mark on the right.
2. **turbine tile**, full width. Left: eyebrow "01 · Anschauen" flush with
   the icon below it; icon and turbine™ wordmark side by side, vertically
   centred; "Installieren, Usenet-Zugang eintragen, fertig. Danach genügt
   ein Klick auf einen Link, und das Video läuft, im Browser oder in deinem
   Mediaserver."; version · "Was ist neu" · "Hilfe zur Einrichtung". Right:
   the download block (§7).
3. **pmpwrk** and **Specification** tiles side by side, same head layout
   ("02 · Hochladen", "03 · Format"; the spec tile's icon is the mark). pmpwrk:
   "Zum vollautomatischen Hochladen eigener Videos. …"; spec:
   "Token, Schlüsselableitung, Message-IDs, ZIP- und 7z-Aufbau, PAR2. …" with
   the address `us3.tech/spec` as the link.
4. **How US3 works**, four steps with coloured top rules: Ein Token ·
   Verschlüsselt, im Fluss · Mit Reserve · Sofort abspielen. No example file
   line.
5. **Built to last**, on the faded pattern: the full logo, the heading, three
   paragraphs (retention plus repair; "Und falls die US3-Werkzeuge mal nicht
   zur Hand sind: Alle Artikel der Reihe nach ergeben ein gewöhnliches
   verschlüsseltes ZIP. 7-Zip und das Passwort genügen."; the open format),
   and the line "AES-256 (WinZip AE-2) · PAR2 · yEnc · NNTP · WebDAV". No code
   block.
6. **What you bring / What US3 is not.** The latter: "Kein Katalog und keine
   Suche. US3 legt ab und spielt ab, was du selbst hochlädst oder bekommst.
   Wer welche Inhalte posten darf, regeln Urheberrecht und die Bedingungen
   deines Anbieters."

### 6.2 pmpwrk

Hero with icon and name, the line "Ordner füllen, den Rest erledigt pmpwrk.
Auch Monate später noch.", downloads for Windows and macOS, and beside it a
still picture of the aftercare list (traffic lights, own-video file names).
Then "Der Weg eines Videos" in four rows (Ablegen, Hochladen, Weitergeben,
Pflegen), four feature tiles (second provider, runs in the background,
scripts, headless with REST and Prometheus), and the note that posted
articles cannot be taken back, which is why pmpwrk starts in manual mode and
keeps the source.

### 6.3 Specification

1. Hero: "Ein Token. Daraus folgt alles andere.", the abstract, and beside
   it version, state, revision, "Als Markdown", the other language, the
   repository history of the file.
2. The path §1 → §8 as five linked boxes, and three properties: stateless,
   unlinkable, backwards compatible.
3. The full text: table of contents left (collapses above the text on a
   phone, never sticky), the rendered spec right, at most 760 px wide.

The body is `spec/US3-SPEC.md` and `spec/US3-SPEC.en.md` **byte for byte**;
the page adds front matter (through the cascade in `hugo.toml`) and chrome,
never edits text. The status line ("Formatversionen 1 und 2 — Entwurf,
Stand …") is read from the file, so the page says
"draft" until the file does not.

All sections are shown; the "§1 → §8" boxes are only the overview.
The `#` title line becomes the page title and gets no anchor.

In the rendered page the section number moves out of the heading text into
the "§7.1" link beside it (as in the mockup); `/spec/index.md` keeps the
file verbatim.

While the file says "Entwurf" / "Draft", `/spec/` follows `main`: the
page shows the file's "Stand" date and the short hash of the last commit
that touched the file, linked to its history, so a citation can name the
exact text. When the owner marks it final, the text of that day gets a
dated snapshot under its own address, and `/spec/` goes on following
`main`; a dated address cannot be mistaken for a format version.

**Anchors follow section numbers**, not wording: `## 7. PAR2-Redundanz` gets
`id="s7"`, `### 7.1 Blockgeometrie` gets `id="s7.1"`, the same in both
languages, so `…/spec/#s7.1` survives a rewording and works across the
switch. Each heading shows a `§` link to itself. Spec cross-references
("Abschnitt 9.1", "section 9.1") stay as plain text; linking them is
left for later.

### 6.4 Installing turbine

Tabs Windows, macOS, Synology, preselected by the visitor's system where a
script can tell (§8), four numbered steps each, with the platform's
first-start hurdle (SmartScreen "Weitere Informationen › Trotzdem
ausführen", macOS "Datenschutz & Sicherheit › Dennoch öffnen", DSM's
third-party warning) shown and explained. Aside: "No Usenet account yet?"
without naming a provider, and where to ask (GitHub issues).

### 6.5 What's new

Newest first, filter chips All · turbine · pmpwrk · Specification. One
entry per release of a tool and per revision of the spec. A dashed
"coming soon" block at the top lists what is in the works. RSS feed per
language.

**Source:** hand-written content in the site, one Markdown file per entry and
language (`content/changes/2026-12-01-turbine-0.1.0.md` and `.de.md`), front
matter `date`, `product` (`turbine` | `pmpwrk` | `spec`), `version`, `title`.
Writing the entry is part of making a release; the release run does not
generate prose. The "coming soon" block is a short list in
`data/upcoming.yaml` with German and English per item, edited by hand and
emptied as things ship.

### 6.6 Make an NZB

A tool for someone who has a token but no turbine: paste a token or an
nzblnk link, get the NZB that `pmpwrk nzb` would write, for SABnzbd or
NZBGet. Not in the header (it is a side door, and a fourth tab does not
fit a phone); the header marks *Specification* while it is open. Linked
from the footer, the turbine page and the spec's meta column.

- **Everything happens in the browser.** The token is the key; it never
  leaves the page. The page carries a Content-Security-Policy meta tag
  with `connect-src 'none'`, so the browser itself refuses every fetch
  — the promise in the green box is enforced, not only stated.
- **Same bytes as pmpwrk.** `assets/js/nzb.js` ports `token.ParseToken`,
  the derivations of Spec §2/§3, `par2.NewGeometry`/`PostedLayout` and
  `nzb.Write`, down to encoding/xml's escaping and its empty `<head>`.
  `site/nzb_test.go` runs it under node against `internal/shared/nzb`
  for edge sizes, M > 1, recovery 0 to 100 and hostile newsgroup names,
  checks that every token the Go parser refuses is refused, and drives
  the built page in Chrome.
- One panel: input on top, newsgroup, NZB name and the password checkbox
  in a row beneath, the result under a rule once something is pasted.
  The file name is the last title level with spaces as `_`; the poster
  is pmpwrk's default. No sample tokens on the page: a sample would be
  downloaded and found broken.
- Without JavaScript a `<noscript>` line says the page needs it.

## 7. Downloads

| Platform | Primary (accent cards) | Secondary | Notes |
|---|---|---|---|
| Windows | MSI for x64 and for ARM64, side by side | ZIP x64, ZIP ARM64 ("turbine.exe ohne Installation, zum Beispiel für den USB-Stick") | |
| macOS | DMG, Apple Silicon only | Homebrew: `brew trust --tap us3tech/tap && brew install --cask us3tech/tap/turbine` with a copy button, "Updates dann mit brew upgrade" | no Intel build |
| Linux | `.deb` and `.rpm`, each for amd64 and arm64, side by side | `.tar.gz` per architecture ("Ohne Paket: .tar.gz zum Entpacken"), then the Docker line: `docker pull ghcr.io/us3tech/<tool>:<tag>` with a copy button | tag `beta` for versions containing `-`, else `latest`; the panel needs a Linux file in the release, the Docker line shows only with it |
| Synology | one `noarch` SPK ("Intel/AMD und ARM (64 Bit)") | the package source `https://us3.tech/dsm/` with a copy button, "In DSM unter Paket-Zentrum › Einstellungen › Paketquellen eintragen, dann kommen Updates von selbst." | "Ab DSM 7.0"; no processor hint, the package runs on both (docs/synology-package-design.md §5.1, §5.4) |

The platform buttons carry the platform's glyph (Linux: the Tux mark of Simple Icons, CC0) and name (Synology:
its wordmark alone). A click opens that platform's panel inside the tile,
a second click closes it; no pop-up. Each card shows the file name and a
download arrow. Every panel ends with "Hilfe beim Installieren? So geht's
weiter." linking the matching tab of §6.4.

pmpwrk's page offers Windows, macOS and Linux the same way. A version containing
`-` carries a "Beta" label next to the version number, in both languages.

**A card exists only if its file is in the release** (§9). Today's release
builds six ZIPs; MSI, DMG, the tap, Windows ARM64 MSI and the SPKs are
separate projects. Until they exist their cards do not render, and the
"coming soon" block of §6.5 says what is planned. The page never links a
file that is not there. The rules, per platform:

- **Primary cards** are the preferred kind that exists: Windows MSI, else
  ZIP; macOS DMG, else ZIP; Synology SPK. If the preferred kind is missing,
  the next one moves up into the accent cards and the secondary row
  disappears.
- **macOS shows arm64 only.** The owner dropped Intel Macs; `make release`
  stops building `macos-amd64` as part of this work, and the site ignores
  such a file if one turns up.
- **A platform with no file has no button.** The help page keeps every
  tab regardless; Synology's four steps name the package source and the
  manual install.
- **No release at all** (before the first one, or the data missing): the
  turbine tile and the pmpwrk page show a centred "coming soon" card
  ("Demnächst hier verfügbar" under the top row of the S mark whose dots
  fill one after another, no link to GitHub) instead of the download block. The build does not fail.

`sha256` is carried, not displayed, except on the help page under "Check the
download" (`shasum -a 256` / `Get-FileHash`), one line per file.

## 8. Script

The site works without JavaScript. With it, three small enhancements, plain
JS, no framework, one file:

1. The platform panels of §7 and the tabs of §6.4 (without JS: all panels
   open one under another, no buttons).
2. Preselecting the visitor's platform from `navigator.userAgentData` or
   the user agent; if unsure, nothing is preselected.
3. The copy button of the brew line.

The changelog filter is the fourth; without JS all entries show. The NZB
page (§6.6) is the one page that needs JavaScript; its code sits in
`assets/js/nzb.js` and is bundled into the same file.

## 9. Release data

The release run (`build/release`) writes one `release.json` per release and
attaches it to the GitHub release, next to the packages. turbine and pmpwrk
share one version and one release today, so `product` sits on each file:

```json
{
  "version": "0.1.0",
  "date": "2026-12-01",
  "files": [
    {"product": "turbine", "platform": "windows", "arch": "amd64",
     "kind": "msi", "name": "turbine-0.1.0-x64.msi",
     "size": 12345678, "sha256": "…"}
  ]
}
```

`product` is `turbine` or `pmpwrk`; `kind` one of `msi`, `zip`, `dmg`,
`spk`, `deb`, `rpm`, `tar.gz`; `arch` one of `amd64`, `arm64`; `platform` one of `windows`, `macos`,
`linux`, `synology`. Unknown values are skipped, not errors. The Homebrew line is
shown when a turbine `dmg` exists (the cask points at it).

The site reads the file **at build time**, so the published HTML carries
version, date, names and sizes, and a visitor's browser makes no request
anywhere. The site workflow fetches the file with `build/site-release.sh` into
`site/data/release.json` (ignored by git), which Hugo reads; offline builds
and tests write the same file. A failed fetch counts
as "no release" (§7), with a warning in the build log. The download links
point at the release assets on GitHub.

**Order in the release workflow:** create the release as a draft, upload all
packages and `release.json`, then publish. Publishing is what triggers the
site build (§10), so the file is always there when the site looks for it.
The site shows the newest stable release. Until there is one, it shows the newest pre-release with the Beta label. After the first stable release, pre-releases no longer appear.

## 10. Hosting and publishing

- GitHub Pages of the repository `us3tech/us3`, custom domain `us3.tech`,
  HTTPS enforced. `www.us3.tech` redirects to the apex.
- Built and deployed by GitHub Actions with GitHub's Pages actions
  (`configure-pages`, `upload-pages-artifact`, `deploy-pages`); Hugo
  extended, version pinned in the workflow and in `site/README.md`.
- The workflow runs on a push to `main` that touches `site/` or `spec/`, on
  a published release, and by hand.
- `make site` builds the same locally into `site/public/` (ignored).
- Every GitHub address comes from one place, `params` in `site/hugo.toml`:
  `repo = "us3tech/us3"`, `tap = "us3tech/tap"`. Footer, issues link, spec
  history link, release fetch and brew line all read it, so a fork or a
  rename is one line. Developing the workflow on a fork before §13 is done
  is fine. The tap repository (`us3tech/homebrew-tap`) is created with the
  DMG project, not here.

## 11. Licences on the site

- Code: AGPL-3.0-or-later, holder "The US3 Authors".
- Specification and site texts: CC BY 4.0, holder "The US3 Authors". The
  spec page states it under the title.
- Names and logos of US3, turbine and pmpwrk are not covered by either and
  stay marks of the project.
- Fonts OFL, Simple Icons CC0, Hugo's own output carries no licence of its
  own.

## 12. Left to the builder

- Hugo's layout of `site/` (`content/`, `layouts/`, `i18n/`, `assets/`),
  partials, the CSS file structure.
- How the spec files get into Hugo's content tree (module mount or a copy in
  `make site`), as long as the body stays byte-identical.
- The heading render hook that produces §6.3's anchors.
- How `release.json` is written by `build/release` and uploaded by the
  release workflow, within §9's schema.
- English copy, translated from the German of the mockups; the German
  copy is not rewritten without the owner.
- Mobile layout of each page, within the mockups' look (every mockup is
  fluid already; at phone width rows stack).
- Image of the aftercare list on the pmpwrk page: HTML or SVG, not a
  screenshot.
- Open Graph image and favicon from the mark.

## 13. Depends on, outside this design

- The GitHub organisation `us3tech` and a public repository with a fresh
  history (separate step of making the project public, including `LICENSE`
  and removing film names from tests and docs).
- DNS for `us3.tech` pointing at GitHub Pages.
- The packages of §7 beyond today's ZIPs.
