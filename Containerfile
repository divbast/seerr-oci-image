# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# Seerr, at a stable tag: Renovate moves these two in one PR, from
# Seerr's GitHub releases, and its regex needs them adjacent and in this
# order. The version, without upstream's leading v, tags the image
# (app-publish.yml reads it from this line, by the name build.yml gives as
# version-arg). The commit is what the tag names: the fetch stage checks
# out the commit and checks the tag still names it, the build bakes it in
# as Seerr's commit tag, and go run ./cmd/divbast-pins and test/upstream
# read Seerr's files at it. Seerr's tags are lightweight and its commits
# unsigned, so the commit pin is the whole check.
ARG SEERR_VERSION=3.5.2
ARG SEERR_COMMIT=18a90b4ed962cc56abc9087e305da5c18a3c7275
# The pnpm Seerr's package.json names in packageManager, exactly, as its
# own release builds with: its tarball from the npm registry, checked by
# the sha512 the registry gives as its dist.integrity, in hex. go run
# ./cmd/divbast-pins writes both from the package.json at SEERR_COMMIT,
# in the PR that moves Seerr, and nothing else moves them. Never corepack,
# which would fetch pnpm by itself.
ARG PNPM_VERSION=10.24.0
ARG PNPM_SHA512=01ff8ae71b4419903b65c60fb2dc9d34cf8bb6e06d03bde112ef38f7a34d6904c424ba66bea5cdcf12890230bf39f9580473140ed9c946fef328b6e5238a345a
# The runtime: Docker Hardened Images' Node 22, with no shell and no
# package manager. It is the toolchain's Node release, whose headers the
# native modules are built against: Renovate moves the two in one PR, and
# build/containerfile_test.go fails if they differ. CI verifies its
# signature by Docker before anything is built, as it does every stage's
# image below.
ARG RUNTIME_IMAGE=dhi.io/node:22.24.0-debian13@sha256:2ac174d23a1a3a804c2f1dd82ef87a291259f4162a584346d2c436f73960c05f

FROM ${RUNTIME_IMAGE} AS runtime

