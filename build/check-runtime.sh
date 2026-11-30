#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# Usage: check-runtime.sh ROOT
#
# Fails unless every native module under ROOT/app finds every library it
# needs, and each of theirs, in ROOT, a tree that is the image's own
# filesystem: the runtime's, with the image's files added. It asks the
# runtime's own loader, the one ROOT/usr/bin/node names, run in ROOT by
# chroot, to list what each module loads, as it would load it in the
# image: through the module's RUNPATH, then the loader's default
# directories. A library missing, the module's own or one another needs,
# makes the loader fail on the module. Each must be found in the runtime's
# /lib or /usr/lib, or in /usr/local/lib/libvips, where the image holds
# the libvips carrier's libraries; one found anywhere else, inside /app
# say, fails. A library that duplicates code Node carries is not a fault:
# libvips, libpng and libtiff need libz.so.1, which the runtime ships, and
# Node exports a zlib of its own, which their calls bind to. It lists each
# fault on its own ERROR line. On success it prints, for each module, how
# many libraries it loads and from which directories, and exits 0.
set -euo pipefail
export LC_ALL=C

FAILED=0

fail() {
	echo "ERROR: ${1}" >&2
	FAILED=1
}

if (($# != 1)); then
	echo "usage: check-runtime.sh ROOT" >&2
	exit 2
fi
root=$1
allowed=(/lib/ /usr/lib/ /usr/local/lib/libvips/)

if ! headers=$(readelf -lW "${root}/usr/bin/node"); then
	echo "ERROR: readelf cannot read ${root}/usr/bin/node as an ELF file" >&2
	exit 1
fi
loader=$(sed -nE 's/^.*\[Requesting program interpreter: (.*)\]$/\1/p' <<<"${headers}")
if [[ -z "${loader}" ]]; then
	echo "ERROR: ${root}/usr/bin/node names no program interpreter" >&2
	exit 1
fi

if ! found=$(find "${root}/app" -type f -name '*.node'); then
	echo "ERROR: find cannot read ${root}/app" >&2
	exit 1
fi
modules=()
while IFS= read -r path; do
	[[ -z "${path}" ]] || modules+=("${path#"${root}"}")
done <<<"${found}"
if ((${#modules[@]} == 0)); then
	echo "ERROR: ${root}/app holds no native module" >&2
	exit 1
fi

for module in "${modules[@]}"; do
	if ! list=$(chroot "${root}" "${loader}" --list "${module}" 2>&1); then
		fail "the runtime's loader cannot load ${module}: ${list//$'\n'/; }"
		continue
	fi
	libs=0
	dirs=()
	while IFS= read -r line; do
		[[ "${line}" == *" => "* ]] || continue
		lib=${line%% => *}
		lib=${lib//[[:space:]]/}
		at=${line#* => }
		at=${at%% (*}
		inside=0
		for dir in "${allowed[@]}"; do
			[[ "${at}" != "${dir}"* ]] || inside=1
		done
		if ((! inside)); then
			fail "${module} loads ${lib} from ${at}, outside the runtime's /lib and /usr/lib and the carrier's /usr/local/lib/libvips"
			continue
		fi
		libs=$((libs + 1))
		dir=${at%/*}
		[[ " ${dirs[*]-} " == *" ${dir} "* ]] || dirs+=("${dir}")
	done <<<"${list}"
	echo "check-runtime: ${module} loads ${libs} libraries, from ${dirs[*]-nowhere}"
done

if ((FAILED)); then
	exit 1
fi
