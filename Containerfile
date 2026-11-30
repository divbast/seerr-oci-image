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
# The runtime: static-debian13, since the binary is static, with nothing in
# it but CA certificates, time zones and /etc/passwd. CI verifies its
# signature by the distroless project before anything is built.
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

# The tools every Seerr stage below uses, on Docker Hardened Images' Node
# 22, the major Seerr's package.json admits in engines.node, which
# test/upstream checks; Renovate holds it there. The packages come from
# DHI's own repository alone: Debian's sources are deleted first, so apt
# takes nothing DHI does not build, and fails on anything it lacks rather
# than falling back. Each package is pinned, one name=version a line, to
# DHI's build, which Renovate's deb manager reads; DHI deletes a
# superseded build, so a pin can fail the build until Renovate's PR moves
# it. python3, make, g++ and pkgconf are what node-gyp builds the native
# modules with; nodejs-22-dev holds the headers of the image's own Node,
# so node-gyp downloads none, and must be the same release, which the
# build checks; libsqlite3-dev is the SQLite sqlite3 builds against.
#
# pnpm is run by the image's Node from its unpacked tarball, checked first
# against PNPM_SHA512 with sha512sum: ADD's own --checksum compares only a
# sha256, which the registry does not give. The image has no gzip, so
# python3 unpacks it. Seerr's own scripts run pnpm by name, so
# /usr/local/bin/pnpm links to it, which its first line runs with node.
FROM dhi.io/node:22.23.5-debian13-dev@sha256:1882aad19de07f1ea983f6a2eb78f75d39c1d3e40a2fc2a1dada4da373e19ece AS toolchain
ARG PNPM_VERSION
ARG PNPM_SHA512
ADD https://registry.npmjs.org/pnpm/-/pnpm-${PNPM_VERSION}.tgz /tmp/pnpm.tgz
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN rm /etc/apt/sources.list.d/debian.sources \
    && apt-get update \
    && apt-get install -y --no-install-recommends \
        g++=4:14.2.0-1+deb13u0+dhi0 \
        libsqlite3-dev=3.46.1-7+deb13u2+dhi4 \
        make=4.4.1-2+deb13u0+dhi1 \
        nodejs-22-dev=22.23.5-1 \
        pkgconf=1.8.1-4+deb13u0+dhi1 \
        python3=3.13.5-1+deb13u0+dhi0 \
    && rm -rf /var/lib/apt/lists/* \
    && node=$(dpkg-query --show --showformat='${Version}' nodejs-22) \
    && headers=$(dpkg-query --show --showformat='${Version}' nodejs-22-dev) \
    && if [[ "${node}" != "${headers}" ]]; then \
        echo "ERROR: the image's Node is ${node} and nodejs-22-dev ${headers}: node-gyp must build against the headers of the Node that loads the modules, so move the image and the package together" >&2; \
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
COPY --from=ghcr.io/divbast/libvips:seerr@sha256:b463cce9af131cc087397efb4c974b6482e113e6030f3f4da027bed5baa58369 / /opt/libvips/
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

# The image's own command: PID 1 around Seerr's Node, and the
# HEALTHCHECK's probe. Static, on the standard library alone, from Docker
# Hardened Images' Go, by digest. It carries Seerr's version. Only the
# binary leaves this stage.
FROM dhi.io/golang:1.27.4-debian13-dev@sha256:9a8a57d2e4e8b8539d502f819a8fd9d2827b2fe9da344b0d9a10ecff708165cf AS probe
ARG SEERR_VERSION
WORKDIR /src
# go.mod's replace names ./.ci, which the build context leaves out: the
# command imports nothing from divbast/ci, so Go never looks for it
COPY go.mod ./
COPY cmd/divbast-seerr/ cmd/divbast-seerr/
COPY internal/supervise/ internal/supervise/
COPY internal/probe/ internal/probe/
RUN CGO_ENABLED=0 GOFLAGS=-mod=readonly GOTOOLCHAIN=local \
    go build -trimpath -ldflags="-s -w -X main.version=${SEERR_VERSION}" -o /out/divbast-seerr ./cmd/divbast-seerr

FROM ${RUNTIME_IMAGE}
ARG SEERR_VERSION

# Root-owned, and never written
COPY --from=probe /out/divbast-seerr /usr/local/bin/divbast-seerr

LABEL org.opencontainers.image.source="https://github.com/divbast/seerr-oci-image" \
    org.opencontainers.image.url="https://github.com/divbast/seerr-oci-image" \
    org.opencontainers.image.title="seerr" \
    org.opencontainers.image.version="${SEERR_VERSION}" \
    org.opencontainers.image.licenses="BSD-2-Clause"

EXPOSE 8080 8081
# Exec form: the shell form would need /bin/sh, which the image lacks.
# --timeout must clear divbast-seerr health's own budget: it allows each of its
# two exchanges 4 s and runs them one after the other, so a listener that
# accepts and never answers costs 8 s. A shorter timeout kills the probe
# mid-flight and records a bare engine timeout instead of the probe's own
# line, which is the only diagnostic there is. Podman reads no HEALTHCHECK
# from an image published as an OCI index: its users pass the same array
# as --health-cmd.
HEALTHCHECK --interval=30s --timeout=10s --start-period=60s --retries=3 \
    CMD ["/usr/local/bin/divbast-seerr", "health"]
USER 65532:65532
# The server itself, as PID 1: the image has no state to prepare and no
# environment to read, so nothing runs before it
ENTRYPOINT ["/usr/local/bin/divbast-seerr", "serve"]
