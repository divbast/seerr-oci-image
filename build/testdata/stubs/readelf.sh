#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# Stands in for readelf in checks_test.go, for -d alone. Each module the
# test hands check-sharp-links is a file holding the path of a directory
# whose readelf-d.txt is the answer; testdata/sharp's is what GNU readelf
# 2.44 printed for sharp's module as the native stage built it, in DHI's
# Debian 13 toolchain. A directory with no answer is a file readelf
# cannot read.
set -euo pipefail

if [[ "${1-}" != -d ]]; then
	echo "stub readelf: no answer for ${*}" >&2
	exit 2
fi
answers=$(<"${2:?the module to read}")
if [[ ! -f "${answers}/readelf-d.txt" ]]; then
	echo "readelf: Error: Not an ELF file - it has the wrong magic bytes at the start" >&2
	exit 1
fi
cat "${answers}/readelf-d.txt"
