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
  DSM's install logs; a package meant to be reached from the internet.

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

`turbine-<ver>-synology-noarch.spk`, built by `build/release`
(`-only synology`) and attached to the release like the other packages.
One package carries both binaries: a static package source answers every
NAS with the same file and cannot pick one by architecture (§7.1, 2), so
the package checks the machine itself (decision of 2026-12-05).

- `INFO`: `package="turbine"`, `version` (pre-release suffix mapped to
  DSM's `<x.y.z>-<build>` form: `beta.N` → `1000+N`, `rc.N` → `5000+N`,
  stable → `9000`; any other pre-release is refused), `arch="noarch"`,
  `os_min_ver="7.0-40000"`, `displayname`, `description` and
  `description_ger`, `maintainer="The US3 Authors"`, `dsmuidir="ui"`,
  `dsmappname="turbine"`, `thirdparty="yes"`, `startable="yes"`,
  `ctl_stop="yes"`.
- `package.tgz`: `bin/turbine-amd64` and `bin/turbine-arm64` (the static
  Linux binaries), `ui/`, `app/turbine.sc`.
- `conf/privilege`: `run-as: package` (its own user `turbine`, no root).
- `conf/resource`: `port-config` for 8765 and `data-share` for the
  library share (§5.3).
- `scripts/preinst`: refuses any machine but `x86_64` and `aarch64`, with a
  line in Package Center's install log.
- `scripts/start-stop-status`: start writes the port from `settings` into
  `ui/config`, picks the binary by `uname -m` and runs
  `turbine serve -no-browser -no-tray` with
  `US3_CONFIG_DIR=/var/packages/turbine/var` and `US3_TRUST_ANY_NAME=1`
  (§5.2) in the background and writes a PID file; turbine logs to `turbine.log` in that
  folder, anything printed outside its log goes to `turbine.out`. If the
  process is gone two seconds later, start fails and hands the last line of
  `turbine.out` to Package Center. Stop sends SIGTERM, waits up to 10 s
  (turbine unmounts on stop, `docs/fuse-design.md` §4), then SIGKILL, and
  lazily unmounts `<share>/library` if a killed process left the mount
  behind; status checks the PID and that it still names a turbine binary.
- `scripts/postinst`: writes the first `settings` with `Mount = <share>/library`
  if none exists. An update never overwrites existing settings.
- Uninstalling asks, in DSM's uninstall wizard, whether to keep turbine's
  settings, library list and news-server login for a later reinstall
  (default yes). DSM itself keeps the package's var folder across an
  uninstall (measured on DSM 7.4, 2026-12-05), so a checked box needs
  nothing and a reinstall finds everything as it was. An unchecked box
  makes `preuninst` empty the var folder. An upgrade never deletes. The
  shared folder `US3` and the films in it stay either way.
- `ui/config` + icons: the tile, using `build/desktop/turbine/nas-*.png`.
- The archives are written in Go: sorted entries, a fixed time, owner 0,
  no extended-attribute records (§7.1, build note).

### 5.2 First start and password

On a NAS the interface is reachable by everyone on the LAN, and owners
often open DSM through a domain of their own that a local DNS points at the
NAS. turbine refuses such a name while no password is set (DNS-rebinding
guard, `docs/web-design.md` §6.1), so the tile alone would be refused
(spike §7.1, 3).

**No secret can carry the tile past that guard.** A key in the tile's URL
worked (spike §7.1, 5), but DSM serves every package's `ui/config` to
anyone on the LAN without a login, at
`http://<nas>:5000/webman/3rdparty/<package>/config`, measured on the
owner's NAS on 2026-12-05 even with the file at mode 600 and owned by the
package user. DSM's own host names (its certificates) are not readable to
the package user either, so the package cannot learn the owner's domain
and add it to the home names.

**So the package trusts the home network** (owner's decision, 2026-12-05:
"Heimnetz ist vertrauenswürdig"). The start script sets
`US3_TRUST_ANY_NAME=1`, and turbine then answers every host name without a
password, the owner's domain included. A password stays an optional
setting, as on the desktop; once set, it guards every name as usual. The
tile is the template as shipped, `"url": "/"` with `allUsers: false`; only
its port follows the settings.

