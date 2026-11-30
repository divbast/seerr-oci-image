#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# Usage: check-libvips-version.sh SHARP_PACKAGE_JSON VIPS_PC
#
# Fails unless the libvips the carrier's VIPS_PC gives as its Version is at
# or above the minimum sharp's package.json gives as config.libvips, which
# sharp's sources also refuse to compile below. Both are X.Y.Z, compared by
# number, and config.libvips must read ">=X.Y.Z". Run before sharp is
# built, so a sharp that moved past the carrier fails on this line, saying
# which to move, rather than in the compiler. On success it prints both,
# and exits 0.
set -euo pipefail
export LC_ALL=C

fail() {
	echo "ERROR: ${1}" >&2
	exit 1
}

if (($# != 2)); then
	echo "usage: check-libvips-version.sh SHARP_PACKAGE_JSON VIPS_PC" >&2
	exit 2
fi
json=$(<"${1}")
pc=$2

version='([0-9]+)\.([0-9]+)\.([0-9]+)'
[[ "${json}" =~ \"version\":\ *\"([^\"]+)\" ]] || fail "${1} has no version"
sharp=${BASH_REMATCH[1]}
[[ "${json}" =~ \"libvips\":\ *\"\>=${version}\" ]] || fail "${1}: config.libvips is not \">=X.Y.Z\""
want=("${BASH_REMATCH[@]:1:3}")

have=()
while IFS= read -r line; do
	if [[ "${line}" =~ ^Version:\ ${version}$ ]]; then
		have=("${BASH_REMATCH[@]:1:3}")
	fi
done <"${pc}"
((${#have[@]} == 3)) || fail "${pc} has no Version: X.Y.Z line"

minimum=$(
	IFS=.
	echo "${want[*]}"
)
carrier=$(
	IFS=.
	echo "${have[*]}"
)
for i in 0 1 2; do
	if ((10#${have[i]} > 10#${want[i]})); then
		break
	elif ((10#${have[i]} < 10#${want[i]})); then
		fail "sharp ${sharp} needs libvips ${minimum}; move native-tools' libvips:seerr first (the carrier has ${carrier})"
	fi
done
echo "check-libvips-version: sharp ${sharp} needs libvips ${minimum}, and the carrier has ${carrier}"