# The tools every Seerr stage below uses, on Docker Hardened Images' Node,
# at a major Seerr's package.json admits in engines.node, which
# test/upstream checks; Renovate holds it there, through
# renovate-bounds.json. The packages come from DHI's own repository
# alone: Debian's sources are deleted first, so apt takes nothing DHI does
# not build, and fails on anything it lacks rather than falling back. They
# are apt.toml's toolchain stage, installed by ci's apt-locked at exactly
# the builds apt.lock.json locks for the architecture, every dependency
# included, and nothing more: divbast-apt-lock resolves the lock, and
# Renovate moves apt.toml and regenerates it. python3, make, g++ and
# pkgconf are what node-gyp builds the native modules with; libsqlite3-dev
# is the SQLite sqlite3 builds against. nodejs-<major>-dev holds the
# headers of the image's own Node, so node-gyp downloads none. Its version
# is not pinned in apt.toml: match_installed gives it the version of the
# image's own nodejs-<major> package, which DHI publishes with it, so the
# digest that pins the image pins the headers too. The build checks the
# headers installed are that release.
#
# pnpm is run by the image's Node from its unpacked tarball, checked first
# against PNPM_SHA512 with sha512sum: ADD's own --checksum compares only a
# sha256, which the registry does not give. The image has no gzip, so
# python3 unpacks it. Seerr's own scripts run pnpm by name, so
# /usr/local/bin/pnpm links to it, which its first line runs with node.
FROM dhi.io/node:22.24.0-debian13-dev@sha256:cba6e9feef00c7eec0574365f7bf53a017ea5d57c8ea8238e869cbf11460b6ec AS toolchain
ARG PNPM_VERSION
ARG PNPM_SHA512
ARG TARGETARCH
# divbast-ci is the named build context ci's builds pass, which hadolint cannot know
# hadolint ignore=DL3022
COPY --from=divbast-ci share/apt-lock/apt-locked /usr/local/bin/
COPY apt.lock.json /tmp/
ADD https://registry.npmjs.org/pnpm/-/pnpm-${PNPM_VERSION}.tgz /tmp/pnpm.tgz
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN rm /etc/apt/sources.list.d/debian.sources \
    && nodever=$(node --version) \
    && if [[ ! "${nodever}" =~ ^v([0-9]+)\.[0-9]+\.[0-9]+$ ]]; then \
        echo "ERROR: the image's node --version is ${nodever}, not vX.Y.Z" >&2; \
        exit 1; \
    fi \
    && major="${BASH_REMATCH[1]}" \
    && node=$(dpkg-query --show --showformat='${Version}' "nodejs-${major}") \
    && if [[ "${node}" != "${nodever#v}-"* ]]; then \
        echo "ERROR: the image's node is ${nodever}, and its nodejs-${major} package ${node}" >&2; \
        exit 1; \
    fi \
    && apt-locked install toolchain \
    && rm -rf /var/lib/apt/lists/* \
    && headers=$(dpkg-query --show --showformat='${Version}' "nodejs-${major}-dev") \
    && if [[ "${node}" != "${headers}" ]]; then \
        echo "ERROR: the image's Node is ${node} and nodejs-${major}-dev ${headers}: node-gyp must build against the headers of the Node that loads the modules" >&2; \
        exit 1; \
    fi \
    && echo "${PNPM_SHA512}  /tmp/pnpm.tgz" | sha512sum -c --quiet - \
    && python3 -I -c 'import sys, tarfile; tarfile.open(sys.argv[1]).extractall(sys.argv[2], filter="data")' /tmp/pnpm.tgz /tmp/pnpm \
    && mv /tmp/pnpm/package /opt/pnpm \
    && rm -rf /tmp/pnpm /tmp/pnpm.tgz \
    && install -d /usr/local/bin \
    && ln -s /opt/pnpm/bin/pnpm.cjs /usr/local/bin/pnpm \
    && version=$(pnpm --version) \
    && if [[ "${version}" != "${PNPM_VERSION}" ]]; then \
        echo "ERROR: the pnpm tarball says it is ${version}, not ${PNPM_VERSION}" >&2; \
        exit 1; \
    fi
# Every stage that runs pnpm or Next: no telemetry sent, no Cypress binary
# fetched, and no WebAssembly SWC fetched in place of the native one. And
# pnpm never fetches another pnpm: by default it downloads and runs the
# release packageManager names when that is not itself, checked against
# nothing this file pins. With that off, pnpm would run on as itself and
# say nothing, so the strict version check makes a packageManager that is
# not PNPM_VERSION fail instead. pnpm 10 reads those two settings; pnpm 11
# replaced both with pmOnFail, which it reads from pnpm_config_ variables
# and not npm_config_ ones, and whose error is the same refusal. Each
# ignores the other's, so all three are set, and build/containerfile_test.go
# fails unless the pinned major's own are.
ENV NEXT_TELEMETRY_DISABLED=1 \
    CYPRESS_INSTALL_BINARY=0 \
    NEXT_DISABLE_SWC_WASM=1 \
    npm_config_manage_package_manager_versions=false \
    npm_config_package_manager_strict_version=true \
    pnpm_config_pm_on_fail=error

# The one system library the runtime needs beyond its own: DHI's
# libsqlite3-0, which sqlite3 is built against and links. It is a pinned
# .deb, locked by apt.toml's runtimelibs stage and downloaded by ci's
# apt-locked, unpacked into /out, as Bazarr's and Calibre's runtime libraries
# are: a runtime has no dpkg to install it, so its control file goes to
# /var/lib/dpkg/status.d/libsqlite3-0, as DHI lists the runtime's own
# packages there, and the scanners read it. apt-get check then proves its
# dependencies are met by the runtime's packages: DHI's runtime fails that
# check by itself, as its ca-certificates names openssl and debconf, which
# it does not ship, so the check passes when the package adds no failure
# of its own to the runtime's. No maintainer script runs, and none is
# needed: the library is in the loader's default directory. It must be the
# libsqlite3-0 the toolchain's libsqlite3-dev came with, the SQLite
# sqlite3 was built against. sharp's libraries come from the libvips
# carrier, and the zlib and zstd the carrier's libraries need come with
# the runtime.
FROM toolchain AS runtimelibs
ARG TARGETARCH
COPY --from=runtime /var/lib/dpkg/status.d /runtime/var/lib/dpkg/status.d
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
WORKDIR /tmp/debs
RUN apt-locked download runtimelibs /tmp/debs; \
    install -d /out/var/lib/dpkg/status.d; \
    for deb in /tmp/debs/*.deb; do \
        name=$(dpkg-deb -f "${deb}" Package); \
        if [[ -e "/runtime/var/lib/dpkg/status.d/${name}" ]]; then \
            echo "ERROR: the runtime already ships ${name}" >&2; \
            exit 1; \
        fi; \
        dpkg-deb -x "${deb}" /out; \
        dpkg-deb -f "${deb}" >"/out/var/lib/dpkg/status.d/${name}"; \
    done; \
    status() { \
        for f in "$@"; do \
            sed '1a Status: install ok installed' "${f}"; \
            echo; \
        done; \
    }; \
    status /runtime/var/lib/dpkg/status.d/* >/tmp/status; \
    apt-get check -o Dir::State::status=/tmp/status >/tmp/before 2>&1 || true; \
    status /runtime/var/lib/dpkg/status.d/* /out/var/lib/dpkg/status.d/* >/tmp/status; \
    if ! apt-get check -o Dir::State::status=/tmp/status >/tmp/check 2>&1 && ! cmp -s /tmp/before /tmp/check; then \
        cat /tmp/check >&2; \
        echo "ERROR: a runtime package needs one apt.lock.json does not download: add it to the runtimelibs stage of apt.toml and regenerate the lock" >&2; \
        exit 1; \
    fi; \
    built=$(dpkg-query --show --showformat='${Version}' libsqlite3-0); \
    shipped=$(sed -n 's/^Version: //p' /out/var/lib/dpkg/status.d/libsqlite3-0); \
    if [[ "${built}" != "${shipped}" ]]; then \
        echo "ERROR: sqlite3 is built against libsqlite3 ${built}, and the runtime would load ${shipped}: move libsqlite3-0 and libsqlite3-dev together" >&2; \
        exit 1; \
    fi; \
    rm -rf /out/usr/share/man /out/usr/share/lintian /out/usr/share/bug /out/usr/share/doc-base \
        /tmp/debs/*.deb /tmp/status /tmp/before /tmp/check /var/lib/apt/lists/*; \
    echo "$(find /out/var/lib/dpkg/status.d -type f | wc -l) packages unpacked"

# Seerr's tree, at the path it has in the runtime: the commit fetched by
# its hash, which git checks, and the tag asked for separately, peeled, so
# that a tag moved upstream fails the build instead of shipping a commit no
# release names; Seerr's tags are lightweight, so the tag names the commit
# itself. The fetch and the tag lookup each get three retries, 10s, 30s
# and 90s apart, so one dropped connection does not cost the daily slot.
# .git goes once checked.
FROM toolchain AS fetch
ARG SEERR_VERSION
ARG SEERR_COMMIT
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN retry() { \
        for delay in 10 30 90; do "$@" && return 0; sleep "${delay}"; done; \
        "$@"; \
    }; \
    git init -q /app; \
    git -C /app remote add origin https://github.com/seerr-team/seerr.git; \
    retry git -C /app fetch -q --depth 1 origin "${SEERR_COMMIT}"; \
    git -C /app checkout -q --detach FETCH_HEAD; \
    head=$(git -C /app rev-parse HEAD); \
    test "${head}" = "${SEERR_COMMIT}"; \
    retry git -C /app ls-remote origin \
        "refs/tags/v${SEERR_VERSION}" "refs/tags/v${SEERR_VERSION}^{}" >/tmp/tag; \
    tagged=$(awk -v tag="refs/tags/v${SEERR_VERSION}" \
        '$2 == tag "^{}" { peeled = $1 } $2 == tag { plain = $1 } END { print (peeled != "" ? peeled : plain) }' /tmp/tag); \
    if [[ "${tagged}" != "${SEERR_COMMIT}" ]]; then \
        echo "tag v${SEERR_VERSION} names '${tagged}', the Containerfile pins ${SEERR_COMMIT}" >&2; \
        exit 1; \
    fi; \
    rm -rf /app/.git /tmp/tag

# Every dependency pnpm-lock.yaml locks, development ones included, since
# the build needs them. pnpm fetch downloads each tarball into the store
# from the lockfile alone, and checks each against the sha512 the lockfile
# gives it. Then, with no network at all, pnpm install links node_modules
# from that store, refusing a lockfile that does not match package.json.
# --ignore-scripts keeps every lifecycle script from running, on both:
# pnpm fetch also unpacks the packages into node_modules/.pnpm, and runs
# the install scripts of those package.json lets build. Seerr's own
# preinstall would fetch an unpinned only-allow with npx, and its prepare
# and postinstall set up git hooks and turn telemetry off, none of which
# the build needs; the packages' own fetch prebuilt binaries with no hash
# check, sqlite3's from GitHub. The native modules are built from source
# instead. --ignore-pnpmfile keeps pnpm from loading a .pnpmfile.cjs, whose
# hooks would run with the network on; Seerr has none, and test/upstream
# fails if one appears, and on any pnpm-workspace.yaml setting it does not
# know to be safe. sqlite3's package carries no binary, so one there means
# an install script ran.
FROM toolchain AS deps
COPY --from=fetch /app /app
WORKDIR /app
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN retry() { \
        for delay in 10 30 90; do "$@" && return 0; sleep "${delay}"; done; \
        "$@"; \
    }; \
    retry node /opt/pnpm/bin/pnpm.cjs fetch --frozen-lockfile --ignore-scripts --ignore-pnpmfile --store-dir /pnpm/store
RUN --network=none node /opt/pnpm/bin/pnpm.cjs install --offline --frozen-lockfile --ignore-scripts --ignore-pnpmfile --store-dir /pnpm/store \
    && sqlite3=$(find node_modules/.pnpm -mindepth 3 -maxdepth 3 -path '*/node_modules/sqlite3' -type d) \
    && test -n "${sqlite3}" \
    && built=$(find "${sqlite3}" -name '*.node') \
    && if [[ -n "${built}" ]]; then \
        echo "ERROR: an install script ran: sqlite3 has a binary, ${built}" >&2; \
        exit 1; \
    fi