**The remaining risk** is DNS rebinding while no password is set: a page
on another site that a browser in the home network opens can point a name
of its own at the NAS and use turbine as that browser could (see the
library, add links, change settings). The cross-origin check does not see
it (`docs/web-design.md` §6.1). Setting a password closes it.

The package is meant for the home network. It must not be exposed to the
internet: neither turbine's port nor DSM itself.

DSM's own login cannot be reused (spike §7.1, 4). The password is entered
in the browser, never in Package Center.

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

- Download panel "Synology" with the `.spk` card (already designed,
  `docs/website-design.md` §7) and the package source URL with a copy button.
- Help tab "Synology" in four steps: add the package source (or download
  the `.spk` and use "Manual install"), install, open turbine from the main
  menu and enter the news server (a password is optional, in the
  settings), add the `US3/library` folder to the media server's library.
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

### 7.1 Results (2026-12-05, DSM 7.4-90080 Update 2)

1. **Shared folder: works.** On install DSM created `/volume1/US3spike` with
   the ACL `us3spike2` read-write, `PlexMediaServer` read-only (`r-x---a-R-c`,
   inherited by new files), `administrators` full. The package user wrote a
   file into it; the Plex package listed the folder and added it to a
   library. An upgrade kept the folder, the file and the ACL. No fallback
   needed.
2. **Package source: works over plain `http` with a static file.** Package
   Center fetches the feed with a GET and query parameters
   (`arch=geminilake`, `build`, `major`/`minor`/`micro`, `language`,
   `package_update_channel=beta`, `unique`), ignores them otherwise, then
   fetches the thumbnail and the `.spk` itself (`mode=install` or
   `mode=upgrade&pkg_version=<old>`). It installed the unsigned package and
   offered the update to the next version, showing `changelog`. Two
   pitfalls: Package Center caches the feed; a changed feed only shows after
   the source is removed and added again (an update check of an installed
   package re-reads it). The first feed carried `"beta": true` and showed
   nothing; whether that or the cache hid it is untested, so the real feed
   sets `"beta": false` and lets the version carry the pre-release.
   Fields used: `package, version, dname, desc, maintainer, distributor,
   thumbnail, thumbnail_retina, link, md5, sha256, size, qinst, qstart,
   qupgrade, start, thirdparty, beta, changelog`.
3. **Tile: works, and turbine refuses it.** The `url` tile opens
   `http://<name DSM was opened with>:8765/`. The owner opens DSM through a
   domain of their own that a local DNS points at the NAS, a common setup.
   With no password set, turbine answers only home-network names
   (`docs/web-design.md` §6.1) and refused it with 421; by the address it
   opened fine. So the package cannot rely on the home-name rule (§5.2).
4. **DSM's login is no way in.** DSM's `id` cookie does reach
   `http://<same name>:<other port>` (not marked Secure), but neither
   `authenticate.cgi` nor DSM's web API confirms it for a package, and
   presenting the session from the NAS's own address makes DSM end it as
   hijacked: the owner was logged out on every probe.
5. **A key in the tile works.** The package user owns `ui/config`; a start
   script wrote `"url": "/?key=<random>"` into it, `allUsers: false`, and
   the tile delivered the key under the owner's domain. A key rewritten on
   restart was delivered five seconds later: DSM reads the file on every
   click, no reload needed. DSM's own apps open the same way, with an
   authentication parameter in the URL. But the key is no secret: DSM
   serves `ui/config` to anyone without a login, whatever its mode (§5.2),
   so the package does not use it.

A changed feed reached Package Center only after the source was removed and
added again; on its own DSM re-read it after about two hours. Releases
therefore show up with a delay, which is acceptable.

Build note: an `.spk` packed with macOS `tar` carries `com.apple.provenance`
xattrs that DSM's tar warns about; `build/release` writes the archive in Go.

## 8. Left to the builder

The exact `INFO` version mapping for pre-releases, the JSON field names of
the package source (from the spike) and the wording of the help steps.
