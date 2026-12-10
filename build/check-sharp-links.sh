#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# Usage: check-sharp-links.sh MODULE LIBVIPS_CPP
#
# Fails unless sharp's MODULE, as built against the libvips carrier, links
# the one GLib there is: the one libvips.so.42 holds and gives
# libvips-cpp.so.42 and sharp. A second GLib in the process, one MODULE
# needs or holds itself, makes two GObject type systems, and the first
# image sharp transforms fails. So MODULE must:
#   - need libvips-cpp.so.42 and libvips.so.42, and nothing else but the C
#     and C++ runtimes (libstdc++, libgcc_s, libc, libm and glibc's
#     loader);
#   - define no GLib function, whose names start g_;
#   - take at least one GLib function from outside itself, which a GLib
#     linked in with its symbols hidden would leave it no need to;
#   - find the two libraries through RUNPATH /usr/local/lib/libvips,
#     where the runtime holds the carrier's /lib, and never an RPATH.
# And the carrier's LIBVIPS_CPP must define no GLib function either, so a
# carrier that moved a GLib into it fails here too. It lists each fault on
# its own ERROR line. On success it prints what MODULE needs, and exits 0.
set -euo pipefail
shopt -s inherit_errexit
export LC_ALL=C

FAILED=0

fail() {
	echo "ERROR: ${1}" >&2
	FAILED=1
}

if (($# != 2)); then
	echo "usage: check-sharp-links.sh MODULE LIBVIPS_CPP" >&2
	exit 2
fi
module=$1
cpp=$2
runpath=/usr/local/lib/libvips

if ! dynamic=$(readelf -d "${module}") || ! defined=$(nm -D --defined-only "${module}") || ! undefined=$(nm -D --undefined-only "${module}"); then
	echo "ERROR: readelf cannot read ${module} as an ELF file" >&2
	exit 1
fi
if ! cppdefined=$(nm -D --defined-only "${cpp}"); then
	echo "ERROR: nm cannot read ${cpp} as an ELF file" >&2
	exit 1
fi

allowed=" libvips-cpp.so.42 libvips.so.42 libstdc++.so.6 libgcc_s.so.1 libc.so.6 libm.so.6 ld-linux-aarch64.so.1 ld-linux-x86-64.so.2 "
libs=$(sed -nE 's/^.*\(NEEDED\).*\[(.*)\]$/\1/p' <<<"${dynamic}")
needs=()
while IFS= read -r lib; do
	[[ -n "${lib}" ]] || continue
	needs+=("${lib}")
	if [[ "${allowed}" != *" ${lib} "* ]]; then
		fail "${module} needs ${lib}: it may need only the carrier's libvips-cpp.so.42 and libvips.so.42, which hold the one GLib, and the C and C++ runtimes"
	fi
done <<<"${libs}"
for lib in libvips-cpp.so.42 libvips.so.42; do
	if [[ " ${needs[*]-} " != *" ${lib} "* ]]; then
		fail "${module} does not need ${lib}: it was not built against the carrier"
	fi
done

if grep -q '(RPATH)' <<<"${dynamic}"; then
	fail "${module} has an RPATH, which LD_LIBRARY_PATH cannot override: link it with -Wl,-rpath,${runpath} and the toolchain's default, RUNPATH"
fi
found=$(sed -nE 's/^.*\(RUNPATH\).*\[(.*)\]$/\1/p' <<<"${dynamic}")
if [[ "${found}" != "${runpath}" ]]; then
	fail "${module}: its RUNPATH is \"${found}\", not ${runpath}, where the runtime holds the carrier's libraries"
fi

# GLib's functions by name, @VERSION dropped, from nm's lines.
glib() {
	awk '{ sub(/@.*/, "", $NF) } $NF ~ /^g_/ { print $NF }' <<<"${1}"
}
for file in "${module}" "${cpp}"; do
	symbols=${defined}
	[[ "${file}" == "${module}" ]] || symbols=${cppdefined}
	names=$(glib "${symbols}")
	while IFS= read -r symbol; do
		[[ -z "${symbol}" ]] || fail "${file} defines GLib's ${symbol}: a GLib of its own beside the one in libvips.so.42 makes two GObject type systems"
	done <<<"${names}"
done
names=$(glib "${undefined}")
taken=0
while IFS= read -r symbol; do
	[[ -z "${symbol}" ]] || taken=$((taken + 1))
done <<<"${names}"
if ((taken == 0)); then
	fail "${module} takes no GLib function from outside itself: it holds a GLib of its own, with its symbols hidden, beside the one in libvips.so.42"
fi

if ((FAILED)); then
	exit 1
fi
echo "check-sharp-links: ${module} needs ${needs[*]}, finds them through RUNPATH ${runpath}, takes ${taken} GLib functions from outside itself and defines none, and ${cpp} defines none"
