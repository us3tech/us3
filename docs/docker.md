# Docker

Both tools ship as images for `linux/amd64` and `linux/arm64`:

| Image | Runs | Default command |
|---|---|---|
| `ghcr.io/us3tech/turbine` | web interface, WebDAV share, optional FUSE mount | `turbine serve -no-browser -no-tray` |
| `ghcr.io/us3tech/pmpwrk` | the posting service with its web interface | `pmpwrk serve -no-browser` |

Tags: `<version>` for every release, `beta` for pre-releases, `latest` and
`<major>.<minor>` for stable releases. Both images keep their settings in
the volume `/config` (`US3_CONFIG_DIR`). The images contain the same static
binary as the Linux packages.

## turbine

The default command is `turbine serve -no-browser -no-tray`: the web
interface on port 8765 and the WebDAV share at `/dav/`, in one process.
Settings and your news server live in `/config`.

The examples use the `:beta` tag, because no stable release exists yet. Use `:latest` once a stable release exists.

Store your news server once. The login asks for server, user name and
password and writes them to the volume:

```sh
docker run -it --rm -v turbine-config:/config ghcr.io/us3tech/turbine:beta login
```

Start the container and publish the web port:

```sh
docker run -d --name turbine --restart unless-stopped \
  -v turbine-config:/config -p 8765:8765 ghcr.io/us3tech/turbine:beta
```

Open `http://<host>:8765` and add your library links there. A media server
that speaks WebDAV can use `http://<host>:8765/dav/` directly.

### Library as a folder for a media server

To give a media server a normal folder, turbine mounts the library with
FUSE. Put `Mount = /us3/library` into the settings (the settings page of
the web interface has the same field, or edit `/config/settings`) and give
the container what FUSE needs. Compose, with a host folder for `/config`
(use the same one for the login: `-v /path/to/config:/config`):

```yaml
services:
  turbine:
    image: ghcr.io/us3tech/turbine:beta
    restart: unless-stopped
    ports: ["8765:8765"]
    devices: ["/dev/fuse"]
    cap_add: ["SYS_ADMIN"]
    security_opt: ["apparmor=unconfined"]
    volumes:
      - /path/to/config:/config
      - /path/to/us3:/us3:rshared    # turbine mounts on /us3/library
  mediaserver:
    image: your-media-server-image
    volumes:
      - /path/to/us3:/us3:rslave
```

Before the first start create the mount folder: `mkdir -p /path/to/us3/library`.
turbine refuses a mount folder that does not exist or is not empty.

Why it looks like this:

- **Bind the parent folder, mount one level below.** The container mounts
  `/us3/library`, but the host folder you bind is `/path/to/us3`. After a
  hard kill the host keeps a stale mount; because Docker never touches the
  mount point itself, turbine releases it on the next start and the
  container restarts cleanly.
- **`rshared` on turbine, `rslave` on the media server.** The mount made
  inside turbine's container propagates to the host folder and from there
  into the media server's container, but not back.
- **`/dev/fuse`, `SYS_ADMIN`, `apparmor=unconfined`** are what FUSE needs
  inside a container.
- The parent folder must sit on a mount that allows shared propagation.

## pmpwrk

```sh
docker run -d --name pmpwrk --restart unless-stopped \
  -v /path/to/config:/config -v /path/to/files:/data \
  -p 8666:8666 ghcr.io/us3tech/pmpwrk:beta
```

Use the same `/path/to/config` every time. The first start writes
`/config/pmpwrk.conf` with the interface on `127.0.0.1:8666`, which nothing
outside the container can reach. Stop the container, set

```
Api.Bind = 0.0.0.0:8666
```

in that file, start it again and open `http://<host>:8666`. The API token
is in the same file. The file belongs to `root` with mode 0600, so edit it
as root or through a throwaway container:

```sh
docker run --rm -v /path/to/config:/config alpine \
  sed -i 's/^Api\.Bind[[:space:]]*=.*/Api.Bind = 0.0.0.0:8666/' /config/pmpwrk.conf
```

Point `MainDir` (or `InDir` and `DoneDir`) at
`/data` if you want the files outside the volume.

In a container there is no desktop: pmpwrk starts no tray icon, opens no
browser and writes no start-at-login entry.

## Synology

Use a folder under `/volume1/@docker/` for the bind, for example
`/volume1/@docker/us3`: that is the one place on DSM where mounts propagate
to the host. Docker on DSM does not create a missing bind source, so create
the folders first: `mkdir -p /volume1/@docker/us3/library`. The folder
belongs to `root` and only containers can reach it, so a media server has
to run as a container next to turbine. Publish the web port with
`-p 8765:8765` and add your links at `http://<nas>:8765`. See
`docs/spike-docker-fuse.md` for the measurements.
