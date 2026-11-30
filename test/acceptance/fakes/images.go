// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"strconv"
	"strings"
)

// posterJPEG is every picture image.tmdb.org serves here, and avatarPNG
// the Jellyfin user's: each a small image of one colour, made at start.
var posterJPEG, avatarPNG = encode(jpegOf), encode(pngOf)

func jpegOf(b *bytes.Buffer, m image.Image) error { return jpeg.Encode(b, m, nil) }

func pngOf(b *bytes.Buffer, m image.Image) error { return png.Encode(b, m) }

// encode is a 16 by 16 image of one colour, written by write.
func encode(write func(*bytes.Buffer, image.Image) error) []byte {
	m := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for x := range 16 {
		for y := range 16 {
			m.Set(x, y, color.RGBA{R: 0x20, G: 0x60, B: 0xa0, A: 0xff})
		}
	}
	var b bytes.Buffer
	if err := write(&b, m); err != nil {
		panic(err) // an in-memory image of a fixed size always encodes
	}
	return b.Bytes()
}

// tmdbImages answers any picture path under /t/p/ with posterJPEG, as
// image.tmdb.org answers one in any size.
func tmdbImages() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, "/t/p/") || !strings.HasSuffix(r.URL.Path, ".jpg") {
			writeJSON(w, http.StatusNotFound, nil)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Content-Length", strconv.Itoa(len(posterJPEG)))
		w.Header().Set("Cache-Control", "public, max-age=31536000")
		_, _ = w.Write(posterJPEG) // a failed write is Seerr's to see
	})
}
