// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package probe is the image's health check: Seerr answers with its
// public settings, and listens on every address, so the container's port
// reaches it.
//
// The public settings are upstream's own health check. Seerr answers them
// from memory, with no session, no database query and no request out,
// before its setup and after it. It follows no redirect, and reports one
// as the status it is: a check that followed it would pass on whatever
// answered there.
package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"syscall"
	"time"
)

// settingsPath is Seerr's public settings. It needs no API key.
const settingsPath = "/api/v1/settings/public"

// wanted is what an answer must be, as an error line says it.
const wanted = "200 and a JSON object whose initialized is true or false"

// shown is how much of an answer that is not wanted an error line quotes.
const shown = 128

// readAtMost bounds how much of an answer is read: Seerr's public
// settings are a few kilobytes. One cut short is not JSON, and fails.
const readAtMost = 1 << 20

// Options say where Seerr is, and how long it has to answer.
type Options struct {
	// Origin is Seerr's address from inside the container,
	// http://127.0.0.1:8080.
	Origin string
	Within time.Duration
	// Port, when not 0, is the port Seerr must listen on on every
	// address, as the network namespace that Proc, /proc, describes.
	Port int
	Proc string
}

// Probe asks Seerr for GET /api/v1/settings/public, and returns 0 when
// it answers 200 with a JSON object whose initialized is a boolean and,
// with o.Port set, listens on that port on every address, printing
// nothing. Otherwise it prints one "settings: <reason>" or
// "listen: <reason>" line to stderr, which is the only record of why, and
// returns 1. A request refused because Seerr listens on another address
// alone, which HOST can make it do, is the listen line, which says what
// to change.
func Probe(ctx context.Context, o Options, stderr io.Writer) int {
	// A failed write to stderr leaves nowhere better to report it.
	if err := settings(ctx, o); err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) && o.Port != 0 {
			if lerr := listening(o.Proc, o.Port); errors.Is(lerr, errNotEveryAddress) {
				_, _ = fmt.Fprintln(stderr, "listen:", lerr)
				return 1
			}
		}
		_, _ = fmt.Fprintln(stderr, "settings:", err)
		return 1
	}
	if o.Port == 0 {
		return 0
	}
	if err := listening(o.Proc, o.Port); err != nil {
		_, _ = fmt.Fprintln(stderr, "listen:", err)
		return 1
	}
	return 0
}

func settings(ctx context.Context, o Options) error {
	u, err := url.Parse(o.Origin)
	if err != nil {
		return err
	}
	u.Path = settingsPath
	ctx, cancel := context.WithTimeout(ctx, o.Within)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return err
	}
	resp, err := noRedirects.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }() // read-only, so nothing to lose
	body, err := io.ReadAll(io.LimitReader(resp.Body, readAtMost))
	if err != nil {
		return fmt.Errorf("GET %s: reading the answer: %w", u.Path, err)
	}
	if resp.StatusCode != http.StatusOK || !initialized(body) {
		return fmt.Errorf("GET %s answered %d %s, want %s", u.Path, resp.StatusCode, quote(body), wanted)
	}
	return nil
}

// initialized reports whether body is a JSON object, and nothing after
// it, whose member initialized is true or false: never null, which Go
// would read into a bool as false.
func initialized(body []byte) bool {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(body, &members); err != nil || members == nil {
		return false
	}
	v := bytes.TrimSpace(members["initialized"])
	return bytes.Equal(v, []byte("true")) || bytes.Equal(v, []byte("false"))
}

// quote is body as a Go string, its first shown bytes alone when it is
// longer, then an ellipsis.
func quote(body []byte) string {
	if len(body) <= shown {
		return fmt.Sprintf("%q", body)
	}
	return fmt.Sprintf("%q…", body[:shown])
}

// noRedirects reports a redirect as its status instead of following it.
//
// It has a transport of its own, which keeps no connection open between
// requests. Go puts the connection of an answer with no body, such as a
// redirect, back in its pool of idle connections before it hands that
// answer over; whoever closes that pool's idle connections then fails a
// request that was answered. http.DefaultTransport's pool is the whole
// process's, and httptest.Server.Close closes it. The probe sends one
// request, once, to loopback: it has no use for a pool.
var noRedirects = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport:     &http.Transport{DisableKeepAlives: true},
}
