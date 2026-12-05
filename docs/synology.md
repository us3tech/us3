# turbine on a Synology, for Plex

`turbine mount` shows the library as a folder, and Plex scans that folder
like any other. Nothing is downloaded ahead: Plex reads, `turbine` fetches
the articles that read touches (docs/fuse-design.md).

## Use the package

From DSM 7.0, on Intel/AMD and on 64-bit ARM, turbine comes as a package
for Package Center: add the package source `https://us3.tech/dsm/` under
Settings › Package Sources, or download the `.spk` from the release and use
“Manual Install”. The package creates the shared folder `US3`, lets the
media server read it and puts turbine in the DSM main menu. The steps are
on the help page, https://us3.tech/help/#synology; the design is
docs/synology-package-design.md.

Do not point a backup task (Hyper Backup, Snapshot Replication, a sync to
another disk) or a media indexer other than the media server at
`US3/library`: whatever reads a film there fetches it in full from Usenet,
so such a task reads the whole library from Usenet on every run. The
package is meant for the home network; do not expose turbine's port or
DSM to the internet with it installed.

## Without the package

The way by hand, for a NAS without the package or for a look at what it
does.

Tested on a DS920+ with DSM 7.4.1 (kernel 4.4, x86_64) and Plex Media Server
1.43 as the DSM package.

### What the NAS must have

- `/dev/fuse`, readable and writable for everyone (`ls -l /dev/fuse`), and
  `fusermount` (`fusermount -V`). DSM 7 ships both.
- `user_allow_other` in `/etc/fuse.conf`. Plex runs as a user of its own
  (`PlexMediaServer`) and cannot enter the mount without it.
- A shared folder whose permissions include `PlexMediaServer`. The mount
  point must lie inside it: in any other share Plex gets `Permission
  denied` on the mount point itself, and the cause is the share's ACL, not
  FUSE. `/usr/syno/bin/synoacltool -get /volume1/<share>` lists who may
  enter.

No root is needed. `turbine` mounts as the user who runs it.

### Install

On the Mac or any machine with Go:

```sh
make synology        # → bin/turbine-linux-amd64, static, no cgo
scp -O bin/turbine-linux-amd64 diskstation:us3/
```

On the NAS, once, in a terminal of your own — the password is read without
echo and never passes through a command line:

```sh
~/us3/turbine-linux-amd64 login
```

That writes `~/.config/us3/access` with mode `0600`. The library is a text
file of `nzblnk:` links, one per line; put it next to the binary, e.g.
`~/us3/library`.

Try it by hand first:

```sh
mkdir -p /volume1/video/us3
~/us3/turbine-linux-amd64 mount \
  -library ~/us3/library -access ~/.config/us3/access /volume1/video/us3
```

The folder must exist and be empty. `Ctrl-C` unmounts; a mount a crash left
behind is released on the next start.

### Start at boot

Control Panel → Task Scheduler → Create → Triggered Task → User-defined
script:

- **User:** your own account, not root.
- **Event:** Boot-up.
- **Command**, in one line:

```sh
/var/services/homes/<you>/us3/turbine-linux-amd64 mount -library /var/services/homes/<you>/us3/library -access /var/services/homes/<you>/.config/us3/access /volume1/video/us3 >> /var/services/homes/<you>/us3/mount.log 2>&1
```

Both paths are given as flags: the task scheduler starts the command
without your login environment. "Run" in the task scheduler tries it
without a reboot.

### Alternatively: `turbine serve`

`turbine serve` folds the mount, WebDAV and a web interface into one
process: the mount folder is set in its settings file instead of on the
command line, and the interface is reachable on port 8765 from anywhere on
the LAN. For the autostart task above, run `turbine serve -no-browser`
instead of `turbine mount`. This has not been tried against a real
Synology yet; only `turbine mount` above is verified on this NAS.

### Plex

- Create a movie library on the mount point.
- Plex notices changes through `inotify`, which reports nothing on FUSE. A
  link added to the library appears in the folder within a second, but in
  Plex only on the next periodic scan or after "Scan Library Files".
- Adding a title reads its header and end — a few hundred kilobytes — and
  so does "Analyze". But in the first maintenance window after that, Plex's
  scheduled tasks read each new title **in full once**, which here means
  fetching it from Usenet. Measured in `docs/spike-plex.md`, with the
  options to switch off if that traffic matters.

### Connections

`mount` and `dav` are separate processes with separate pools. Run both, and
their `-connections` together must stay within what the account allows.

### Stop

`SIGTERM` or `SIGINT` unmounts. If Plex has a file open, the unmount is lazy:
the folder disappears at once, the process ends, and Plex's playback fails.
A `SIGKILL` leaves a dead mount ("Transport endpoint is not connected");
the next start releases it.
