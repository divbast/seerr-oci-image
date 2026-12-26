// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package seerrsrc reads the files of Seerr's repository from GitHub, for
// cmd/divbast-pins and test/upstream. The image does not use it.
package seerrsrc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// ErrNotFound is a 404: Seerr has no such file at that commit.
var ErrNotFound = errors.New("not found")

// errAgain is a failure trying again could fix: no answer, a 429 or a 5xx.
var errAgain = errors.New("no answer to use")

// within bounds each try.
const within = 20 * time.Second

// Repository is where Seerr's files are read from.
type Repository struct {
	// Raw is the repository's URL on GitHub's raw file service, and API
	// its URL on GitHub's REST API.
	Raw, API string
	// Token is what the API is asked with.
	Token string
	// client sends each request; nil means http.DefaultClient.
	client *http.Client
}

// GitHub is Seerr's repository, with the token GITHUB_TOKEN holds.
func GitHub() Repository {
	return Repository{
		Raw:   "https://raw.githubusercontent.com/seerr-team/seerr",
		API:   "https://api.github.com/repos/seerr-team/seerr",
		Token: os.Getenv("GITHUB_TOKEN"),
	}
}

// File returns the file at path as Seerr has it at commit, or
// ErrNotFound. The raw file service gets three tries, and when each finds
// no answer, a 429 or a 5xx, the API, which serves the same file, gets
// one, if there is a token. Any other failure is final.
func (r Repository) File(ctx context.Context, commit, path string) ([]byte, error) {
	var raw error
	for try := range 3 {
		select {
		case <-ctx.Done():
			return nil, errors.Join(raw, ctx.Err())
		case <-time.After(time.Duration(try) * 5 * time.Second):
		}
		var body []byte
		if body, raw = r.get(ctx, r.Raw+"/"+commit+"/"+path, nil); !errors.Is(raw, errAgain) {
			return body, raw
		}
	}
	if r.Token == "" {
		return nil, fmt.Errorf("%w; and GitHub's API was not asked for it, since GITHUB_TOKEN is not set", raw)
	}
	body, err := r.get(ctx, r.API+"/contents/"+path+"?ref="+commit, http.Header{
		"Accept": {"application/vnd.github.raw+json"}, "Authorization": {"Bearer " + r.Token},
	})
	if err != nil {
		return nil, fmt.Errorf("%w; and %w", raw, err)
	}
	return body, nil
}

// get downloads url, asked with header, and fails on any status but 200.
func (r Repository) get(ctx context.Context, url string, header http.Header) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, err
	}
	if header != nil {
		req.Header = header
	}
	resp, err := cmp.Or(r.client, http.DefaultClient).Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errAgain, err)
	}
	defer func() { _ = resp.Body.Close() }() // a read error is returned below
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("%s: %w", url, ErrNotFound)
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return nil, fmt.Errorf("%s: %w: %s", url, errAgain, resp.Status)
	default:
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %w", url, errAgain, err)
	}
	return body, nil
}
