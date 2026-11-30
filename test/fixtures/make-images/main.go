// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command make-images writes the optimiser fixtures that Go's standard
// library can make, and the plain picture the others are made from, to
// the directory its first argument names. Its second argument is an ICC
// profile, which icc.png carries. It runs in test/fixtures/Containerfile's
// build, never on the host; make-fixtures.sh calls it.
//
// It writes:
//
//	base.png     the picture, 120 by 80, which heif-enc reads, and
//	base.ppm     the same, which webp-encode and ppm2tiff read; neither
//	             is committed
//	icc.png      the same picture with the ICC profile in an iCCP chunk
//	orient6.jpg  a 128 by 64 picture, stored as it is, with an Exif
//	             Orientation of 6: shown turned a quarter clockwise, it is
//	             64 wide and 128 high
//	static.gif   the picture as one GIF frame
//	anim.gif     two 32 by 32 frames, half a second each
package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"log"
	"os"
	"path/filepath"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 3 {
		log.Fatal("usage: make-images OUT PROFILE")
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		log.Fatal("make-images: ", err)
	}
}

// run writes every file into out, with profile in icc.png.
func run(out, profile string) error {
	icc, err := os.ReadFile(profile) //nolint:gosec // G304: the profile make-fixtures.sh made, in the build
	if err != nil {
		return err
	}
	base := picture(120, 80)
	var plain bytes.Buffer
	if werr := png.Encode(&plain, base); werr != nil {
		return werr
	}
	withICC, err := withICCP(plain.Bytes(), icc)
	if err != nil {
		return err
	}
	var jpg bytes.Buffer
	if werr := jpeg.Encode(&jpg, picture(128, 64), &jpeg.Options{Quality: 90}); werr != nil {
		return werr
	}
	var still, anim bytes.Buffer
	if werr := gif.Encode(&still, base, nil); werr != nil {
		return werr
	}
	if werr := gif.EncodeAll(&anim, frames()); werr != nil {
		return werr
	}
	for name, data := range map[string][]byte{
		"base.png": plain.Bytes(), "base.ppm": ppm(base), "icc.png": withICC, "orient6.jpg": withOrientation6(jpg.Bytes()),
		"static.gif": still.Bytes(), "anim.gif": anim.Bytes(),
	} {
		if err := os.WriteFile(filepath.Join(out, name), data, 0o644); err != nil { //nolint:gosec // G306: fixtures, committed and read by anyone
			return err
		}
	}
	return nil
}

// picture is a w by h picture with something in it to keep: a gradient
// from blue to orange, left to right, and a dark bar across its top
// quarter, so that a turned copy is told apart from an upright one.
func picture(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			c := color.RGBA{R: uint8(0x20 + 0xc0*x/w), G: uint8(0x60 + 0x40*y/h), B: uint8(0xe0 - 0xc0*x/w), A: 0xff} //nolint:gosec // G115: every value is under 0x100
			if y < h/4 {
				c = color.RGBA{R: 0x18, G: 0x18, B: 0x30, A: 0xff}
			}
			m.SetRGBA(x, y, c)
		}
	}
	return m
}

// ppm is m as a binary PPM, P6, with 255 as its maximum.
func ppm(m *image.RGBA) []byte {
	b := m.Bounds()
	out := fmt.Appendf(nil, "P6\n%d %d\n255\n", b.Dx(), b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := m.RGBAAt(x, y)
			out = append(out, c.R, c.G, c.B)
		}
	}
	return out
}

// frames are anim.gif's: a red square, then a blue one.
func frames() *gif.GIF {
	g := &gif.GIF{}
	for _, c := range []color.Color{color.RGBA{R: 0xd0, G: 0x20, B: 0x20, A: 0xff}, color.RGBA{R: 0x20, G: 0x20, B: 0xd0, A: 0xff}} {
		f := image.NewPaletted(image.Rect(0, 0, 32, 32), palette.Plan9)
		draw.Draw(f, f.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
		g.Image = append(g.Image, f)
		g.Delay = append(g.Delay, 50)
	}
	return g
}

// withICCP is the PNG file p with an iCCP chunk holding icc, which must
// come before the image data: just after IHDR, which Go writes first.
func withICCP(p, icc []byte) ([]byte, error) {
	const afterIHDR = 8 + 4 + 4 + 13 + 4 // the signature, then IHDR's length, type, data and CRC
	if len(p) < afterIHDR || string(p[12:16]) != "IHDR" {
		return nil, errors.New("the PNG does not begin with IHDR")
	}
	var data bytes.Buffer
	data.WriteString("divbast test profile\x00\x00") // the name, its end, and compression method 0
	z := zlib.NewWriter(&data)
	if _, err := z.Write(icc); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	chunk := binary.BigEndian.AppendUint32(nil, uint32(data.Len())) //nolint:gosec // G115: a profile is far under 4 GiB
	chunk = append(chunk, "iCCP"...)
	chunk = append(chunk, data.Bytes()...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	return bytes.Join([][]byte{p[:afterIHDR], chunk, p[afterIHDR:]}, nil), nil
}

// exifOrientation6 is an APP1 segment holding Exif with one tag,
// Orientation (0x0112), a SHORT of 6: turn a quarter clockwise to show.
var exifOrientation6 = []byte{
	0xff, 0xe1, 0x00, 0x22, // APP1, and its length, 34, which counts itself
	'E', 'x', 'i', 'f', 0, 0,
	'M', 'M', 0x00, 0x2a, 0x00, 0x00, 0x00, 0x08, // big-endian TIFF, its first IFD at 8
	0x00, 0x01, // one entry
	0x01, 0x12, 0x00, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, 0x06, 0x00, 0x00, // Orientation, SHORT, 1, 6
	0x00, 0x00, 0x00, 0x00, // no next IFD
}

// withOrientation6 is the JPEG file j with exifOrientation6 just after
// its start-of-image marker.
func withOrientation6(j []byte) []byte {
	return bytes.Join([][]byte{j[:2], exifOrientation6, j[2:]}, nil)
}
