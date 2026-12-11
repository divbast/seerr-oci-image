#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# Usage: check-native.sh APP_DIR
#
# Fails unless the only native code under APP_DIR is the three modules the
# native stage built from source, each once, where its package loads it:
# bcrypt's build/Release/bcrypt_lib.node, sqlite3's
# build/Release/node_sqlite3.node and sharp's
# src/build/Release/sharp-<platform>-<version>.node, all in pnpm's store
# under node_modules/.pnpm. It lists, each on its own ERROR line:
#   - any other .node file, a prebuilt one included;
#   - any other ELF file, whatever its name: a program or a shared library
#     a package brings prebuilt;
#   - any prebuilds directory, where bcrypt keeps its prebuilt modules;
#   - any @img/sharp-* package, or a link to one: sharp's prebuilt modules
#     and libvips;
#   - anything else in the three build directories, which node-gyp leaves:
#     object files, Makefiles, config.gypi; and the directories it writes
#     a dependency's objects to, under the package itself;
#   - sqlite3's deps directory, its bundled SQLite, since it is built
#     against the system's;
#   - a binding.gyp in any other package: native sources nothing builds,
#     which the design must rule on first.
# On success it prints the three modules, and exits 0.
set -euo pipefail
shopt -s inherit_errexit
export LC_ALL=C

FAILED=0

fail() {
	echo "ERROR: ${1}" >&2
	FAILED=1
}

if (($# != 1)); then
	echo "usage: check-native.sh APP_DIR" >&2
	exit 2
fi
app=${1%/}
store="${app}/node_modules/.pnpm"
if [[ ! -d "${store}" ]]; then
	echo "ERROR: ${store} is not a directory" >&2
	exit 1
fi

names=(bcrypt sqlite3 sharp)
modules=(
	'node_modules/\.pnpm/bcrypt@[^/]+/node_modules/bcrypt/build/Release/bcrypt_lib\.node'
	'node_modules/\.pnpm/sqlite3@[^/]+/node_modules/sqlite3/build/Release/node_sqlite3\.node'
	'node_modules/\.pnpm/sharp@[^/]+/node_modules/sharp/src/build/Release/sharp-[a-z0-9]+-[a-z0-9]+-[0-9]+\.[0-9]+\.[0-9]+\.node'
)
sources='node_modules/\.pnpm/(bcrypt@[^/]+/node_modules/bcrypt|sqlite3@[^/]+/node_modules/sqlite3|sharp@[^/]+/node_modules/sharp/src)/binding\.gyp'

# Each find runs on its own, so that one that fails fails the check rather
# than reading as nothing found. pnpm's paths hold no newline.
list() {
	find "${@}" -print
}

# Every .node file, by its path under APP_DIR, sorted to each module.
built=("" "" "")
paths=$(list "${app}" \( -type f -o -type l \) -name '*.node')
while IFS= read -r path; do
	[[ -n "${path}" ]] || continue
	rel=${path#"${app}"/}
	known=0
	for i in "${!modules[@]}"; do
		if [[ "${rel}" =~ ^${modules[i]}$ ]]; then
			built[i]+="${rel}"$'\n'
			known=1
		fi
	done
	((known)) || fail "a native module not built here: ${rel}"
done <<<"${paths}"

found=()
for i in "${!names[@]}"; do
	count=0
	while IFS= read -r rel; do
		[[ -n "${rel}" ]] && count=$((count + 1))
	done <<<"${built[i]}"
	if ((count != 1)); then
		fail "${count} ${names[i]} modules built, want 1: ${built[i]//$'\n'/ }"
		continue
	fi
	rel=${built[i]%$'\n'}
	found+=("${rel}")
	# The build directory holds the module in Release, and nothing else.
	dir="${app}/${rel%/Release/*}"
	paths=$(find "${dir}" -mindepth 1 \( -path "${dir}/Release" -o -path "${app}/${rel}" \) -o -print -prune)
	while IFS= read -r path; do
		[[ -z "${path}" ]] || fail "left by the build: ${path#"${app}"/}"
	done <<<"${paths}"
	# node-gyp writes what it builds of a dependency, node-addon-api's
	# objects and stamps, under the package, in a directory named for the
	# dependency's place in the store, <name>@<version>.
	[[ "${rel}" =~ ^(node_modules/\.pnpm/[^/]+/node_modules/[^/]+)/ ]]
	package="${app}/${BASH_REMATCH[1]}"
	paths=$(find "${package}" -mindepth 1 -maxdepth 2 -type d -name '*@*' -print -prune)
	while IFS= read -r path; do
		[[ -z "${path}" ]] || fail "left by the build: ${path#"${app}"/}"
	done <<<"${paths}"
done

# Every file that starts with ELF's magic, read by bash itself, so the
# whole tree costs no process per file. Files shorter than the magic are
# not ELF.
paths=$(list "${app}" -type f -size +3c)
magic=$'\x7fELF'
while IFS= read -r path; do
	[[ -n "${path}" ]] || continue
	if [[ ! -r "${path}" ]]; then
		fail "cannot read ${path#"${app}"/}"
		continue
	fi
	head=
	IFS= read -r -N 4 head <"${path}" || true
	[[ "${head}" == "${magic}" ]] || continue
	rel=${path#"${app}"/}
	[[ " ${found[*]-} " == *" ${rel} "* ]] || fail "an ELF file not built here: ${rel}"
done <<<"${paths}"

paths=$(list "${app}" -name prebuilds -prune)
while IFS= read -r path; do
	[[ -z "${path}" ]] || fail "a prebuilds directory: ${path#"${app}"/}"
done <<<"${paths}"

paths=$(list "${app}" \( -path "${store}/@img+sharp-*" -o -path '*/node_modules/@img/sharp-*' \) -prune)
while IFS= read -r path; do
	[[ -z "${path}" ]] || fail "a prebuilt sharp package: ${path#"${app}"/}"
done <<<"${paths}"

for path in "${store}"/sqlite3@*/node_modules/sqlite3/deps; do
	if [[ -e "${path}" ]]; then
		fail "sqlite3's bundled SQLite is still there: ${path#"${app}"/}"
	fi
done

paths=$(list "${app}" -type f -name binding.gyp)
while IFS= read -r path; do
	[[ -n "${path}" ]] || continue
	rel=${path#"${app}"/}
	[[ "${rel}" =~ ^${sources}$ ]] || fail "a package with native sources not built here: ${rel}"
done <<<"${paths}"

if ((FAILED)); then
	exit 1
fi
echo "check-native: ${found[*]}"
