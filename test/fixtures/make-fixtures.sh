#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# make-fixtures SRC OUT: writes the image optimiser's fixtures to OUT, each
# with a REUSE sidecar, from the programs in SRC. It runs in
# test/fixtures/Containerfile's build stage, on that stage's Go, Little
# CMS, libwebp, libtiff and libheif, never on the host. TestOptimiserFormats
# mounts OUT's files at /app/public/divbast-test.
#
# It writes:
#   icc.png      120 by 80, carrying an Adobe RGB (1998) profile that
#                icc-profile.c makes with Little CMS
#   orient6.jpg  128 by 64, with an Exif Orientation of 6
#   static.gif   120 by 80, one frame
#   anim.gif     32 by 32, two frames
#                (these four by make-images/main.go, on Go's own encoders)
#   still.webp   the 120 by 80 picture, lossy, by webp-encode.c on libwebp
#   still.avif   the same, by heif-enc with libheif's AOM encoder
#   still.heic   the same, HEVC, by heif-enc with libheif's x265 encoder
#   still.tiff   the same, uncompressed, by libtiff's ppm2tiff
set -euo pipefail

src="${1:?usage: make-fixtures SRC OUT}"
out="${2:?usage: make-fixtures SRC OUT}"
work="$(mktemp -d)"
mkdir -p "${out}"

gcc -O2 -Wall -Werror -o "${work}/icc-profile" "${src}/icc-profile.c" -llcms2
gcc -O2 -Wall -Werror -o "${work}/webp-encode" "${src}/webp-encode.c" -lwebp
"${work}/icc-profile" "${work}/profile.icc"
go run "${src}/make-images/main.go" "${work}" "${work}/profile.icc"
cp "${work}"/{icc.png,orient6.jpg,static.gif,anim.gif} "${out}/"

"${work}/webp-encode" "${work}/base.ppm" "${out}/still.webp"
heif-enc --avif -q 50 -o "${out}/still.avif" "${work}/base.png"
heif-enc --hevc -q 50 -o "${out}/still.heic" "${work}/base.png"
ppm2tiff -c none "${work}/base.ppm" "${out}/still.tiff"

for f in "${out}"/*; do
	size="$(stat -c %s "${f}")"
	if ((size >= 50000)); then
		echo "make-fixtures: ${f##*/} is ${size} bytes, and every fixture must be under 50000" >&2
		exit 1
	fi
	case "${f##*/}" in
	still.webp) by="webp-encode.c, on libwebp" ;;
	still.avif) by="heif-enc, with libheif's AOM encoder" ;;
	still.heic) by="heif-enc, with libheif's x265 encoder" ;;
	still.tiff) by="libtiff's ppm2tiff" ;;
	icc.png) by="make-images/main.go, with icc-profile.c's profile" ;;
	*) by="make-images/main.go" ;;
	esac
	printf 'SPDX-License-Identifier: BSD-2-Clause\nSPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>\nSPDX-FileComment: made by test/fixtures/make-fixtures.sh, with %s\n' "${by}" >"${f}.license"
done