# Seerr's build, with no network: next build, Turbopack's, writes .next,
# and tsc the server into dist. COMMIT_TAG is the commit, which Next bakes
# into the client as the commit tag its update check compares with the
# server's, read from committag.json: the two must be the same, or every
# user is told Seerr was updated. Next must have built with its native
# SWC, never the one it downloads when that is missing, with no hash
# check, into next-swc-fallback. build/check-committag.sh then checks the
# tag the bundles carry is committag.json's.
FROM deps AS build
ARG SEERR_COMMIT
COPY build/check-committag.sh /usr/local/bin/check-committag
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN --network=none COMMIT_TAG="${SEERR_COMMIT}" node /opt/pnpm/bin/pnpm.cjs build \
    && test -f dist/index.js \
    && test -f .next/BUILD_ID \
    && if [[ -e node_modules/next/next-swc-fallback ]]; then \
        echo "ERROR: next build downloaded an SWC into node_modules/next/next-swc-fallback" >&2; \
        exit 1; \
    fi \
    && printf '{"commitTag": "%s"}\n' "${SEERR_COMMIT}" >committag.json \
    && check-committag /app

# Seerr's three native modules, built from source with no network, by the
# node-gyp Seerr's lockfile gives it, against the headers of the image's
# own Node (--nodedir=/usr), so node-gyp downloads none:
#   - bcrypt, from its own sources; its prebuilt modules, in prebuilds/,
#     are deleted;
#   - sqlite3, against DHI's libsqlite3 (--sqlite=/usr, which its
#     binding.gyp reads as the prefix of the include and lib directories);
#     its bundled SQLite, in deps/, is deleted;
#   - sharp, against libvips from divbast's carrier, by tag and digest:
#     its global-libvips build (SHARP_FORCE_GLOBAL_LIBVIPS), which reads
#     the carrier's vips-cpp.pc and glib-2.0.pc, with RUNPATH
#     /usr/local/lib/libvips, where the runtime holds the carrier's /lib.
#     PKG_CONFIG_LIBDIR makes the carrier's the only directory pkg-config
#     reads, but sharp's binding.gyp puts pkg-config's own built-in
#     directories ahead of it: so the build first fails if any of those
#     holds a .pc of the carrier's names, which would be read instead.
#     It goes where sharp's loader looks first,
#     src/build/Release/sharp-<platform>-<version>.node, and every
#     @img/sharp-* package, sharp's prebuilt modules and libvips, is
#     deleted. build/check-libvips-version.sh first fails a sharp that
#     needs a newer libvips than the carrier's. The carrier, whole, stays
#     at /opt/libvips, for the runtime to copy its /lib from. Of each
#     build directory only the module is kept, and what node-gyp writes
#     of node-addon-api outside it, under the package, is deleted.
FROM build AS native
COPY --from=ghcr.io/divbast/libvips:seerr@sha256:9d25a2ae4a9a2507094a154226b4503c123b096a3b81d5625afff9ee555fbb1f / /opt/libvips/
COPY build/check-libvips-version.sh /usr/local/bin/check-libvips-version
COPY build/check-native.sh /usr/local/bin/check-native
COPY build/check-sharp-links.sh /usr/local/bin/check-sharp-links
COPY build/check-links.sh /usr/local/bin/check-links
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN --network=none gyp=(node /app/node_modules/node-gyp/bin/node-gyp.js rebuild --nodedir=/usr --jobs=max); \
    keep() { \
        mv "${1}/Release/${2}" "/tmp/${2}"; \
        rm -rf "${1}"; \
        install -d "${1}/Release"; \
        mv "/tmp/${2}" "${1}/Release/${2}"; \
        find "${3}" -mindepth 1 -maxdepth 2 -type d -name 'node-addon-api@*' -prune -exec rm -rf {} +; \
    }; \
    bcrypt=$(realpath node_modules/bcrypt); \
    sqlite3=$(realpath node_modules/sqlite3); \
    sharp=$(realpath node_modules/sharp); \
    check-libvips-version "${sharp}/package.json" /opt/libvips/lib/pkgconfig/vips.pc; \
    "${gyp[@]}" --directory="${bcrypt}"; \
    keep "${bcrypt}/build" bcrypt_lib.node "${bcrypt}"; \
    rm -rf "${bcrypt}/prebuilds"; \
    "${gyp[@]}" --directory="${sqlite3}" --sqlite=/usr; \
    keep "${sqlite3}/build" node_sqlite3.node "${sqlite3}"; \
    rm -rf "${sqlite3}/deps"; \
    for pc in vips vips-cpp glib-2.0; do \
        if pkg-config --exists "${pc}"; then \
            echo "ERROR: the toolchain has a ${pc}.pc of its own, which sharp's build would read ahead of the carrier's" >&2; \
            exit 1; \
        fi; \
    done; \
    PKG_CONFIG_LIBDIR=/opt/libvips/lib/pkgconfig SHARP_FORCE_GLOBAL_LIBVIPS=1 \
        LDFLAGS=-Wl,-rpath,/usr/local/lib/libvips "${gyp[@]}" --directory="${sharp}/src"; \
    module=$(basename "${sharp}"/src/build/Release/sharp-*.node); \
    keep "${sharp}/src/build" "${module}" "${sharp}"

