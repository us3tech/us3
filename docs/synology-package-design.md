# turbine as a DSM package

**Status:** design, 2026-11-29. Decisions by the owner on that day; open
technical points are settled by the spike in §7 before planning.

## 1. Why

turbine on a Synology today means SSH, a hand-copied binary, `turbine login`
in a terminal and a boot task in the Task Scheduler (`docs/synology.md`). The
people the website addresses run a media server on their NAS and have never
opened a terminal there. The package makes it: Package Center → install →
open turbine from the DSM main menu → enter the news server → paste a link →
the film shows up in the media server's library.

## 2. Goals, non-goals, anti-goals

- **Goals:** install, configure, update and remove turbine without a
  terminal; the media server (the Plex DSM package first) sees the library
  folder without any manual permission work; updates appear in Package
  Center.
- **Non-goals now:** pmpwrk as a package (later, same pattern); handing links
  from a PC's browser to the NAS (later, owner's decision "jetzt a, b
  später"); signing by Synology.
- **Anti-goals:** a package that runs as root; a password that ends up in
  DSM's install logs; a web interface open to the whole LAN without a
  password.

## 3. Decisions

| # | Question | Decision |
|---|---|---|
| 1 | How the user reaches turbine | A tile in the DSM main menu opens turbine's own web interface on its own port (default 8765). Simpler than DSM's reverse proxy. |
| 2 | News-server access without a terminal | turbine's existing settings page ("Test connection"). No install wizard asks for it. |
| 3 | Getting links onto the NAS | Paste the link into turbine's web interface. Forwarding from the desktop turbine comes later. |
| 4 | Media-server access | Must work out of the box on DSM 7: the package creates a shared folder and grants the media server's package user read access itself (§5.3). |
| 5 | One process or two | One: `turbine serve -no-browser -no-tray` with `Mount` set, which already runs the interface, WebDAV and the FUSE mount (`cmd/turbine/web.go`). |
| 6 | Scope and updates | turbine only, x86_64 and armv8, DSM 7.0 or newer; an own package source on us3.tech so Package Center shows updates. |

## 4. Approaches considered

- **Package with its own port** (chosen): DSM's `ui/config` tile of type
  `url` opens `http://<nas>:8765/`; a `port-config` resource lets DSM's
  firewall know the port.
- **Behind DSM's reverse proxy** (`/turbine/` on DSM's own port): one port
  less, but needs the interface to live under a path prefix and DSM's
  portal configuration; more to get wrong for little gain on a LAN.
- **Docker instead of a package:** exists already (`docs/docker.md`), but
  the Plex *package* cannot see a folder under `/volume1/@docker`
  (`docs/spike-docker-fuse.md`). The package is the way for that setup.

## 5. The package

### 5.1 Layout

`turbine-<ver>-synology-<amd64|arm64>.spk`, built by `build/release`
(`-only synology`) and attached to the release like the other packages.

- `INFO`: `package="turbine"`, `version` (pre-release suffix mapped to
  DSM's `<x.y.z>-<build>` form), `arch="x86_64"` or `"armv8"`,
  `os_min_ver="7.0-40000"`, `displayname`, `description`,
  `maintainer="The US3 Authors"`, `dsmuidir="ui"`, `thirdparty="yes"`.
- `package.tgz`: `bin/turbine` (the static Linux binary).
- `conf/privilege`: `run-as: package` (its own user `turbine`, no root).
- `conf/resource`: `port-config` for 8765 and `data-share` for the
  library share (§5.3).
- `scripts/start-stop-status`: start runs `turbine serve -no-browser
  -no-tray` with `US3_CONFIG_DIR=/var/packages/turbine/var` in the
  background and writes a PID file; stop sends SIGTERM (turbine unmounts on
  stop, `docs/fuse-design.md` §4); status checks the PID.
- `scripts/postinst`: writes the first `settings` with `Mount = <share>/library`
  if none exists. An update never overwrites existing settings.
- `ui/config` + icons: the tile, using `build/desktop/turbine/nas-*.png`.

### 5.2 First start and password

On a NAS the interface is reachable by everyone on the LAN. When turbine
runs from the package and no interface password is set, the first page it
shows asks for one before anything else (my call: a small change in turbine,
detected through an environment variable the start script sets, e.g.
`US3_REQUIRE_PASSWORD=1`). The password is entered in the browser, never in
Package Center.

### 5.3 The shared folder for the media server

The package declares a shared folder `US3` through DSM's `data-share`
resource, read-write for its own user and read-only for the media server's
package user (`PlexMediaServer`). turbine mounts at `<share>/library`
(created by `postinst`); the media server's library points at that folder.
Whether `data-share` may grant rights to another package's user is the
first question of the spike (§7). If it may not, the fallback is a
`postinst` step through DSM's own ACL tool, which needs a privileged
helper — to be decided after the spike, not assumed.

FUSE: the package user mounts through the setuid `fusermount` with
`allow_other`, as the spike of 2026-11-14 showed works on DSM 7 without
root (`docs/fuse-design.md` §8).

### 5.4 Package source

Package Center accepts additional package sources (Settings → Package
Sources). us3.tech serves one at `https://us3.tech/dsm/`, generated by the
release workflow from `release.json`: name, version, download URL, size,
checksum, icon and changelog per architecture. Only the source decides
which release is offered; it follows the website's rule (newest stable,
else newest pre-release). Whether DSM 7 queries a source with a plain GET
that GitHub Pages can answer with a static file, and how it treats an
unsigned package from such a source, is the second question of the spike.

## 6. Website and help

- Download panel "Synology" with the two `.spk` cards (already designed,
  `docs/website-design.md` §7) and the package source URL with a copy button.
- Help tab "Synology" in four steps: add the package source (or download
  the `.spk` and use "Manual install"), install, open turbine from the main
  menu and set the password and news server, add the `US3/library` folder
  to the media server's library.
- `upcoming.yaml` loses its last item.

## 7. Spike before planning

On the owner's DS920+ (DSM 7, x86_64), with a throwaway package
`us3spike2`:

1. `data-share` with read access for `PlexMediaServer`: does DSM create the
   share and the ACL entry, and does Plex list a file in it?
2. A package source served as static JSON from a test path: does Package
   Center list the package, offer the update when the version rises, and
   install an unsigned package from it?
3. The `url` tile: does it open `http://<nas>:8765/` from the main menu?

Installing a package from a file or a new source needs the owner's clicks in
Package Center; checking the share, the ACL and the mount runs over SSH.

## 8. Left to the builder

The exact `INFO` version mapping for pre-releases, the JSON field names of
the package source (from the spike), the wording of the help steps, and
whether the password prompt is a page of its own or a state of the
settings page.
