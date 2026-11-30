// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // image.Decode reads the optimiser's GIFs
	_ "image/jpeg"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/divbast/ci/harness"
)

// The image fixtures `just fixtures` makes (test/fixtures), and where a
// test mounts them, read-only, for Next to serve as public files: a
// mount for this suite alone, which the image never has.
const (
	imageFixtures = "../fixtures/images"
	publicFixture = "/app/public/divbast-test"
)

// fixturesMount is the image fixtures at publicFixture, read-only.
func fixturesMount(tb testing.TB) harness.Mount {
	tb.Helper()
	dir, err := filepath.Abs(imageFixtures)
	if err != nil {
		tb.Fatal(err)
	}
	return harness.Mount{Source: dir, Target: publicFixture, ReadOnly: true}
}

// fixture is the image fixture name's bytes.
func fixture(tb testing.TB, name string) []byte {
	tb.Helper()
	b, err := os.ReadFile(filepath.Join(imageFixtures, name)) //nolint:gosec // G304: a committed fixture, by a name the test gives
	if err != nil {
		tb.Fatal(err)
	}
	return b
}

// Accept headers: a browser's that takes WebP, and one that does not,
// naming no wildcard, which Next would read as taking WebP too.
const (
	acceptWebP   = "image/avif,image/webp,image/apng,image/*,*/*;q=0.8"
	acceptNoWebP = "image/png,image/jpeg,image/gif"
)

// optimise asks Next's image optimiser in s for the fixture name, 64
// pixels wide, at quality 75, as Next's own loader asks, with accept, and
// returns its answer's type and bytes.
func optimise(tb testing.TB, s *seerr, name, accept string) (typ string, body []byte) {
	tb.Helper()
	path := "/_next/image?url=" + url.QueryEscape("/divbast-test/"+name) + "&w=64&q=75"
	a, err := inHTTP(tb.Context(), s.C, http.MethodGet, loopbackOrigin+path, map[string]string{"Accept": accept}, "")
	if err != nil {
		tb.Fatal(err)
	}
	if a.Status != http.StatusOK {
		tb.Fatalf("GET %s answered %d: %s", path, a.Status, harness.Clip(a.Body))
	}
	b, err := base64.StdEncoding.DecodeString(a.Body)
	if err != nil {
		tb.Fatalf("GET %s answered %s, not an image: %s", path, a.Type, harness.Clip(a.Body))
	}
	return a.Type, b
}

// The first bytes of each format the optimiser writes, past JPEG's and
// PNG's: a WebP file's RIFF header (its type at 8), a GIF's, and a TIFF's
// in either byte order.
var (
	riffMagic   = []byte("RIFF")
	webpMagic   = []byte("WEBP")
	gifMagic    = []byte("GIF8")
	tiffMagicLE = []byte("II*\x00")
	tiffMagicBE = []byte("MM\x00*")
)

// formatOf names the format b's first bytes say, or "" for none of the
// optimiser's.
func formatOf(b []byte) string {
	switch {
	case len(b) >= 12 && bytes.HasPrefix(b, riffMagic) && bytes.Equal(b[8:12], webpMagic):
		return "image/webp"
	case bytes.HasPrefix(b, jpegMagic):
		return "image/jpeg"
	case bytes.HasPrefix(b, pngMagic):
		return "image/png"
	case bytes.HasPrefix(b, gifMagic):
		return "image/gif"
	case bytes.HasPrefix(b, tiffMagicLE), bytes.HasPrefix(b, tiffMagicBE):
		return "image/tiff"
	}
	return ""
}

// sizeOf is the width and height b's header gives: by Go's own decoders
// for JPEG, PNG and GIF, and from the file's own header for WebP and
// TIFF, which Go's standard library does not read.
func sizeOf(b []byte) (w, h int, err error) {
	switch formatOf(b) {
	case "image/tiff":
		return tiffSize(b)
	case "image/webp":
	default:
		c, _, cerr := image.DecodeConfig(bytes.NewReader(b))
		return c.Width, c.Height, cerr
	}
	if len(b) < 30 {
		return 0, 0, errors.New("a WebP file too short for its header")
	}
	// Little-endian, as RIFF is; the package binary is contract_test.go's name
	le16 := func(at int) int { return int(b[at]) | int(b[at+1])<<8 }
	le24 := func(at int) int { return le16(at) | int(b[at+2])<<16 }
	switch string(b[12:16]) {
	case "VP8 ": // a lossy frame: its size follows the start code 9d 01 2a
		return le16(26) & 0x3fff, le16(28) & 0x3fff, nil
	case "VP8L": // lossless: 14 bits each, less one, after the signature 0x2f
		bits := le24(21) | int(b[24])<<24
		return bits&0x3fff + 1, bits>>14&0x3fff + 1, nil
	case "VP8X": // extended: 24 bits each, less one
		return le24(24) + 1, le24(27) + 1, nil
	}
	return 0, 0, fmt.Errorf("a WebP file with a first chunk %q", b[12:16])
}

