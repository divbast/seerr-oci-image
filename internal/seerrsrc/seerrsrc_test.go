// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package seerrsrc

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
)

// roundTrip is an http.RoundTripper that answers in memory, so that no
// wait of a test's is a real one.
type roundTrip func(*http.Request) *http.Response

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

// TestFile has the raw file service fail: the API is asked once every try
// failed and there is a token, never after a 404.
func TestFile(t *testing.T) {
	t.Parallel()
	const commit = "18a90b4ed962cc56abc9087e305da5c18a3c7275"
	for _, tt := range []struct {
		name, token string
		status      int
		wantAsked   string
		wantErr     []string
	}{
		{"unavailable", "t0ken", http.StatusServiceUnavailable, "raw raw raw api", nil},
		{"no-token", "", http.StatusServiceUnavailable, "raw raw raw", []string{"503", "GITHUB_TOKEN is not set"}},
		{"not-found", "t0ken", http.StatusNotFound, "raw", []string{ErrNotFound.Error()}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var asked []string
				client := &http.Client{Transport: roundTrip(func(r *http.Request) *http.Response {
					asked = append(asked, r.URL.Host)
					answer := httptest.NewRecorder()
					if r.URL.Host == "raw" {
						answer.WriteHeader(tt.status)
					} else if r.URL.String() != "https://api/seerr/contents/.npmrc?ref="+commit || r.Header.Get("Authorization") != "Bearer t0ken" ||
						r.Header.Get("Accept") != "application/vnd.github.raw+json" {
						t.Errorf("asked the API for %s, without the token or the raw type", r.URL)
					}
					_, _ = answer.WriteString("the file")
					return answer.Result()
				})}
				repo := Repository{Raw: "https://raw/seerr", API: "https://api/seerr", Token: tt.token, client: client}
				body, err := repo.File(t.Context(), commit, ".npmrc")
				if got := strings.Join(asked, " "); got != tt.wantAsked {
					t.Errorf("asked %s, want %s", got, tt.wantAsked)
				}
				if tt.wantErr == nil && (err != nil || string(body) != "the file") {
					t.Errorf("File() = %q, %v; want the file", body, err)
				}
				for _, want := range tt.wantErr {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("File() error = %v, want it to say %q", err, want)
					}
				}
			})
		})
	}
}
