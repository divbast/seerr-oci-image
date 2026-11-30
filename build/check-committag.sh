#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# Usage: check-committag.sh APP_DIR
#
# Fails unless the commit tag next build baked into Seerr's bundles is the
# one APP_DIR/committag.json gives the server. Seerr's next.config.mjs
# bakes COMMIT_TAG into the bundles as process.env.commitTag, and its
# StatusChecker compares that with the server's commitTag, from
# committag.json, and reloads the page for every user when the two
# differ. Next 16 inlines the value as a string literal, and minified that
# comparison reads "<tag>"!==a.commitTag&&location.reload(); the other
# order, a.commitTag!=="<tag>"&&location.reload(), is taken too. Seerr's
# own comparisons with the literal 'local' never reload, and are not read.
# Every such value in the client bundles, APP_DIR/.next/static, and in the
# server's, APP_DIR/.next/server, must be committag.json's, and each must
# hold at least one, so a build that no longer bakes the tag this way
# fails here rather than passing on nothing. committag.json must be
# exactly {"commitTag": "<40-hex commit>"}. On success it prints how many
# it found in each, and exits 0.
set -euo pipefail

fail() {
	echo "ERROR: ${1}" >&2
	exit 1
}

if (($# != 1)); then
	echo "usage: check-committag.sh APP_DIR" >&2
	exit 2
fi
app=$1

file="${app}/committag.json"
[[ -f "${file}" ]] || fail "${file} does not exist"
json=$(<"${file}")
if [[ ! "${json}" =~ ^\{\"commitTag\":\ \"([0-9a-f]{40})\"\}$ ]]; then
	fail "${file} is not {\"commitTag\": \"<commit>\"}: ${json}"
fi
want=${BASH_REMATCH[1]}

# The value StatusChecker compares with the server's before it reloads,
# in either order.
literal='"[^"]*"!==?[A-Za-z_$][A-Za-z0-9_$]*\.commitTag&&location\.reload\(\)'
property='\.commitTag!==?"[^"]*"&&location\.reload\(\)'
summary=()
for dir in static server; do
	tree="${app}/.next/${dir}"
	[[ -d "${tree}" ]] || fail "${tree} is not a directory"
	# grep exits 1 when nothing matches, which the check below reports, and
	# 2 when it cannot read a file, which fails here: a chunk it could not
	# read is one it did not check.
	status=0
	matches=$(grep -rhoE -e "${literal}" -e "${property}" "${tree}") || status=$?
	((status <= 1)) || fail "grep could not read every file in ${tree} (exit ${status})"
	found=$(sed -E 's/^[^"]*"([^"]*)".*$/\1/' <<<"${matches}")
	[[ -n "${found}" ]] || fail "no commit tag in ${tree}: StatusChecker no longer reads \"<tag>\"!==x.commitTag&&location.reload(), so read the bundle and change this check"
	count=0
	while IFS= read -r tag; do
		count=$((count + 1))
		[[ "${tag}" == "${want}" ]] || fail "${tree} has the commit tag \"${tag}\"; committag.json has ${want}"
	done <<<"${found}"
	summary+=("${count} in .next/${dir}")
done
echo "check-committag: ${want}, ${summary[0]} and ${summary[1]}"