// tiffSize reads the ImageWidth (256) and ImageLength (257) tags of a
// TIFF file's first IFD, each a SHORT or a LONG, in the file's byte order.
func tiffSize(b []byte) (w, h int, err error) {
	if len(b) < 8 {
		return 0, 0, errors.New("a TIFF file too short for its header")
	}
	u16 := func(at int) int { return int(b[at])<<8 | int(b[at+1]) }
	if b[0] == 'I' {
		u16 = func(at int) int { return int(b[at]) | int(b[at+1])<<8 }
	}
	u32 := func(at int) int { return u16(at)<<16 | u16(at+2) }
	if b[0] == 'I' {
		u32 = func(at int) int { return u16(at) | u16(at+2)<<16 }
	}
	ifd := u32(4)
	if ifd+2 > len(b) {
		return 0, 0, errors.New("a TIFF file whose first IFD is past its end")
	}
	for i := range u16(ifd) {
		e := ifd + 2 + 12*i
		if e+12 > len(b) {
			return 0, 0, errors.New("a TIFF file whose first IFD runs past its end")
		}
		v := u32(e + 8)
		if u16(e+2) == 3 { // SHORT: the value's first two bytes
			v = u16(e + 8)
		}
		switch u16(e) {
		case 256:
			w = v
		case 257:
			h = v
		}
	}
	if w == 0 || h == 0 {
		return 0, 0, errors.New("a TIFF file with no ImageWidth or ImageLength")
	}
	return w, h, nil
}

// optimised is one optimiser answer a test expects: the fixture, the
// Accept it is asked with, and the type, width and height it must come
// back as, a height of 0 left unchecked.
type optimised struct {
	name, accept, want string
	width, height      int
}

// TestOptimiserFormats is Next's image optimiser, /_next/image, on every
// format it decodes, through sharp and the libvips the image builds,
// with one GLib in the process: the fixtures are public files of a
// read-only mount, asked for 64 pixels wide. With WebP in Accept, the
// JPEG, the PNG, the still GIF, the WebP, the AVIF and the TIFF come back
// WebP. Without it, JPEG stays JPEG, PNG stays PNG, a palette one from
// libimagequant, GIF stays GIF, TIFF stays TIFF, and WebP and AVIF come
// back JPEG. Each is resized: 64 wide. The animated GIF and the HEIC,
// whose HEVC the image cannot decode, come back as they are, byte for
// byte, which Next does before it decodes either. orient6.jpg comes back
// turned upright by its Exif orientation, 64 wide and 128 high, where its
// pixels are stored 128 wide and 64 high. icc.png's colours come back
// turned from its Adobe RGB profile into sRGB. Nothing logs a GLib
// warning, which two GObject type systems in one process print.
func TestOptimiserFormats(t *testing.T) {
	t.Parallel()
	e, img := underTest(t)
	tb := redacting(t)
	s := startSeerr(tb, e, img, harness.Contract(tmpfsSize), configVolume(tb, e), fixturesMount(tb))
	checks := harness.NewChecks(tb)

	stored, _, err := image.DecodeConfig(bytes.NewReader(fixture(tb, "orient6.jpg")))
	if err != nil {
		tb.Fatal(err)
	}
	harness.Equal(checks, "orient6.jpg's pixels are stored 128 by 64", "128x64", fmt.Sprintf("%dx%d", stored.Width, stored.Height))

	for _, c := range []optimised{
		{"orient6.jpg", acceptWebP, "image/webp", 64, 128},
		{"icc.png", acceptWebP, "image/webp", 64, 0},
		{"static.gif", acceptWebP, "image/webp", 64, 0},
		{"still.webp", acceptWebP, "image/webp", 64, 0},
		{"still.avif", acceptWebP, "image/webp", 64, 0},
		{"still.tiff", acceptWebP, "image/webp", 64, 0},
		{"orient6.jpg", acceptNoWebP, "image/jpeg", 64, 128},
		{"icc.png", acceptNoWebP, "image/png", 64, 0},
		{"static.gif", acceptNoWebP, "image/gif", 64, 0},
		{"still.tiff", acceptNoWebP, "image/tiff", 64, 0},
		{"still.webp", acceptNoWebP, "image/jpeg", 64, 0},
		{"still.avif", acceptNoWebP, "image/jpeg", 64, 0},
	} {
		what := fmt.Sprintf("%s, Accept %s", c.name, c.accept)
		typ, b := optimise(tb, s, c.name, c.accept)
		checks.True(what+": comes back "+c.want, typ == c.want && formatOf(b) == c.want, typ+", "+formatOf(b))
		size := "is 64 wide"
		if c.height != 0 {
			size += ", and 128 high: turned upright"
		}
		w, h, serr := sizeOf(b)
		checks.True(what+": "+size, serr == nil && w == c.width && (c.height == 0 || h == c.height),
			fmt.Sprintf("%dx%d %s", w, h, errString(serr)))
	}

	_, quantised := optimise(tb, s, "icc.png", acceptNoWebP)
	colourType := "none: the answer is too short"
	if len(quantised) > 25 {
		colourType = strconv.Itoa(int(quantised[25]))
	}
	checks.True("icc.png, as PNG: a palette image (colour type 3), as libimagequant makes", colourType == "3",
		"IHDR colour type "+colourType)
	iccTurned(tb, quantised)

	for name, want := range map[string]string{"anim.gif": "image/gif", "still.heic": "image/heic"} {
		for _, accept := range []string{acceptWebP, acceptNoWebP} {
			typ, b := optimise(tb, s, name, accept)
			checks.True(fmt.Sprintf("%s, Accept %s: comes back as it is, %s", name, accept, want),
				typ == want && bytes.Equal(b, fixture(tb, name)), fmt.Sprintf("%s, %d bytes, the fixture %d", typ, len(b), len(fixture(tb, name))))
		}
	}
	harness.LogLacks(tb, s.C, "Seerr's log has no GLib warning", "GLib")
	harness.LogLacks(tb, s.C, "Seerr's log has no VIPS warning", "VIPS")
}

