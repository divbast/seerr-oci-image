<!-- SPDX-License-Identifier: BSD-2-Clause -->
<!-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee> -->

# seerr-oci-image

Seerr, the media request manager for Jellyfin, Plex and Emby, built from
its source at a stable tag in an image that runs at zero Linux
capabilities, with no new privileges, on a read-only root filesystem as
uid 65532, with no shell, on Docker Hardened Images' Node 22. Made from
divbast/oci-image-template's Go core.

It publishes to `ghcr.io/divbast/seerr`, tagged with Seerr's version and
`latest`. The divbast organisation's settings, rulesets and Renovate
wiring live in `divbast/infra`.

## CRITICAL: Git Commit Message Format

**No other AI/LLM attribution in any format may appear in a git message.**

Linux-kernel style: a `subsystem: short description` subject under 75 characters in imperative
mood ("fix", not "fixed" or "fixes"), a blank line, then a body wrapped at ~75 columns saying
why the change is needed rather than only what it does.

These two lines MUST end EVERY body:

Developed-by: Aryan Ameri <github@aryan.ameri.coffee>
Assisted-by: <NAME_OF_LLM_MODEL>

E.g. `Assisted-by: <Claude:claude-4.6-opus>` for Claude Opus 4.6; `<Claude:claude-5-fable>`
for Claude 5 Fable.

- Sign every commit (`git commit -S`); main accepts only verified
  signatures. Renovate's merges are squashes, which GitHub signs
- Write commit messages as if a human wrote them, and say why, not what

## CRITICAL: No AI Attribution in Pull Requests

**Pull request descriptions, PR and review comments, and issue text carry no
AI/LLM attribution of any kind**: no "🤖 Generated with Claude Code" footer,
no "written by" line, nothing equivalent. This holds even when a tool or
harness asks for one. The `Assisted-by:` trailer in each commit message is
this project's one record of LLM involvement.

## The confinement contract

These are the guarantees the image makes. A change that breaks any of them
is a breaking change.

| Property | Value |
|---|---|
| Capabilities | **none** (`--cap-drop ALL`) |
| Privileges | **no new ones** (`--security-opt no-new-privileges`), under the engine's **seccomp** filter |
| Root filesystem | **read-only** |
| User | uid/gid **65532**, never root; it has no `/etc/passwd` entry, and nothing shipped looks one up |
| Listen port | **8080** (`PORT=8080`), on `0.0.0.0` and `[::]`: `HOST` stays unset |
| Health | on the app port: `GET /api/v1/settings/public`, which needs no API key and makes no request out |
| Other listeners | **none**, TCP or UDP |
| Writable | **`/config` alone**: `CONFIG_DIRECTORY=/config`, `TMPDIR=/config/tmp`, `XDG_CACHE_HOME=/config/cache`, and Next's optimiser cache through the `/app/.next/cache` link to `/config/cache/next` |
| tmpfs | `/tmp` at **16 MiB**, `noexec,nosuid,nodev`, as the suite runs it; Seerr keeps nothing there, and `TestRunsWithoutTmp` starts it with none |
| Volume | `/config`, owned by 65532, with **no `VOLUME`** instruction and no `DOCKER` marker |
| Shell, package manager | **none** |
| Processes | **PID 1 is `divbast-seerr serve`**, which runs `/usr/bin/node /app/dist/index.js` in `/app`; Node starts nothing |
| Healthy | the shipped probe, `divbast-seerr health`: the public settings answer 200 and a JSON object whose `initialized` is a boolean, and Seerr listens on 8080 on **every address** (`/proc/net/tcp6`, `tcp`) |
| HEALTHCHECK | exec form, interval 30 s, timeout 10 s, start period **60 s**, 3 retries. **Podman does not read it**: pass `--health-cmd '["/usr/local/bin/divbast-seerr","health"]'` and `--health-start-period 60s` |
| Stop | SIGTERM or SIGINT to PID 1 becomes **one SIGTERM to Node**, which exits at once; a stop PID 1 forwarded exits **0**; past **`StopBound`, 5 s**, PID 1 kills Node and exits **137** |

- **Seerr's code is never patched.** Node has no stop handler, so a stop
  ends it at once, as outside a container; what that cuts (a settings
  write, the anime-list download, an image-cache file, log lines) stays as
  upstream has it. When Node exits on its own (a start-up error, the port
  taken, a failed settings migration, which upstream exits 0 for), PID 1
  exits with Node's code and never restarts Seerr. PID 1 reaps every
  orphan. A stop before Node starts, or after it ends, exits 0
