#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# Stands in for nm in checks_test.go, for -D --defined-only alone. Each
# module the test hands check-sharp-links is a file holding the path of a
# directory whose nm-D.txt is the answer; testdata/sharp's is what GNU nm
# 2.44 printed for sharp's module as the native stage built it.
set -euo pipefail

if [[ "${1-}" != -D || "${2-}" != --defined-only ]]; then
	echo "stub nm: no answer for ${*}" >&2
	exit 2
fi
answers=$(<"${3:?the module to read}")
if [[ ! -f "${answers}/nm-D.txt" ]]; then
	echo "nm: ${3}: file format not recognized" >&2
	exit 1
fi
cat "${answers}/nm-D.txt"