// iccTurned checks icc.png's colours come back turned into sRGB, in out,
// its optimised PNG, 64 by 43: Go's decoder, which reads no profile, gives
// the fixture's own numbers, and a pixel near the left edge, a bright
// blue, has its red come back far lower once its Adobe RGB is sRGB.
// Without Little CMS, or with the profile dropped, it comes back the same.
func iccTurned(tb testing.TB, out []byte) {
	tb.Helper()
	src, err := png.Decode(bytes.NewReader(fixture(tb, "icc.png")))
	if err != nil {
		tb.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		harness.NewChecks(tb).True("icc.png's optimised PNG decodes", false, err.Error())
		return
	}
	// (2, 40) of 64 by 43 is (4, 74) of 120 by 80, below the dark bar
	r0, _, _, _ := src.At(4, 74).RGBA()
	r1, _, _, _ := got.At(2, 40).RGBA()
	before, after := int(r0>>8), int(r1>>8)
	harness.NewChecks(tb).True("icc.png's colours are turned into sRGB: the left edge's red drops by 20 or more",
		before-after >= 20, fmt.Sprintf("red %d in the file, %d out", before, after))
}

// TestOptimiserCacheInConfig is Next's image cache on a fresh named
// volume, where /config/cache/next exists only once
// divbast-seerr serve has made it: the first image the optimiser makes
// is a miss, cached under /config/cache/next/images, and the same image
// again is a hit, read from there; Seerr's log has no ENOENT, EROFS, or
// "Failed to write image to cache".
func TestOptimiserCacheInConfig(t *testing.T) {
	t.Parallel()
	e, img := underTest(t)
	tb := redacting(t)
	s := startSeerr(tb, e, img, harness.Contract(tmpfsSize), configVolume(tb, e))
	checks := harness.NewChecks(tb)
	harness.Equal(checks, "nothing is cached before the first image", "none", none(optimiserCache(tb, s)))

	first := optimisedIcon(tb, s)
	checks.True("the first image is made, as WebP, and missed the cache", first.Status == http.StatusOK && first.Type == "image/webp" &&
		first.Cache == "MISS", fmt.Sprintf("%d %s %s", first.Status, first.Type, first.Cache))
	cached := optimiserCache(tb, s)
	checks.True("it is cached under /config/cache/next/images", len(cached) > 0, none(cached))
	again := optimisedIcon(tb, s)
	checks.True("the same image again is read from the cache", again.Status == http.StatusOK && again.Cache == "HIT" &&
		again.Body == first.Body, again.Cache)
	logHasLine(tb, s.C, readyLine)
	for _, needle := range []string{"ENOENT", "EROFS", "Failed to write image to cache"} {
		harness.LogLacks(tb, s.C, "Seerr's log does not say "+needle, needle)
	}
}
