#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# Stands in for nm in checks_test.go, for -D --defined-only and
# -D --undefined-only alone. Each library the test hands check-sharp-links
# is a file holding the path of a directory whose nm-D.txt and nm-U.txt
# are the answers; testdata/sharp's are what GNU nm 2.44 printed for
# sharp's module as the native stage built it, and testdata/libvips-cpp's
# nm-D.txt what it printed for the carrier's libvips-cpp.so.42.
set -euo pipefail

case "${1-} ${2-}" in
"-D --defined-only") answer=nm-D.txt ;;
"-D --undefined-only") answer=nm-U.txt ;;
*)
	echo "stub nm: no answer for ${*}" >&2
	exit 2
	;;
esac
answers=$(<"${3:?the library to read}")
if [[ ! -f "${answers}/${answer}" ]]; then
	echo "nm: ${3}: file format not recognized" >&2
	exit 1
fi
cat "${answers}/${answer}"
