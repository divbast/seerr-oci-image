// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// webp-encode IN OUT writes IN, a binary PPM (P6, 255 as its maximum),
// to OUT as a lossy WebP at quality 80, with libwebp's simple encoding
// API. DHI's webp package, with cwebp, needs a GLUT library that DHI does
// not ship, so make-fixtures.sh builds this instead, in
// test/fixtures/Containerfile's build.
#include <stdio.h>
#include <stdlib.h>
#include <webp/encode.h>

int main(int argc, char **argv) {
	if (argc != 3) {
		fputs("usage: webp-encode IN OUT\n", stderr);
		return 2;
	}
	FILE *in = fopen(argv[1], "rb");
	int w = 0, h = 0, max = 0;
	if (in == NULL || fscanf(in, "P6 %d %d %d", &w, &h, &max) != 3 || max != 255 || w <= 0 || h <= 0 ||
	    fgetc(in) == EOF) {
		fputs("webp-encode: IN is not a binary PPM with 255 as its maximum\n", stderr);
		return 1;
	}
	size_t size = (size_t)w * (size_t)h * 3;
	uint8_t *rgb = malloc(size);
	if (rgb == NULL || fread(rgb, 1, size, in) != size) {
		fputs("webp-encode: IN is short\n", stderr);
		return 1;
	}
	fclose(in);
	uint8_t *webp = NULL;
	size_t n = WebPEncodeRGB(rgb, w, h, w * 3, 80, &webp);
	FILE *out = fopen(argv[2], "wb");
	if (n == 0 || out == NULL || fwrite(webp, 1, n, out) != n || fclose(out) != 0) {
		fputs("webp-encode: could not encode or write OUT\n", stderr);
		return 1;
	}
	WebPFree(webp);
	free(rgb);
	return 0;
}