- **`serve` writes no Seerr setting.** It refuses a `PORT` other than
  8080, a `/config` that is missing or has nothing mounted on it (read
  from `/proc/self/mountinfo`), and a `/config` 65532 cannot write; then,
  with access(2), each entry Seerr writes that already exists
  (`settings.json`, `settings.old.json`, which Seerr's settings
  migrator writes at every start, `settings.json.tmp`, `db/` and its
  three SQLite files, `logs/` and every entry in it, the image caches,
  `cache/next`, `anime-list.xml`, `tmp/`),
  so a carried-over `/config` whose top folder alone is 65532's stops at
  once with one line naming the path and the `chown` to run. It creates
  `/config/tmp` and `/config/cache/next`, empties `/config/tmp`, replaces
  `NODE_ENV`, `CONFIG_DIRECTORY`, `PORT`, `TMPDIR` and `XDG_CACHE_HOME`,
  and passes every other variable on unchanged (`TZ`, `DB_*`,
  `NODE_EXTRA_CA_CERTS`, `NODE_OPTIONS`)
- **Health never calls plain `/api/v1/status`**, which asks GitHub with no
  timeout. Seerr listening on loopback alone, as `HOST=127.0.0.1` makes
  it, is a `listen:` line saying to leave `HOST` unset; it follows no
  redirect
- **The commit tag is the release commit.** `COMMIT_TAG` in `next
  build`'s environment and `/app/committag.json` must be the same, or
  every user gets Seerr's "updated, reload" modal; the UI's version check
  stays upstream's (`main.versionCheck`, on by default), which the README
  says how to turn off
- **Nothing may add a shell or a package manager to the final image**

### Measured facts

Each was measured on the built image, under the contract's confinement,
on arm64, under Docker and rootless Podman:

- First start to healthy: 2 to 12 s, the most with the suite's other
  containers starting beside it; about 3 s alone. Seerr asks nothing
  outside before it listens unless its HTTP proxy is set, so a network
  with no route out does not slow it. 60 s is five times the most, and
  what upstream's Helm chart waits
- Stops, 20 a run: PID 1 exited at most 0.4 s after the stop under
  Docker, 0.9 s under rootless Podman; about 30 ms alone. `StopBound`,
  5 s, leaves five times that, and 5 s under the engines' 10 s default.
  `TestDockerStop` proves a stop by its exit, 0, which PID 1 gives only
  when Node ended on the SIGTERM before `StopBound`, and by the next
  start; the engine's time is logged, and bounded only at 30 s against a
  hang, since Docker's record of an exit lags under load
- A `/config` that is uid 1000's, as upstream's image leaves it: exit 1,
  one line, Seerr never started, and no restart. PID 1 refuses within
  milliseconds, as Podman records it; Docker's record of the exit lagged
  by up to 5.5 s under the suite's load, so the suite checks a refusal by
  what happens, with only a 30 s bound against a hang

## The rules the build keeps

- **Every stage is a Docker Hardened Image, by digest**, verified by
  `divbast-verify-images` before anything builds, and every apt package a
  stage installs is DHI's: the toolchain stage deletes Debian's sources
  first. The packages are `apt.toml`'s roots, `name=version`, per stage;
  divbast/ci's `divbast-apt-lock` resolves them for amd64 and arm64 into
  `apt.lock.json`, every dependency at its exact build and with its
  `.deb`'s sha256, and each stage installs or downloads exactly that list
  with ci's `apt-locked`, from the build context `divbast-ci`. The
  headers package `nodejs-22-dev` has no version in `apt.toml`:
  `match_installed` takes it from the `-dev` image's own `nodejs-22`, and
  the build still checks the two are one release. The runtime's own
  `ca-certificates` names `openssl` and `debconf`, which it does not ship:
  the `runtimelibs` stage's `allow_unmet` counts those two as installed
  while the lock is resolved, as its `apt-get check` already accepts.
  `just lint` runs `divbast-apt-lock -check`
- **Seerr is fetched by commit**, and the tag `v${SEERR_VERSION}`,
  peeled, must still name it. Seerr's tags are lightweight and its
  commits unsigned. `SEERR_VERSION` and `SEERR_COMMIT` stay adjacent and
  in that order: Renovate's regex reads them so