# The runtime tree, pruned as upstream's image prunes it, with no network:
#   - pnpm prune --prod drops the development dependencies the build
#     needed, as upstream's image holds only a production install;
#   - then upstream's list: @next/swc, only for next build; @swc/core,
#     ts-node and typescript, which typeorm lists as optional peers and
#     Seerr never loads; the parts of ace-builds, country-flag-icons and
#     @heroicons Seerr never imports; every source map, in node_modules
#     and in .next; .next/cache, the build's own; src and server, the
#     sources dist and .next were built from;
#   - what upstream's .dockerignore keeps out of its image, none of
#     which Seerr reads: its docs, charts, Cypress tests, Markdown,
#     editor, git and lint settings, two unused images in public/, and
#     config/'s placeholders. Three of its lines name what this build
#     makes, node_modules, .next and dist, and those stay; so does
#     LICENSE. test/upstream fails when the file changes;
#   - the musl builds, which pnpm installs beside the glibc ones;
#   - and the @img/sharp-* packages.
# A package deleted from pnpm's store leaves its links behind, so each
# link into one is deleted with it; any other link that resolves to
# nothing fails build/check-links.sh. Then build/check-native.sh fails any
# native code but the three modules built above, and
# build/check-sharp-links.sh fails a sharp that would bring a GLib of its
# own. Last, each module runs: sharp, through its RUNPATH, reports the
# carrier's libvips and makes a WebP of a PNG, the first transform, which
# a second GLib would break; bcrypt hashes and checks a password; and
# sqlite3 reports DHI's SQLite.
RUN --network=none npm_config_offline=true npm_config_store_dir=/pnpm/store \
        node /opt/pnpm/bin/pnpm.cjs prune --prod --ignore-scripts; \
    removed=(); \
    for dir in node_modules/.pnpm/{@img+sharp-*,@next+swc-*,@swc+core*,ts-node@*,typescript@*,*-linuxmusl-*,*-musl@*}; do \
        if [[ -e "${dir}" ]]; then \
            removed+=("${dir##*/}"); \
            rm -rf "${dir}"; \
        fi; \
    done; \
    links=$(find node_modules -type l); \
    while IFS= read -r path; do \
        [[ -n "${path}" && ! -e "${path}" ]] || continue; \
        target=/$(readlink "${path}")/; \
        for dir in "${removed[@]}"; do \
            if [[ "${target}" == */"${dir}"/* ]]; then \
                rm "${path}"; \
                break; \
            fi; \
        done; \
    done <<<"${links}"; \
    find node_modules/.pnpm \
        \( -path '*/node_modules/ace-builds/src' \
        -o -path '*/node_modules/ace-builds/src-min' \
        -o -path '*/node_modules/ace-builds/src-noconflict' \
        -o -path '*/node_modules/country-flag-icons/react' \
        -o -path '*/node_modules/country-flag-icons/string' \
        -o -path '*/node_modules/country-flag-icons/1x1' \
        -o -path '*/node_modules/@heroicons/react/16' \) \
        -prune -exec rm -rf {} +; \
    find node_modules .next -type f -name '*.map' -delete; \
    rm -rf .next/cache src server; \
    rm -rf .dockerignore .editorconfig .eslintrc.js .gitconfig .github .gitignore .husky \
        .pnpm-store .prettierignore .vscode charts compose.yaml cypress docs gen-docs \
        stylelint.config.js Dockerfile* public/os_logo_filled.png public/preview.jpg \
        config/db/* config/logs/* config/*.json; \
    find . \( -path ./node_modules -o -path ./.next -o -path ./dist \) -prune \
        -o \( -name '*.md' -o -name .gitkeep -o -name .vscode \) -prune -exec rm -rf {} +; \
    check-links /app; \
    check-native /app; \
    module=$(echo node_modules/sharp/src/build/Release/sharp-*.node); \
    check-sharp-links "${module}" /opt/libvips/lib/libvips-cpp.so.42; \
    ln -s /opt/libvips/lib /usr/local/lib/libvips; \
    vips=$(node -p "require('sharp').versions.vips"); \
    carrier=$(PKG_CONFIG_LIBDIR=/opt/libvips/lib/pkgconfig pkg-config --modversion vips); \
    if [[ "${vips}" != "${carrier}" ]]; then \
        echo "ERROR: sharp loads libvips ${vips}, not the carrier's ${carrier}" >&2; \
        exit 1; \
    fi; \
    webp=$(node -e "const sharp = require('sharp'); sharp({ create: { width: 8, height: 8, channels: 3, background: '#d00' } }).png().toBuffer().then((png) => sharp(png).resize(4).webp().toBuffer()).then((webp) => sharp(webp).metadata()).then((m) => console.log(m.format + ' ' + m.width + 'x' + m.height));"); \
    if [[ "${webp}" != "webp 4x4" ]]; then \
        echo "ERROR: sharp made no 4x4 WebP of a PNG, but \"${webp}\"" >&2; \
        exit 1; \
    fi; \
    node -e "const b = require('bcrypt'); const h = b.hashSync('x', 4); if (!b.compareSync('x', h) || b.compareSync('y', h)) { process.exit(1); }"; \
    sqlite=$(node -e "new (require('sqlite3').Database)(':memory:').get('select sqlite_version() as v', (e, r) => { if (e) { throw e; } console.log(r.v); })"); \
    dhi=$(dpkg-query --show --showformat='${Version}' libsqlite3-0); \
    if [[ "${sqlite}" != "${dhi%%-*}" ]]; then \
        echo "ERROR: sqlite3 runs SQLite ${sqlite}, not DHI's libsqlite3-0 ${dhi}" >&2; \
        exit 1; \
    fi; \
    rm /usr/local/lib/libvips; \
    echo "native: sharp with libvips ${vips}, PNG to WebP, bcrypt, and sqlite3 with SQLite ${sqlite}"

# What the image ships that no scan identifies by itself, declared in an
# SBOM of its own, which the label below names and divbast/ci's scan
# reads: Seerr, by the commit it is built from; the three native modules,
# each by the npm tarball the lockfile names and checks by its sha512,
# whose sources this build compiled; and the libvips carrier's
# components, as the carrier wrote them, which no scan sees inside its
# libraries, with only a path property added, the directory they sit in.
# A carrier component with neither a cpe nor a purl, a carrier SBOM that
# stops listing libvips, a module the lockfile does not lock, or a Seerr
# whose package.json is not SEERR_VERSION fails the build here.
FROM native AS sbom
ARG SEERR_VERSION
ARG SEERR_COMMIT
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN --network=none install -d /out \
    && python3 -I - >/out/sbom.cdx.json <<'EOF'
import base64, glob, json, os, re, sys

version, commit = os.environ["SEERR_VERSION"], os.environ["SEERR_COMMIT"]
with open("/app/package.json") as f:
    seerr = json.load(f)
if seerr["version"] != version:
    sys.exit(f"ERROR: Seerr's package.json says {seerr['version']}, not {version}")
components = [{
    "type": "application",
    "name": "seerr",
    "version": version,
    "purl": f"pkg:github/seerr-team/seerr@v{version}",
    "licenses": [{"expression": seerr["license"]}],
    "properties": [{"name": "path", "value": "/app"}],
    "pedigree": {
        "commits": [{"uid": commit, "url": f"https://github.com/seerr-team/seerr/commit/{commit}"}],
    },
}]

with open("/app/pnpm-lock.yaml") as f:
    lock = f.read()
for name in ("bcrypt", "sqlite3", "sharp"):
    package = os.path.realpath(f"/app/node_modules/{name}")
    with open(f"{package}/package.json") as f:
        meta = json.load(f)
    v = meta["version"]
    m = re.search(rf"^  {re.escape(name)}@{re.escape(v)}:\n    resolution: {{integrity: sha512-([A-Za-z0-9+/=]+)}}$", lock, re.M)
    if not m:
        sys.exit(f"ERROR: pnpm-lock.yaml locks no {name}@{v} by its sha512")
    modules = glob.glob(f"{package}/**/build/Release/*.node", recursive=True)
    if len(modules) != 1:
        sys.exit(f"ERROR: {name} has {len(modules)} built modules, not one")
    purl = f"pkg:npm/{name}@{v}"
    components.append({
        "type": "library",
        "name": name,
        "version": v,
        "purl": purl,
        "licenses": [{"expression": meta["license"]}],
        "properties": [{"name": "path", "value": modules[0]}],
        "pedigree": {
            "ancestors": [{
                "type": "library",
                "name": name,
                "version": v,
                "purl": purl,
                "hashes": [{"alg": "SHA-512", "content": base64.b64decode(m[1]).hex()}],
                "externalReferences": [{"type": "distribution", "url": f"https://registry.npmjs.org/{name}/-/{name}-{v}.tgz"}],
            }],
            "notes": "Compiled from this tarball's sources with node-gyp against Node's own headers; its prebuilt binaries were deleted.",
        },
    })

with open("/opt/libvips/records/sbom.cdx.json") as f:
    carrier = json.load(f)
for c in carrier["components"]:
    if not (c.get("cpe") or c.get("purl")):
        sys.exit(f"ERROR: the libvips carrier's component {c['name']} has no cpe or purl")
    c.setdefault("properties", []).append({"name": "path", "value": "/usr/local/lib/libvips"})
    components.append(c)
if "libvips" not in {c["name"] for c in carrier["components"]}:
    sys.exit("ERROR: the libvips carrier's SBOM lists no libvips")

json.dump({
    "bomFormat": "CycloneDX",
    "specVersion": "1.6",
    "version": 1,
    "components": components,
}, sys.stdout, indent=2)
print()
EOF

# The image's tree, checked as the image will hold it, before the image
# takes it from here: the runtime's whole filesystem, with /app from the
# native stage, the carrier's libraries, every file and soname link of its
# /lib but the .pc files, at /usr/local/lib/libvips, where sharp's RUNPATH
# looks, and libsqlite3-0, which may replace none of the runtime's own
# files. /app and the libraries are root's, directories 0755 and files
# 0644, so nothing in them is written, or run but by Node and the loader.
# Next's image optimiser caches to .next/cache, which is a link, made
# here, to /config/cache/next, which divbast-seerr serve creates; the
# build's own cache went in the native stage. build/check-runtime.sh then
# has the runtime's own loader, in a chroot of the tree, list what each
# native module loads, and fails one that needs a library the image does
# not ship, or finds it outside the runtime's library directories and
# the carrier's. The runtime's Node must be the toolchain's, which built
# the modules, down to every version it reports: its own, its ABI's and
# those of the libraries it carries. Last, the runtime's Node, in the
# same chroot, loads the three: sharp reports the carrier's libvips and
# makes a WebP of a PNG, bcrypt hashes and checks a password, and sqlite3
# reports the SQLite of the libsqlite3-0 the image ships.
FROM runtimelibs AS runtimecheck
COPY --from=runtime / /check/
COPY --from=native /app /check/app
COPY --from=native /opt/libvips/lib /check/usr/local/lib/libvips
COPY build/check-runtime.sh /usr/local/bin/check-runtime
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN --network=none files=$(find /out ! -type d -printf '%P\n'); \
    while IFS= read -r f; do \
        if [[ -e "/check/${f}" || -L "/check/${f}" ]]; then \
            echo "ERROR: the runtime packages would replace the runtime's own /${f}" >&2; \
            exit 1; \
        fi; \
    done <<<"${files}"; \
    cp -a /out/. /check/; \
    vips=$(sed -n 's/^Version: //p' /check/usr/local/lib/libvips/pkgconfig/vips.pc); \
    rm -rf /check/usr/local/lib/libvips/pkgconfig; \
    chown -R -h 0:0 /check/app /check/usr/local/lib/libvips; \
    find /check/app /check/usr/local/lib/libvips -type d -exec chmod 0755 {} +; \
    find /check/app /check/usr/local/lib/libvips -type f -exec chmod 0644 {} +; \
    ln -s /config/cache/next /check/app/.next/cache; \
    check-runtime /check; \
    built=$(node -p 'JSON.stringify(process.versions)'); \
    runs=$(chroot /check /usr/bin/node -p 'JSON.stringify(process.versions)'); \
    if [[ "${runs}" != "${built}" ]]; then \
        echo "ERROR: the runtime's Node is not the toolchain's, which built the native modules: it reports ${runs}, the toolchain ${built}. Move the runtime and -dev images together" >&2; \
        exit 1; \
    fi; \
    sqlite=$(sed -n 's/^Version: //p' /out/var/lib/dpkg/status.d/libsqlite3-0); \
    chroot /check /usr/bin/node -e " \
        const sharp = require('/app/node_modules/sharp'); \
        const bcrypt = require('/app/node_modules/bcrypt'); \
        const sqlite3 = require('/app/node_modules/sqlite3'); \
        const fail = (what) => { console.error('ERROR: in the runtime, ' + what); process.exit(1); }; \
        if (sharp.versions.vips !== process.argv[1]) { fail('sharp loads libvips ' + sharp.versions.vips + ', not the carrier\\'s ' + process.argv[1]); } \
        const h = bcrypt.hashSync('x', 4); \
        if (!bcrypt.compareSync('x', h) || bcrypt.compareSync('y', h)) { fail('bcrypt does not check a password'); } \
        new sqlite3.Database(':memory:').get('select sqlite_version() as v', (e, r) => { \
            if (e || r.v !== process.argv[2]) { fail('sqlite3 runs SQLite ' + (e || r.v) + ', not libsqlite3-0 ' + process.argv[2]); } \
        }); \
        sharp({ create: { width: 8, height: 8, channels: 3, background: '#d00' } }).png().toBuffer() \
            .then((png) => sharp(png).resize(4).webp().toBuffer()).then((webp) => sharp(webp).metadata()) \
            .then((m) => { if (m.format + ' ' + m.width + 'x' + m.height !== 'webp 4x4') { fail('sharp made no 4x4 WebP of a PNG'); } }, (e) => fail('sharp: ' + e)); \
        " "${vips}" "${sqlite%%-*}"; \
    echo "runtime: sharp with libvips ${vips}, PNG to WebP, bcrypt, and sqlite3 with SQLite ${sqlite%%-*}, each in the runtime's Node"

# The image's own command: PID 1 around Seerr's Node, and the
# HEALTHCHECK's probe. Static, on the standard library and divbast/ci's
# supervise, from Docker Hardened Images' Go, by digest. It carries Seerr's
# version. Only the binary, and /config, empty, leave this stage.
FROM dhi.io/golang:1.27.5-debian13-dev@sha256:6d6c36cd73b3d39f751174fc4bb75884085d6c69ab8d2f07be4ec571baa4c3eb AS probe
ARG SEERR_VERSION
WORKDIR /src
# The root module takes one package from divbast/ci, supervise, which
# starts and reaps PID 1's children: go.mod replaces divbast/ci with .ci,
# so the build needs ci's go.mod and that package there, and nothing else
# of ci. The acceptance suite is the test module's, which the build never
# reads
COPY go.mod ./
# divbast-ci is the named build context ci's builds pass, which hadolint cannot know
# hadolint ignore=DL3022
COPY --from=divbast-ci go.mod .ci/go.mod
# hadolint ignore=DL3022
COPY --from=divbast-ci supervise/ .ci/supervise/
COPY cmd/divbast-seerr/ cmd/divbast-seerr/
COPY internal/program/ internal/program/
COPY internal/probe/ internal/probe/
RUN CGO_ENABLED=0 GOFLAGS=-mod=readonly GOTOOLCHAIN=local \
    go build -trimpath -ldflags="-s -w -X main.version=${SEERR_VERSION}" -o /out/divbast-seerr ./cmd/divbast-seerr \
    && install -d /out/config

# The runtime's one user is node, uid 1000; uid 65532, which the image
# runs as, has no /etc/passwd entry, and the image adds none. Nothing in
# it looks the user up: only node-gyp, which runs at build time, calls
# os.userInfo(), which needs one, and HOME is /, which a read-only root
# keeps unwritten as it would any home. An entry would mean shipping a
# build-made copy of the runtime's own /etc/passwd in its place.
FROM runtime
ARG SEERR_VERSION

# Root-owned, and never written: Seerr writes to /config alone. The tree
# and the libraries come from the stage that checked them, libsqlite3-0
# with its entry in /var/lib/dpkg/status.d, and the carrier's notices
# with its libraries.
COPY --from=runtimecheck /out /
COPY --from=runtimecheck /check/app /app
COPY --from=runtimecheck /check/usr/local/lib/libvips /usr/local/lib/libvips
COPY --from=native /opt/libvips/doc/libvips /usr/local/share/doc/libvips
COPY --from=sbom /out/sbom.cdx.json /usr/local/share/divbast/sbom.cdx.json
COPY --from=probe /out/divbast-seerr /usr/local/bin/divbast-seerr
# Seerr's directory, empty and uid 65532's, and not a VOLUME: a new named
# volume mounted here takes its owner from it, so Seerr can write to it.
# It holds no DOCKER marker, as upstream's image does: divbast-seerr serve
# refuses a /config it cannot write, and a marker here would be copied
# into every new volume.
COPY --from=probe --chown=65532:65532 /out/config /config

# What Seerr reads: production mode; its data, temporary files and caches
# in /config; and 8080, which divbast-seerr serve sets too. HOST stays
# unset, so Node listens on every address.
ENV NODE_ENV=production \
    CONFIG_DIRECTORY=/config \
    PORT=8080 \
    TMPDIR=/config/tmp \
    XDG_CACHE_HOME=/config/cache

# The licences of what the image ships beyond its base, as each states
# them by SPDX id: this repository's and divbast-seerr's, with the Go
# standard library and divbast/ci's supervise (BSD-2-Clause) it is built
# from; Seerr's; each npm package's package.json under /app/node_modules;
# and the libvips carrier's SBOM components. One whose entry names no SPDX licence is left out, as is
# libsqlite3-0, whose copyright file names none; its entry in
# /var/lib/dpkg/status.d is what the scanners read. Which file carries
# which licence is in each package's own files, and in
# /usr/local/share/doc/libvips for the carrier's. The SBOM label is what
# ci's scan reads.
LABEL org.opencontainers.image.source="https://github.com/divbast/seerr-oci-image" \
    org.opencontainers.image.url="https://github.com/divbast/seerr-oci-image" \
    org.opencontainers.image.title="Seerr" \
    org.opencontainers.image.version="${SEERR_VERSION}" \
    org.opencontainers.image.licenses="BSD-2-Clause AND MIT AND 0BSD AND AGPL-3.0-or-later AND Apache-2.0 AND BlueOak-1.0.0 AND BSD-3-Clause AND CC-BY-4.0 AND GPL-2.0-or-later AND ISC AND LGPL-2.0-or-later AND LGPL-2.1-or-later AND LGPL-3.0-or-later AND MIT-0 AND MPL-2.0 AND OFL-1.1 AND Python-2.0 AND Unicode-DFS-2016 AND Unlicense AND Zlib AND (Apache-2.0 OR BSD-3-Clause) AND (BSD-2-Clause OR MIT OR Apache-2.0) AND (MIT OR CC0-1.0) AND (MIT OR EUPL-1.1+) AND (MIT OR WTFPL)" \
    io.github.divbast.scan.sboms="/usr/local/share/divbast/sbom.cdx.json"

EXPOSE 8080
# Exec form: the shell form would need /bin/sh, which the image lacks.
# --timeout must clear divbast-seerr health's own budget of 5 s for its
# one exchange: a shorter one kills the probe mid-flight and records a
# bare engine timeout instead of the probe's own line, which is the only
# diagnostic there is. The start period covers a first start's
# migrations: on a network with no route out, on arm64 under Docker and
# rootless Podman, the probe passed 2 to 12 s after the start, the most
# with the acceptance suite's other containers starting beside it. Seerr
# asks nothing outside before it listens, unless its HTTP proxy is set.
# 60 s, five times the most, is also what upstream's Helm chart waits
# before its first readiness check. Podman reads no HEALTHCHECK from an
# image published as an OCI index: its users pass the same array as
# --health-cmd, and the start period as --health-start-period.
HEALTHCHECK --interval=30s --timeout=10s --start-period=60s --retries=3 \
    CMD ["/usr/local/bin/divbast-seerr", "health"]
USER 65532:65532
# Migrations, Next's directory and the SQLite fallback are relative to it
WORKDIR /app
# PID 1 runs Seerr's Node, passes a stop on to it as SIGTERM, and collects
# every process that ends in the container.
ENTRYPOINT ["/usr/local/bin/divbast-seerr", "serve"]
