#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# make-fixtures.sh: writes, beside itself, the /config folders
# TestCarriedOverConfig carries over, each the whole /app/config the image
# that made it left: its settings, settings.old.json, which Seerr's
# settings migrator writes at every start, the DOCKER marker upstream's
# image ships, its logs and its database:
#
#   seerr/
#       upstream's own image, SEERR below, on its first start, then set up
#       through its own API: a Jellyfin administrator, admin@example.test,
#       signed in against test/acceptance/fakes, which makes them user 1;
#       the application title "Carried Over"; and a local user,
#       carried@example.test, with the password carried-over-password
#   overseerr/
#       Overseerr's last image, OVERSEERR below, on its first start alone:
#       its setup needs plex.tv, and a first start already writes the
#       settings and runs every Overseerr migration
#
# Each image runs once, here, on a network with no route out; nothing in
# CI runs either. Each database is copied out after the container stops,
# its write-ahead log folded in and the file compacted, with the host's
# sqlite3 (PRAGMA wal_checkpoint(TRUNCATE), then VACUUM), so the fixture
# is one file. Everything else is copied as the image left it, the logs'
# links to the day's files among it. Each file it writes gets a REUSE
# sidecar.
# It needs docker, go and sqlite3, and the network once, to pull the two
# images.
#
# The keys in each settings.json and settings.old.json, the API key, the session secret, the
# client id and the web push key pair, are throwaway test values: each
# image made them for a container that ran once, on a network with no
# route out, and is gone. They guard nothing.
#
# Renovate leaves SEERR and OVERSEERR alone (renovate.json): they record
# what made the committed fixtures, and move only when the fixtures are
# made again, by hand, with this script.
set -euo pipefail

SEERR=ghcr.io/seerr-team/seerr:v3.5.2@sha256:aadee014b40e28cf9aa4928bc9d1183a6eb08f8c44d543cddc9efdcb16549be2
OVERSEERR=docker.io/sctx/overseerr:1.35.0@sha256:6197516c9d7b58ccf113455e32aafb94df5d91995fe50e8c2cae6ba6c7c7b7de

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
root=$(git -C "${here}" rev-parse --show-toplevel)
run=divbast-fixtures-$$
work=$(mktemp -d "${TMPDIR:-/tmp}/${run}.XXXXXX")

cleanup() {
	docker rm -f "${run}-fakes" "${run}-seerr" "${run}-overseerr" >/dev/null 2>&1 || true
	docker volume rm "${run}-seerr" "${run}-overseerr" >/dev/null 2>&1 || true
	docker network rm "${run}" >/dev/null 2>&1 || true
	rm -rf "${work}"
}
trap cleanup EXIT

# until_up NAME: waits up to 120 s for the container NAME to answer its
# public settings on 5055, upstream's port.
until_up() {
	for _ in $(seq 120); do
		if docker exec "$1" wget -q -O /dev/null http://127.0.0.1:5055/api/v1/settings/public; then
			return 0
		fi
		sleep 1
	done
	echo "make-fixtures: $1 never answered on 5055" >&2
	return 1
}

# save NAME DIR: stops the container NAME, and copies its whole
# /app/config into DIR, as a user carries it over, but for the database,
# which is copied as one compacted file, with a REUSE sidecar for each
# file.
save() {
	docker stop -t 30 "$1" >/dev/null
	rm -rf "$2" "${work}/db"
	docker cp "$1:/app/config/." "$2"
	mv "$2/db" "${work}/db"
	sqlite3 "${work}/db/db.sqlite3" 'PRAGMA wal_checkpoint(TRUNCATE);' 'VACUUM;' >/dev/null
	mkdir -p "$2/db"
	cp "${work}/db/db.sqlite3" "$2/db/db.sqlite3"
	find "$2" -type f ! -name '*.license' -print0 >"${work}/files"
	while IFS= read -r -d '' f; do
		printf 'SPDX-License-Identifier: BSD-2-Clause\nSPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>\n' >"${f}.license"
	done <"${work}/files"
}

docker network create --internal "${run}" >/dev/null

# The fakes, in upstream's image, which can run any static binary: only
# the fake Jellyfin is asked anything
arch=$(docker image inspect --format '{{.Architecture}}' "${SEERR}")
CGO_ENABLED=0 GOOS=linux GOARCH="${arch}" go -C "${root}" build -trimpath -o "${work}/bin/fakes" ./test/acceptance/fakes
docker run -d --name "${run}-fakes" --network "${run}" --network-alias jellyfin \
	--sysctl net.ipv4.ip_unprivileged_port_start=0 -v "${work}/bin:/fakes:ro" \
	-e FAKES_DIR=/tmp -e FAKES_JELLYFIN_USER=admin -e FAKES_JELLYFIN_PASSWORD=carried-over-jellyfin \
	-e FAKES_PLEX_TOKEN=unused -e FAKES_ARR_KEY=unused --entrypoint /fakes/fakes "${SEERR}" >/dev/null

docker run -d --name "${run}-seerr" --network "${run}" -v "${run}-seerr:/app/config" "${SEERR}" >/dev/null
until_up "${run}-seerr"
docker exec -i "${run}-seerr" node - <<'EOF'
const key = JSON.parse(require('node:fs').readFileSync('/app/config/settings.json', 'utf8')).main.apiKey;
const call = async (method, path, body, headers = {}) => {
  const res = await fetch('http://127.0.0.1:5055/api/v1' + path, {
    method, headers: { 'Content-Type': 'application/json', ...headers }, body: body && JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
  return res;
};
(async () => {
  const signIn = await call('POST', '/auth/jellyfin', {
    username: 'admin', password: 'carried-over-jellyfin', hostname: 'jellyfin', port: 8096,
    useSsl: false, urlBase: '', email: 'admin@example.test', serverType: 2,
  });
  const cookie = signIn.headers.getSetCookie().map((c) => c.split(';')[0]).join('; ');
  await call('POST', '/settings/initialize', undefined, { Cookie: cookie });
  await call('POST', '/settings/main', { applicationTitle: 'Carried Over' }, { 'X-Api-Key': key });
  await call('POST', '/user', { email: 'carried@example.test', username: 'carried', password: 'carried-over-password' },
    { 'X-Api-Key': key });
})().catch((e) => { console.error(e); process.exit(1); });
EOF
save "${run}-seerr" "${here}/seerr"

docker run -d --name "${run}-overseerr" --network "${run}" -v "${run}-overseerr:/app/config" "${OVERSEERR}" >/dev/null
until_up "${run}-overseerr"
save "${run}-overseerr" "${here}/overseerr"