- **pnpm is exactly the release Seerr's `packageManager` names**, from
  the npm registry tarball, checked by `PNPM_SHA512` with `sha512sum`
  (ADD's `--checksum` takes only a sha256), run by the image's Node.
  Never corepack, never `npx`. `go run ./cmd/divbast-pins` writes
  `PNPM_VERSION` and `PNPM_SHA512`, adjacent and in that order, from
  `package.json` at `SEERR_COMMIT` and the registry's `dist.integrity`;
  it runs as the Seerr pull request's post-upgrade task, and `just lint`
  runs it with `-check`. No Renovate manager reads the pair, so pnpm
  never moves alone. pnpm must also never fetch another pnpm: pnpm 10
  reads `npm_config_manage_package_manager_versions=false` and
  `npm_config_package_manager_strict_version=true`, pnpm 11 and later
  `pnpm_config_pm_on_fail=error`. The toolchain sets all three, and
  `build/containerfile_test.go` fails unless the pinned major's own are
  set: a major `pnpmRefusals` does not list fails until its settings are
  read and added
- **No lifecycle script runs.** `pnpm fetch` and the offline `pnpm
  install` both run `--frozen-lockfile --ignore-scripts
  --ignore-pnpmfile`, with `NEXT_TELEMETRY_DISABLED=1`,
  `CYPRESS_INSTALL_BINARY=0` and `NEXT_DISABLE_SWC_WASM=1` in every
  stage that runs pnpm or Next. sqlite3 holding a binary after the
  install fails the build: a script ran. `next build` runs with no
  network, and a `next-swc-fallback` download fails it
- **The three native modules are built from source, offline**, with the
  lockfile's node-gyp against the toolchain's `nodejs-<major>-dev`
  headers (`--nodedir=/usr`), which must be the image's own Node release:
  bcrypt, its `prebuilds/` deleted; sqlite3 against DHI's
  `libsqlite3-dev` (`--sqlite=/usr`), its bundled `deps/` deleted, and
  `libsqlite3-0` unpacked into the runtime, the same release; sharp
  against the libvips carrier (`SHARP_FORCE_GLOBAL_LIBVIPS`,
  `PKG_CONFIG_LIBDIR` the carrier's alone, RUNPATH
  `/usr/local/lib/libvips`), every `@img/sharp-*` package deleted
- **The checks on them, each a bash script in `build/` with a Go test
  that sees each way it fails fail:**
  - `check-libvips-version.sh`: the carrier's libvips is at or above
    sharp's `config.libvips`, before sharp builds;
  - `check-native.sh`: the only native code under `/app` is the three
    modules, each once, where its package loads it; any other `.node`,
    ELF file, `prebuilds/`, `@img/sharp-*` or build leftover fails;
  - `check-sharp-links.sh`: sharp's module needs only libvips-cpp,
    libvips and the C and C++ runtimes, through RUNPATH, never RPATH,
    and has one GLib, the carrier's, which a second would break;
  - `check-links.sh`: every link under `node_modules` and
    `.next/node_modules` resolves, inside `/app`;
  - `check-runtime.sh`: in a chroot of the final tree, the runtime's own
    loader finds every library each ELF file under `/app` needs, in the
    runtime's directories or `/usr/local/lib/libvips` alone;
  - `check-committag.sh`: every commit tag baked into the bundles is
    `committag.json`'s, and there is at least one.

  The native and runtimecheck stages then load each module in the
  toolchain's Node and in the runtime's: sharp reports the carrier's
  libvips and makes a WebP of a PNG, bcrypt checks a password, sqlite3
  reports DHI's SQLite. The runtime's Node must report every version the
  toolchain's did
- **The libvips carrier is `ghcr.io/divbast/libvips:seerr`, by digest**,
  in the one `COPY --from=` that names it. `divbast-verify-images` checks
  its attestation by native-tools' `build.yml` on main. Its digest moves
  by Renovate's dockerfile manager. The image copies the carrier's **whole
  `/lib`**, every file and soname link but the `.pc` files, to
  `/usr/local/lib/libvips`: libvips links some of DHI's shared image
  libraries, which the carrier ships beside it, so never pick files from
  it. A change to what libvips is built with is native-tools'. The
  carrier's notices go to `/usr/local/share/doc/libvips`, and its SBOM
  components into the image's
- **The runtime tree is pruned as upstream's image is**: `pnpm prune
  --prod` offline, then upstream's own exclude list, what upstream's
  `.dockerignore` keeps out (`TestDockerignoreDropped` fails when that
  file changes), the musl builds, `@next/swc-*`, `@swc/core*`,
  `ts-node` and `typescript`. `/app/LICENSE` stays. `/app` and the
  libraries are root's, directories 0755 and files 0644
- **The SBOM is written from the lockfile, the ARGs and the carrier's
  records**: Seerr by its commit, each native module by the npm tarball
  and sha512 the lockfile locks, and the carrier's components as written,
  with only a `path` added. The label is `io.github.divbast.scan.sboms`
- **hadolint forgets a stage's `SHELL` when an `ARG` or `COPY` comes
  between it and the `RUN`**: each stage puts `SHELL` right before its
  first `RUN`

## Node's major, and pnpm's settings file

- **Node moves only to an even major the pinned Seerr's `engines.node`
  admits** (`.npmrc` sets engine-strict). `go run ./cmd/divbast-pins`
  writes `renovate-bounds.json`, a Renovate preset that `renovate.json`
  extends from `main`: one rule holding `dhi.io/node`, runtime and
  `-dev`, to a regex of those majors, `/^22\./` at v3.5.2.
  It reads `^X.Y.Z`, `>=X.Y.Z`, `X.Y.Z` and `X.x` joined by `||`, takes
  even majors alone, and any `>=` gives every even major; any other form,
  or no even major, is an error. It runs in each Seerr PR, so the bound
  moves with the release, and takes effect once that PR merges. No rule
  in `renovate.json` may set these packages' `allowedVersions`: a later
  rule replaces the preset's. `test/upstream`'s `TestNodeMajorInEngines`
  fails when the toolchain's major is not admitted
- **The Node headers package has no pin of its own.** Its name carries
  the major (`nodejs-22-dev`), which a Renovate update cannot change, so
  the toolchain reads both from the `-dev` image: the major from `node
  --version`, the release from that major's `nodejs-<major>` package,
  which must be that version, then installs
  `nodejs-<major>-dev=<release>` and checks it got that release. The
  image's digest pins the headers, and a Node major PR is the two images
  alone. Never pin it on a line of its own again
- **`pnpm-workspace.yaml` is read key by key.** Seerr has none at
  v3.5.2; its pnpm 11 branch has one. `test/upstream` lets through
  `overrides` and `engineStrict`, and the build lists, `allowBuilds` and
  `onlyBuiltDependencies`, only when they are exactly the five packages
  the build knows, which `TestNoNewLifecycleNeeds` also checks in
  `package.json`'s `pnpm.onlyBuiltDependencies`. It fails on
  `configDependencies`, any pnpmfile or hook setting, a changed list,
  any other key, and text it cannot parse. A Seerr that needs a new key
  needs it read, and added to `safeKeys` with why it is harmless, in that
  Seerr's PR. A `.pnpmfile.cjs` fails too
- **`.npmrc` is read key by key too**, since `pnpm fetch` reads it with
  the network on: `engine-strict` alone is let through (`npmrcSafe`).
  Scripts, registries and their credentials, pnpmfiles, another pnpm, a
  section, an unreadable line and any unknown key fail, by name

## Dependency updates

**Every pin is read by a Renovate manager and moves as one clean
update**, the version and its commit or digest together, stable only,
each rule proven by a lookup. The only pins Renovate leaves alone are
the fixtures' (below). A pin that cannot be made to update cleanly is a
stop, not a hand-moved exception.

Renovate, through divbast/ci's `renovate.yml`, opens a PR for each new
input and, once every check passes, adds it to main's merge queue, which
tests it on top of main and merges it, while `SEERR_AUTOMERGE` is
`enabled`:

- Seerr's GitHub releases, stable only (`ignoreUnstable`, and a
  versioning that reads `vX.Y.Z` alone, so `preview-*` and
  `v2.7.3-deprecated` never match), with the commit, under
  the prefix `seerr:`, and `go run ./cmd/divbast-pins` as its post-upgrade
  task;
- the DHI Node runtime and `-dev` images, within `renovate-bounds.json`'s
  majors, the headers package following the `-dev` image, in the group
  `DHI images and packages`, with the build stages' DHI packages and the
  index date below, since the images carry roots `apt.toml` pins;
- the libvips carrier's digest;
- the build stages' DHI packages, `libsqlite3-0` among them, in that
  group, from divbast/renovate-config's manager over `apt.toml`;
- DHI's index date in `apt.toml`, at most daily, in that group. Every change to
  `apt.toml`, this and the images' included, runs
  `go run ./cmd/divbast-ci-checkout` and
  `go -C .ci run ./cmd/divbast-apt-lock -C ..`, so `apt.lock.json` moves
  in the same PR. `cmd/divbast-ci-checkout/main.go` is a byte-for-byte
  copy of ci's, which `go-lint` checks;
- the probe stage's DHI Go image, `mise.toml`, the workflows' ci pin,
  whose PR runs `go mod tidy` and `go -C test mod tidy` too (below, "Two
  Go modules");
- the root `go.mod`, today a new Go minor on its `go` line. That PR runs
  `go run ./cmd/divbast-ci-checkout`, then `go mod tidy` and
  `go -C test mod tidy`; a major runs none of them, and a person makes it;
- the suite's PostgreSQL, `test/acceptance/testdata/images.Dockerfile`,
  held below 19, the major Seerr's `compose.postgres.yaml` runs at the
  pinned release: lift it when a stable Seerr moves that file.

**Never commit a file named `package.json`**: Renovate's npm manager
reads one wherever it is, and its `packageManager` would give a PR for
pnpm alone. `cmd/divbast-pins`'s fixture is `seerr-package.json` for
that reason.

**A Renovate change is proven by a local-platform lookup**, ci's pinned
Renovate image, `RENOVATE_PLATFORM=local`, `--dry-run=lookup`, with
divbast/renovate-config's presets inlined ahead of this repository's
rules, since a preset is read from the default branch, and older scratch
pins where an update must show: RED before the change, GREEN after.

## The acceptance suite and its fixtures

- **The suite is Go, on divbast/ci's harness**, in `test/acceptance`, one
  topic per file, in the `test` module (below). Every Seerr runs under
  `harness.Contract("16m")`, the exact confinement the contract claims,
  but `TestRunsWithoutTmp`'s, with no tmpfs, and the refusals that need
  another `/config`; each on a network made `internal`, with no route out
  and no published port: requests go from inside, through the image's own
  Node. The API key, session cookies and every password a test makes are
  hidden from all output by the test's redactor, before anything is
  printed
- **The fakes are one static Go binary**, `test/acceptance/fakes`, on the
  standard library alone, built through the harness's probe build and run
  from the image under test, under the contract, since CI's test jobs
  pull nothing they are not given. They answer as TMDB, plex.tv, GitHub,
  `raw.githubusercontent.com`, Jellyfin, Plex, Radarr, Sonarr, SMTP and
  each notification service, over HTTPS on 443 under a CA of their own
  where Seerr hard-codes the name. TMDB's answers are written to TMDB's
  shapes, never recorded from it
- **A Seerr whose error log a test checks must trust the fakes' CA**:
  start it with `startTrusting`, which sets `NODE_EXTRA_CA_CERTS`.
  Seerr's media-server scan runs every 5 minutes and fetches the anime
  list over HTTPS; a Seerr that does not trust the fakes logs an error
  for it, and the check fails at a 5-minute boundary
- **Podman reports an ended container `stopped` before its cleanup makes
  it `exited`**: a test that asserts `exited` polls for it, up to
  `cleanupWithin`, 10 s
- **A log check first waits for Seerr's ready line**, so an empty log
  never passes a check that a line is absent
- **`test/upstream`** runs at lint time, not against an image: it reads
  `package.json`, `pnpm-workspace.yaml`, `.pnpmfile.cjs`, `.npmrc` and
  `.dockerignore` from GitHub at `SEERR_COMMIT`, through
  `internal/seerrsrc`, as `divbast-pins` does: from the raw file service,
  or, when that fails three times, the API, which needs `GITHUB_TOKEN`
- **The fixtures are committed, and their pins never move on their
  own.** `test/fixtures/Containerfile`, which `just fixtures` builds into
  `test/fixtures/images`, never on the host, pins its DHI Go image and
  packages; `test/acceptance/testdata/carried-over/make-fixtures.sh`
  pins upstream's Seerr image and Overseerr's by digest. They record what
  made the committed files, which nothing in CI runs or builds, and move
  only when the fixtures are made again, by hand. A disabled packageRule
  over both folders keeps Renovate off them; it is a packageRule, not an
  `ignorePaths` entry, so Renovate still reads the Containerfile and
  lists its pins

## Where the shared parts live

- **divbast/ci**, checked out by `just setup` into `.ci/` at the one commit
  every workflow pins: the reusable workflows, the recipes the justfile
  imports, the Go tools in `.ci/bin/` (`divbast-verify-images`,
  `divbast-scan`, `divbast-testcount` and the rest), the acceptance
  `harness` and the `contract` suite, `go/golangci.yml`, and the package
  `supervise`, which PID 1 is built with
- **divbast/native-tools**, the libvips carrier
- **divbast/renovate-config**, the presets `renovate.json` extends, beside
  this repository's own managers and rules
- **divbast/infra**, the repository's settings, rulesets, `renovate`
  environment, `SEERR_AUTOMERGE`, and the DHI login

## Key commands

- `just setup`: divbast/ci into `.ci/`, then the toolchain from `mise.toml`
- `just build`: the image, `localhost/seerr:dev`. It does not verify the
  images it builds from; `just ci-tools && .ci/bin/divbast-verify-images`
  does, with `DHI_USERNAME` and `DHI_TOKEN` set
- `just acceptance`, `just test`: the suite, under `ENGINE`, through
  `divbast-testcount`. One test:
  `ENGINE=docker IMAGE=localhost/seerr:dev mise exec -- go -C test test
  -run TestDockerStop ./acceptance/`
- `just lint`: every lint gate, both Go modules, `test/upstream`, and
  `divbast-pins -check`. Needs the network, and Docker logged in to dhi.io, for
  `docker build --check`
- `just fixtures`: the image fixtures again, by hand
- `just archive`, `just scan`: the image as an OCI archive, then
  `divbast-scan` over it and the published `:latest`
- `go run ./cmd/divbast-pins`: the pnpm pin and `renovate-bounds.json`
  from Seerr's `package.json`
- `go -C .ci run ./cmd/divbast-apt-lock -C ..`, with `DHI_USERNAME` and
  `DHI_TOKEN` set and Docker running: `apt.lock.json` from `apt.toml`
- `just ci`: every gate, locally. Run this before committing

## Code quality

- All linter gates are enforced as errors. Any suppression needs a
  justification beside it
- **Go is modern and idiomatic**, under ci's `go/golangci.yml`, on the
  standard library, and, in the image's own command, ci's `supervise`,
  which itself imports nothing else. A check inside a Containerfile stage stays
  bash, under ShellCheck `enable=all`, shfmt and `set -euo pipefail`,
  with a Go test that runs it against fixtures
- **Two Go modules.** The root module is the image's own code, `build`,
  `cmd/divbast-pins` and `cmd/divbast-ci-checkout`. It imports **one
  package of divbast/ci's, `supervise`**, in `internal/program`, and
  replaces divbast/ci with `./.ci`; the Containerfile copies ci's `go.mod`
  and `supervise/` there, and nothing else of ci, so any other package of
  ci's fails the build. `cmd/divbast-ci-checkout` **never imports
  divbast/ci**: Renovate, whose clone has no `.ci`, runs it to get one.
  `test/go.mod` is everything under `test/`: it replaces divbast/ci with
  `../.ci` and the root module with `../`, whose `internal/program` the
  suite imports. All other code that imports divbast/ci goes under
  `test/`. `renovate.json` lists `test/go.mod` in `ignorePaths` (the
  presets' list restated), and after each Go update of the root module,
  but a major, and each move of ci's pin, runs
  `go run ./cmd/divbast-ci-checkout`, then `go mod tidy` and, last,
  `go -C test mod tidy`. ci's `go-lint`, `go-test` and `acceptance` cover
  both modules
- A test that has never failed proves nothing: when adding one, break what
  it guards and watch it fail
- REUSE-compliant SPDX headers on every file. This repository is
  **BSD-2-Clause**; Seerr keeps its MIT licence. The image's licences
  label lists what it ships: this repository's, divbast/ci's
  `supervise`'s, Seerr's, every npm package's that names an SPDX licence,
  and the carrier's components'.
  Which file carries which licence is left to REUSE and each package's
  own files, never a table
