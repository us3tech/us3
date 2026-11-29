# Spike: `turbine mount` in Docker on the Synology

**Question.** Does `turbine mount` work inside a container, and can a media
server outside that container see the folder?

**Setup (2026-11-18).** DS920+, DSM 7, kernel 4.4.302+, Docker 24.0.2,
driven through the Portainer API. Image: `alpine:3.20` + `fuse3` + the
static `turbine` (linux/amd64). Library: the example link from Spec §11, no
news server, so reads fail by design and only the file system is tested.

## Results

| Check | Result |
|---|---|
| Mount inside the container (`/dev/fuse`, `SYS_ADMIN`, `apparmor=unconfined`) | works, `fuse.turbine`, `allow_other` |
| Second container, same host folder with `:rslave` | sees the file with size and date |
| Host mount namespace | sees the mount (`shared:2`) |
| Read without news server | `EIO` from turbine, as intended |
| `docker stop` | turbine unmounts; nothing left on the host |
| `kill -9`, folder itself bound | stale mount on the host; Docker refuses the restart (`mkdir …: file exists`) |
| `kill -9`, parent folder bound, mount one level down | restart works: `stale_mount_released`, mounted again |

## Findings

1. **`/volume1` is a private mount on DSM** (no `shared:` tag in
   `/proc/self/mountinfo`), so `rshared` cannot propagate from it; not tried. Only
   `/volume1/@docker` is shared, because Docker made it so. Without root
   changes, the mount folder has to live under `/volume1/@docker`.
2. **`/volume1/@docker` is `root:root 0710`.** Containers reach it; a
   process on the host that is not root does not. The Plex *package*
   (`PlexMediaServer`, not root) therefore cannot see the folder; Plex in a
   container next to turbine can.
3. **Bind the parent folder, mount below it.** Then Docker never stats the
   mount point itself, and turbine's own stale-mount handling (`fuse-design.md`
   §4) cleans up after a hard kill.
4. **Docker on DSM does not create a missing bind source.** The folder has
   to exist before the container starts.

## Recipe

```yaml
services:
  turbine:
    image: us3-turbine
    devices: ["/dev/fuse"]
    cap_add: ["SYS_ADMIN"]
    security_opt: ["apparmor=unconfined"]
    volumes:
      - /volume1/@docker/us3:/us3:rshared   # turbine mounts on /us3/library
  plex:
    volumes:
      - /volume1/@docker/us3:/us3:rslave
```

For the Plex package on the host instead, `/volume1` would have to become
shared (`mount --make-rshared /volume1` as root, e.g. a boot task in DSM's
Task Scheduler). That was not tried: it changes the whole volume for every
package, and the `.spk` route (`fuse-design.md` §8) avoids the question.

Left on the NAS: image `us3-spike-turbine`, the stopped container
`us3-spike-turbine` and the folder `/volume1/@docker/us3-spike`.
