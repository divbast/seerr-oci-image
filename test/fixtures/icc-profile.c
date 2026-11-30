// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// icc-profile PATH writes an ICC profile to PATH with Little CMS: RGB with
// Adobe RGB (1998)'s primaries, a D65 white and a gamma of 563/256, wider
// than sRGB, so that an image which carries it changes colour when it is
// turned into sRGB. icc.png carries it. It runs in
// test/fixtures/Containerfile's build; make-fixtures.sh builds and runs it.
//
// Little CMS writes the time it made the profile into its header; this
// writes 2026-01-01T00:00:00 there instead, so that the same build makes
// the same bytes. The profile has no ID (an MD5 of the rest) to update.
#include <lcms2.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

int main(int argc, char **argv) {
	if (argc != 2) {
		fputs("usage: icc-profile PATH\n", stderr);
		return 2;
	}
	cmsCIExyY white;
	cmsWhitePointFromTemp(&white, 6504);
	cmsCIExyYTRIPLE primaries = {
		{0.6400, 0.3300, 1.0},
		{0.2100, 0.7100, 1.0},
		{0.1500, 0.0600, 1.0},
	};
	cmsToneCurve *gamma = cmsBuildGamma(NULL, 563.0 / 256.0);
	cmsToneCurve *curves[3] = {gamma, gamma, gamma};
	cmsHPROFILE p = cmsCreateRGBProfile(&white, &primaries, curves);
	cmsFreeToneCurve(gamma);
	cmsUInt32Number n = 0;
	if (p == NULL || !cmsSaveProfileToMem(p, NULL, &n)) {
		fputs("icc-profile: Little CMS could not make the profile\n", stderr);
		return 1;
	}
	unsigned char *b = malloc(n);
	if (b == NULL || !cmsSaveProfileToMem(p, b, &n) || n < 36) {
		fputs("icc-profile: Little CMS could not write the profile\n", stderr);
		return 1;
	}
	cmsCloseProfile(p);
	// The header's dateTimeNumber, at 24: six big-endian 16-bit numbers
	static const unsigned char created[12] = {0x07, 0xea, 0, 1, 0, 1, 0, 0, 0, 0, 0, 0};
	memcpy(b + 24, created, sizeof created);
	FILE *out = fopen(argv[1], "wb");
	if (out == NULL || fwrite(b, 1, n, out) != n || fclose(out) != 0) {
		fputs("icc-profile: could not write PATH\n", stderr);
		return 1;
	}
	free(b);
	return 0;
}
