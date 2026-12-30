<!-- SPDX-License-Identifier: BSD-2-Clause -->
<!-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee> -->

# seerr-oci-image

[Seerr](https://github.com/seerr-team/seerr), which lets the people who
use your Jellyfin, Plex or Emby ask for films and shows, and passes those
requests to Radarr and Sonarr, in an image that runs at zero Linux
capabilities, with no new privileges, on a read-only root filesystem as a
non-root user, with no shell in it. It is built from Seerr's source, and
goes through divbast/ci's shared pipeline: lint, a build for amd64 and
arm64, the confinement contract and its own acceptance suite under Docker
and rootless Podman, an image scan, and a daily publish.
[Publishing](#publishing) says where, and under which tags.

The image follows Seerr's stable releases only: never `develop`, and
never a `preview-*` build.

## Base

The image is a Seerr stable release, built from source: the version and
commit the Containerfile's `SEERR_VERSION` and `SEERR_COMMIT` name. It
runs on Docker Hardened Images'
[`node`](https://hub.docker.com/hardened-images/catalog) for Debian 13,
Node 22, the major Seerr's `package.json` asks for, with no shell and no
package manager. Every stage of the build is a Docker Hardened Image too,
and CI refuses to build until Docker's signature on each is verified.
Every package the build stages install comes from Docker Hardened Images'
own Debian repository alone.

- `fetch` checks out Seerr's commit, and checks that the release's tag
  still names it. Seerr signs neither its tags nor its commits, so the
  commit is the whole check.
- `deps` installs every package Seerr's `pnpm-lock.yaml` names, with the
  pnpm release Seerr's `package.json` names, fetched from the npm
  registry and checked by its sha512. Each package is checked against the
  lockfile's own hash. No package's install script runs, and neither do
  Seerr's own.
- `build` runs Seerr's own build, with no network: the web UI, with
  Next.js, and the server.
- `native` builds Seerr's three native modules from their source, with no
  network, and deletes every prebuilt binary they ship: see
  [Native modules and libvips](#native-modules-and-libvips).
- `runtimelibs` adds the one system library the image needs beyond its
  base: Docker Hardened Images' SQLite, with its entry in
  `/var/lib/dpkg/status.d`, where the scan reads it.
- `sbom` writes an SBOM of Seerr, its native modules and the libvips
  libraries, which the scan reads: see [The scan](#the-scan).
- `runtimecheck` puts the image's tree together and checks it as the
  image will run it: every native module finds its libraries, and loads
  and works in the image's own Node.
- `probe` builds `divbast-seerr`, the image's own command, a static Go
  binary.

## Container Features

| Property | Value |
|---|---|
| Capabilities | none (`--cap-drop ALL`) |
| Privileges | no new ones (`--security-opt no-new-privileges`), under the engine's seccomp filter |
| Root filesystem | read-only |
| User | uid/gid 65532 |
| Port | 8080 (the web UI and the API), on IPv4 and IPv6, and nothing else listens |
| Writable | `/config` alone, which you mount; Seerr's temporary files (`TMPDIR`) and caches (`XDG_CACHE_HOME`) go there too, in `/config/tmp` and `/config/cache` |
| tmpfs | `/tmp`, which nothing can run from (`--tmpfs /tmp:size=16m,noexec,nosuid,nodev`), as the image is tested; Seerr keeps nothing there, and starts without it too |
| Volume | `/config`, owned by 65532, with no `VOLUME` instruction |
| Processes | PID 1, `divbast-seerr`; under it Seerr's server, on Node, which starts nothing else |
| Shell in image | none |
| Package manager | none |
| Outbound network | what you set up in Seerr, and the services Seerr calls on its own: see [Outbound connections](#outbound-connections) |
| Healthy | the shipped probe: Seerr's public settings answer, and Seerr listens on 8080 on every address |
| Start period | 60 s; a first start was healthy within 2 to 12 s |
| Stop | within 1 s of the engine's stop, exit 0; see [Stopping](#stopping) |

## Running

Pull `ghcr.io/divbast/seerr:latest`, which follows Seerr's newest stable
release; a version tag, such as `:3.5.2`, pins one, once the image is
published, as [Publishing](#publishing) says. To build it yourself:
`docker login dhi.io`, since every image the build starts from is Docker
Hardened, then `just setup`, then `ENGINE=podman just build`, which tags
it `localhost/seerr:dev`.

### Podman

```bash
podman run -d --name seerr \
  --cap-drop ALL --read-only --read-only-tmpfs=false \
  --security-opt no-new-privileges \
  --user 65532:65532 \
  --tmpfs /tmp:size=16m,noexec,nosuid,nodev \
  -v seerr-config:/config \
  -p 127.0.0.1:8080:8080 \
  --health-cmd '["/usr/local/bin/divbast-seerr","health"]' \
  --health-start-period 60s \
  ghcr.io/divbast/seerr:latest
```

`--read-only-tmpfs=false`, `--health-cmd` and `--health-start-period`
are Podman's alone. Without the first, Podman mounts writable tmpfs of
its own at `/run`, `/var/tmp` and elsewhere beside the read-only root.
Without the second, Podman never runs the image's health check, as
[Health](#health) says, and without the third it counts a failed check
from the first second.

As a Quadlet, in `~/.config/containers/systemd/seerr.container`:

```ini
[Container]
Image=ghcr.io/divbast/seerr:latest
User=65532
Group=65532
DropCapability=ALL
NoNewPrivileges=true
ReadOnly=true
ReadOnlyTmpfs=false
Tmpfs=/tmp:size=16m,noexec,nosuid,nodev
Volume=seerr-config:/config
PublishPort=127.0.0.1:8080:8080
HealthCmd=["/usr/local/bin/divbast-seerr","health"]
HealthStartPeriod=60s

[Install]
WantedBy=default.target
```

### Docker and Compose

Docker takes the Podman command without `--read-only-tmpfs=false`,
`--health-cmd` and `--health-start-period`, and runs the image's
`HEALTHCHECK` itself, start period included; so does Compose:

```bash
docker run -d --name seerr \
  --cap-drop ALL --read-only \
  --security-opt no-new-privileges \
  --user 65532:65532 \
  --tmpfs /tmp:size=16m,noexec,nosuid,nodev \
  -v seerr-config:/config \
  -p 127.0.0.1:8080:8080 \
  ghcr.io/divbast/seerr:latest
```

With Compose:

```yaml
services:
  seerr:
    image: ghcr.io/divbast/seerr:latest
    user: "65532:65532"
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    tmpfs:
      - /tmp:size=16m,noexec,nosuid,nodev
    volumes:
      - seerr-config:/config
    ports:
      - "127.0.0.1:8080:8080"
volumes:
  seerr-config:
```

### Kubernetes

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: seerr
spec:
  replicas: 1
  strategy:
    type: Recreate
  selector:
    matchLabels: {app: seerr}
  template:
    metadata:
      labels: {app: seerr}
    spec:
      securityContext:
        runAsUser: 65532
        runAsGroup: 65532
        runAsNonRoot: true
        fsGroup: 65532
        fsGroupChangePolicy: OnRootMismatch
        seccompProfile: {type: RuntimeDefault}
      containers:
        - name: seerr
          image: ghcr.io/divbast/seerr:latest
          ports:
            - {name: http, containerPort: 8080}
          securityContext:
            readOnlyRootFilesystem: true
            allowPrivilegeEscalation: false
            capabilities: {drop: [ALL]}
          volumeMounts:
            - {name: config, mountPath: /config}
            - {name: tmp, mountPath: /tmp}
          startupProbe:
            exec:
              command: ["/usr/local/bin/divbast-seerr", "health"]
            failureThreshold: 30
            periodSeconds: 2
            timeoutSeconds: 10
          livenessProbe:
            exec:
              command: ["/usr/local/bin/divbast-seerr", "health"]
            periodSeconds: 30
            timeoutSeconds: 10
      volumes:
        - name: config
          persistentVolumeClaim: {claimName: seerr-config}
        - name: tmp
          emptyDir: {medium: Memory, sizeLimit: 16Mi}
---
apiVersion: v1
kind: Service
metadata:
  name: seerr
spec:
  selector: {app: seerr}
  ports:
    - {name: http, port: 8080, targetPort: http}
```

- `fsGroup` gives the volume to group 65532, which the image runs as, so
  Seerr can write it.
- One replica, and `Recreate`: two Seerr processes must never share
  `/config`.
- The startup probe allows 60 s (30 tries, 2 s apart), as the image's own
  start period does. A first start, which makes the database, was healthy
  within 2 to 12 s. Seerr asks nothing outside before it listens, unless
  its HTTP proxy is set, so a network that drops outbound traffic does
  not slow the start.
- An `emptyDir` cannot be mounted `noexec`, as the `--tmpfs` above is.
- Kubernetes gives a pod 30 s to stop by default, which is plenty; see
  [Stopping](#stopping).

### First start

Seerr serves its web UI and API on 8080. On an empty `/config`, Seerr
makes its settings and its database, and opens its setup page.

**Until setup is finished, anyone who can reach port 8080 can finish it,
and becomes Seerr's admin.** The commands above publish the port on the
host's loopback alone: open `http://127.0.0.1:8080` there first, sign in
with your Jellyfin, Plex or Emby account, finish the setup, and only then
publish the port beyond the host, or put Seerr behind your reverse
proxy.

### `/config`

The image carries an empty `/config` owned by 65532, and declares no
`VOLUME`. A new named volume takes its owner from it on first mount, so
`-v seerr-config:/config` just works. Seerr keeps everything there: its
settings in `/config/settings.json`, its database in `/config/db`, its
logs in `/config/logs`, and its image caches in `/config/cache`. Its
temporary files go in `/config/tmp`, which the image empties at each
start.

- With nothing mounted at `/config`, the start stops at once, exit 1,
  with one line saying to mount a volume or a folder there. Nothing would
  have been kept.
- A `/config` that 65532 cannot write, such as a bind mount root made,
  or one where any of Seerr's own files and folders is another user's,
  stops the start at once in the same way, with one line naming what
  65532 cannot write. Give the directory, and everything in it, to 65532
  instead of running the image as root: `chown -R 65532:65532 <dir>` as
  root, or under rootless Podman `podman unshare chown -R 65532:65532
  <dir>`. For a Podman bind mount, `:U` does the same at start:
  `-v ./config:/config:U`.
- On an SELinux host, such as Fedora or RHEL, a bind mount also needs
  Podman to relabel it: add `:Z`, as in `-v ./config:/config:U,Z`.

### Moving from upstream's image

Seerr's own image keeps its data in `/app/config`, as uid 1000. Stop the
old container, and mount the same volume or folder at `/config` here.
Give it, and everything in it, to 65532 first: `chown -R 65532:65532
<dir>` as root, as above. Until then, the start stops with one line
naming what 65532 cannot write. Seerr keeps its settings, its
database, its users and its connections to your media server, Radarr and
Sonarr.

- Upstream's image keeps an empty file named `DOCKER` in its config
  folder, which only makes Seerr's setup page warn that no volume is
  mounted. Delete it from the folder, if it is there.
- A `/config` from Overseerr works the same way: Seerr moves its
  settings and database over at the first start, and logs `Overseerr to
  Seerr migration completed successfully`.
- Seerr listens on 8080 here, not on upstream's 5055. Publish the old
  port on the host if your links or reverse proxy use it:
  `-p 127.0.0.1:5055:8080`.

## Configuration

Seerr keeps its settings in `/config/settings.json`, which its web UI
writes. The image writes none of them. It runs Seerr's server unchanged,
as `/usr/bin/node /app/dist/index.js`, in `/app`, and passes every
environment variable you give on to it, but these, which it sets itself:
`NODE_ENV=production`, `CONFIG_DIRECTORY=/config`, `PORT=8080`,
`TMPDIR=/config/tmp` and `XDG_CACHE_HOME=/config/cache`.

### `PORT` and `HOST`

- **Leave `PORT` unset.** Seerr serves on 8080. A `PORT` set to anything
  else stops the start at once, exit 1, with one line saying so. To
  publish another port on the host, change the host side of `-p`.
- **Leave `HOST` unset**, so that Seerr listens on every address. Set to
  `127.0.0.1`, as some guides have it, Seerr listens on the container's
  loopback alone, where nothing outside reaches it: the health check then
  fails, with a line saying so and what to change.

### Time zone

Seerr runs its scheduled jobs, such as its scans, at times in the
container's time zone, UTC unless you set `TZ`, such as
`TZ=Europe/Berlin`. Settings, About shows the zone Seerr runs in.

### Outbound connections

Beyond the media server, Radarr, Sonarr and notification services you
set up, Seerr connects to these on its own:

- **TMDB**, `api.themoviedb.org`, for every film and show it shows, with
  its own built-in key; and `image.tmdb.org`, for posters, when you turn
  on Settings, General, Enable Image Caching. Otherwise the browser
  loads them.
- **TheTVDB**, `api4.thetvdb.com` and `artworks.thetvdb.com`, only if you
  choose it as a metadata provider.
- **plex.tv** and `discover.provider.plex.tv`, for Plex sign-in, the
  server list, watchlists and the daily token refresh, when you use Plex.
- **GitHub's list of Seerr's releases**, `api.github.com`, to show
  whether a newer Seerr is out. Seerr asks while its web UI is open in a
  browser, at most once every 5 minutes. Turn it off in Settings,
  General, Version Check, which writes `"versionCheck": false` in
  `settings.json`. A new Seerr arrives as a new image, never from inside.
- **The anime list**, from `raw.githubusercontent.com`, which the
  media-server scans download when the copy in `/config/anime-list.xml`
  is more than a day old.
- **Ratings**, from Rotten Tomatoes (`www.rottentomatoes.com` and
  `79frdp12pn-dsn.algolia.net`) and from `api.radarr.video`, when a page
  shows them.
- **Gravatar**, for a user with no avatar of their own.
- `www.google.com`, once, to check Seerr's HTTP proxy works, only when
  you set one.

### Certificates from a private CA

Seerr checks the certificate of every HTTPS service it connects to.
Node in this image trusts its own built-in list of public CAs, not
`/etc/ssl/certs`, so a CA mounted there is not enough. For a media
server, Radarr, Sonarr or a notification service whose certificate a
private CA signed, mount the CA's certificate, in PEM, and name it in
`NODE_EXTRA_CA_CERTS`, which Node reads at start:

```bash
  -v ./my-ca.pem:/certs/ca.pem:ro \
  -e NODE_EXTRA_CA_CERTS=/certs/ca.pem \
```

### PostgreSQL

Seerr keeps its data in SQLite in `/config/db` unless you give it a
PostgreSQL database, by these environment variables, which Seerr reads
itself: `DB_TYPE=postgres`, `DB_HOST`, `DB_PORT` (5432 unless set),
`DB_USER`, `DB_PASS` and `DB_NAME` (`seerr` unless set). Seerr makes its
tables at the first start. For TLS, add `DB_USE_SSL=true`, and, for a
server whose certificate a private CA signed, `DB_SSL_CA_FILE` naming
that CA's certificate, mounted in the container. Keep the password off
the command line: give the variables in a file, with `--env-file` or
Compose's `env_file`. The image is tested with PostgreSQL 18, the major
Seerr's own PostgreSQL example runs.

### SQLite

While Seerr runs, never open its database, `/config/db/db.sqlite3`, with
another program, such as the `sqlite3` tool or a database browser, and
never copy its files: stop the container first. The image's SQLite is
Docker Hardened Images' 3.46.1. SQLite 3.51.3 fixed a rare fault in
which two connections that write to one database at the same instant
can damage it, and 3.46.1 does not have that fix. Seerr opens one
connection, so the database is safe while Seerr is the only program
using it.

### Server Restart Required

Some of Seerr's settings take effect only at its next start: in
Settings, Network, Enable CSRF Protection, Enable Proxy Support and
HTTP(S) Proxy, after which Seerr shows "Server Restart Required", and,
as Seerr's documentation says, Force IPv4 Resolution First and the API
request timeout. Seerr cannot restart itself: restart the container,
with `docker restart seerr`, `podman restart seerr` or your
orchestrator's own.

### Stopping

A stop from the engine (SIGTERM) becomes one SIGTERM to Seerr's Node,
which ends at once: stops took under 1 s. The container then exits 0. A
stop cuts off whatever Seerr was writing, as it does outside a container:
the database keeps every change it had committed.

If Node has not ended 5 seconds after the SIGTERM, the image ends it,
and exits 137, with the line `divbast-seerr: seerr did not stop within
5s`. Docker's and Podman's default stop timeout, 10 seconds, leaves
room for that. When Seerr ends on its own, such as when it cannot start,
the container exits with Seerr's own code.

## Health

`divbast-seerr health` asks Seerr, from inside the container, for
`/api/v1/settings/public`, which needs no API key and makes no request
out, and checks that it answers 200 and a JSON object of Seerr's public
settings. It also checks, in the container's `/proc/net/tcp6` and
`/proc/net/tcp`, that Seerr listens on 8080 on every address, so the
container's port reaches it. It prints nothing and exits 0 when both
hold, and one `settings: <reason>` or `listen: <reason>` line and exit 1
when one does not.

The image's `HEALTHCHECK` runs it every 30 seconds, with a timeout of 10
seconds, a start period of 60 seconds and 3 retries; Docker reads it.
Podman never sees the `HEALTHCHECK` of an image published as an OCI
index, so pass the same command as
`--health-cmd '["/usr/local/bin/divbast-seerr","health"]'`, and
`--health-start-period 60s`, or `HealthCmd=` and `HealthStartPeriod=` in
a Quadlet, as above. The command must be given in exec form: there is no
shell to run it as one string.

## What the build changes

Nothing in Seerr's code. The image builds Seerr as Seerr's own release
does, with these differences in how, each of which leaves Seerr behaving
as upstream's image does:

- **The commit tag.** Seerr's release build bakes the release's commit
  into its web UI and writes it to `/app/committag.json`, and the image
  does the same, from `SEERR_COMMIT`; the build fails unless the two are
  the same. The UI then shows "Stable", and says when a newer Seerr is
  out, as upstream's image does.
- **The image optimiser's cache.** Next.js caches the images it resizes
  in `/app/.next/cache`, which the image cannot write. There, the image
  has a link to `/config/cache/next`, which `divbast-seerr` creates at
  each start, so the cache lives in `/config`.
- **No install scripts.** pnpm runs neither Seerr's own scripts, which
  set up git hooks and fetch a tool unpinned, nor any package's: the
  native modules are built from source instead, as below.
- **What upstream's image leaves out**, the image leaves out too: the
  development packages, the sources the build compiled, the docs and
  tests, and every source map.

## Native modules and libvips

Seerr loads three native modules. The image builds each from the
release its lockfile names, from source, with no network, against the
headers of the image's own Node, and deletes every prebuilt binary they
ship:

- **bcrypt**, which checks local users' passwords;
- **sqlite3**, Seerr's database driver, against Docker Hardened Images'
  SQLite, the one the image ships, not the copy sqlite3 bundles;
- **sharp**, which Next.js resizes images with, against libvips from
  `ghcr.io/divbast/libvips:seerr`, which
  [divbast/native-tools](https://github.com/divbast/native-tools) builds
  from source and attests. ci verifies that attestation before the image
  builds. Its libraries sit in `/usr/local/lib/libvips`.

That libvips reads JPEG, PNG, GIF, WebP, AVIF and TIFF, and writes WebP,
JPEG, PNG, GIF and TIFF, with EXIF orientation, colour profiles and PNG
palettes, which is all Seerr's image optimiser asks of it. It saves no
AVIF or HEIF: libvips lists the HEIF saver, but it has no encoder, and a
save fails. Seerr never asks for one. HEIC images are returned as they
are, unresized, as Next.js returns them before libvips sees them, and so
are animated images. JPEG is written by libjpeg-turbo, which skips the
mozjpeg options Next.js asks for, so a resized JPEG is a little larger
than upstream's.

The licence notices of what libvips is built from are in
`/usr/local/share/doc/libvips`. Each npm package keeps its own under
`/app/node_modules`, and Seerr's is `/app/LICENSE`.

## The pipeline

Every pull request, and the merge queue before each merge, runs
divbast/ci's `app-check.yml`: lint (the Go code, the Containerfile, the
workflows, REUSE, and the pnpm pin against Seerr's), a build for amd64 and
arm64 once every image the build starts from is verified, the acceptance
suite under Docker and rootless Podman, and the scan. A daily slot
publishes main when it has moved since the last image.

### Publishing

A merge never publishes. The daily slot publishes `main` when `main`
moved since the commit the published `:latest` was built from, and the
button, a manual run of `build` from `main`, publishes at once. A publish
pushes an index of the amd64 and arm64 images, attests it, verifies the
attestation, and only then tags it twice: with Seerr's version, the
Containerfile's `SEERR_VERSION`, and with `latest`. It ends by checking,
as an anonymous client, that both tags are the attested index.

It publishes `ghcr.io/divbast/seerr`.

### The scan

The scan fails a change only on a HIGH or CRITICAL finding that the
published image does not have already. No image scan can tell what the
native modules and the libvips libraries are built from, so the image
names them in an SBOM, `/usr/local/share/divbast/sbom.cdx.json`, which
its `io.github.divbast.scan.sboms` label declares, and the scan judges
them by it: Seerr, by its commit; each native module, by the npm release
it was built from; and each part of libvips, as the carrier's own SBOM
names it.

## Dependency updates

Renovate opens a pull request for each new input, and, once every check
passes, adds it to the merge queue of `main`, which tests it on top of
`main` and merges it:

- each stable Seerr release, with its commit, and never a pre-release;
- the Node runtime and its `-dev` image, in one pull request; the build
  installs the Node headers package for the `-dev` image's own Node;
- each new digest of `ghcr.io/divbast/libvips:seerr`, which
  divbast/native-tools publishes;
- the packages the build stages install, in one pull request, and the
  Docker Hardened Images Go image the image's own command is built with.

pnpm moves only with Seerr. A pull request that moves Seerr runs
`go run ./cmd/divbast-pins` too, which writes the pnpm release and its
sha512 from the `packageManager` Seerr's `package.json` names at the new
commit, so there is never a pull request for pnpm alone.

**Node moves only to a major Seerr accepts.** The same command writes
`renovate-bounds.json`, a Renovate preset `renovate.json` extends, from
the pinned release's `engines.node`: it lets Renovate move the Node
images to the even (LTS) Node majors that range admits, 22 today, and
no other. Once a Seerr that also accepts a newer major is merged,
Renovate proposes that major, and nothing else needs to change. A Seerr
that stops accepting the image's Node fails `test/upstream`, which reads
`engines.node` at the pinned commit, so its pull request cannot merge
before Node moves.

The suite's PostgreSQL stays on the major Seerr's own PostgreSQL example
runs, 18 now, in the same way. The pins in `test/fixtures/` and
`test/acceptance/testdata/carried-over/` are never updated by Renovate:
they are the record of what made the suite's committed fixtures, and
move only when those are made again by hand.

The repository variable `SEERR_AUTOMERGE` stops Renovate merging when it
is anything but `enabled`:

```bash
gh variable set SEERR_AUTOMERGE --body disabled
```

## Development

- `just setup` checks out divbast/ci at the commit the workflows pin and
  installs the toolchain.
- `just build` builds the image, `localhost/seerr:dev`, under the engine
  `ENGINE` names, Docker unless it says `podman`. It needs a dhi.io
  login.
- `just acceptance` runs the acceptance suite against that image, and
  `just test` builds, then runs it. One test alone:
  `ENGINE=docker IMAGE=localhost/seerr:dev mise exec -- go -C test test
  -run TestDockerStop ./acceptance/`.
- The Go code is two modules. The root module is the image's own code,
  whose command, `divbast-seerr`, imports one package of divbast/ci's,
  `supervise`, from `.ci`, so that command builds only after `just setup`.
  `test` is the acceptance suite and `test/upstream`: it imports
  divbast/ci's harness from `.ci` and the root module from `..`. After
  each Go update of the root module, Renovate runs `go mod tidy`, then
  `go -C test mod tidy`, which brings `test` up to the root's versions.
- `just lint` runs every lint gate: the Go code of both modules and its
  tests, `test/upstream` among them, ShellCheck and shfmt, hadolint and
  `docker build --check`, REUSE, the workflows, the check of the pnpm
  pin and the Node bound, and the check that `apt.lock.json` is
  `apt.toml`'s. It needs the network, and a running Docker
  daemon logged in to dhi.io.
- `go run ./cmd/divbast-pins` writes the pnpm pin and
  `renovate-bounds.json` from Seerr's `package.json` at `SEERR_COMMIT`;
  `-check` fails when either differs.
- `just fixtures` makes the suite's image files again, in
  `test/fixtures/Containerfile`'s build, never on the host.
- `just archive` and `just scan` write the image as an OCI archive, then
  scan it and the published `:latest`.

The acceptance suite runs every container under the image's own
confinement, on networks with no route out. It starts Seerr on an empty
`/config`, on a `/config` from Seerr's own image and on one from
Overseerr's; checks that it is healthy, that its web UI and API answer,
and that nothing outside `/config` is written; and tests its features
against stand-ins for the services it calls: setup and sign-in with
Jellyfin and with Plex, local sign-in, TMDB's pages, requests reaching
Radarr and Sonarr, every notification agent, the image optimiser on
each image format, the image and avatar caches, the anime list, a
private CA, PostgreSQL with and without TLS, and the time zone and
locales. It also tests the engine's stop, and each way the start
refuses a `/config`.

The recipes that call GitHub, pinact's and zizmor's, read a fine-grained
personal access token from `GITHUB_TOKEN`: divbast/ci's README says
which, and how to pass it.

## AI/LLM Disclosure

This project was developed with significant LLM involvement. Each git commit contains an `Assisted-by:` tag detailing the particular model/tool used.
