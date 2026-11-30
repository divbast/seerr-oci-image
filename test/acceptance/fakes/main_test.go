// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestCertificates: the certificate the fakes write verifies, against
// the authority they write beside it alone, for every name they answer
// to, and for no other; and its key is the owner's alone.
func TestCertificates(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if _, err := writeCertificates(dir); err != nil {
		t.Fatal(err)
	}
	read := func(name string) *x509.Certificate {
		data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: a file this test's own temporary directory holds
		if err != nil {
			t.Fatal(err)
		}
		block, _ := pem.Decode(data)
		if block == nil {
			t.Fatalf("%s holds no PEM block", name)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	roots := x509.NewCertPool()
	roots.AddCert(read("ca.pem"))
	leaf := read("tls.crt")
	for _, name := range certNames {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
			t.Errorf("the certificate does not verify for %s: %v", name, err)
		}
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "example.com"}); err == nil {
		t.Error("the certificate verifies for example.com, a name the fakes do not answer to")
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: x509.NewCertPool(), DNSName: certNames[0]}); err == nil {
		t.Error("the certificate verifies with no authority trusted")
	}
	st, err := os.Stat(filepath.Join(dir, "tls.key"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("tls.key has mode %v, want 0600: PostgreSQL refuses a key others can read", st.Mode().Perm())
	}
}

// status is what h answers req.
func status(h http.Handler, req *http.Request) (code int, body string) {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

// TestRefusals: each fake that takes a secret refuses a call without it,
// or with a wrong one, as the server it stands for does.
func TestRefusals(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		h   http.Handler
		req *http.Request
	}{
		"jellyfin, a wrong password": {newJellyfin("admin", "right"), httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/Users/AuthenticateByName",
			strings.NewReader(`{"Username":"admin","Pw":"wrong"}`))},
		"jellyfin, no token": {newJellyfin("admin", "right"), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/System/Info", http.NoBody)},
		"plex.tv, no token":  {plexTV("token"), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/users/account.json", http.NoBody)},
		"plex, no token":     {plexServer("token"), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)},
		"radarr, a wrong key": {newArr("radarr", "key"), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v3/system/status?apikey=wrong",
			http.NoBody)},
		"tmdb, no api_key": {tmdbAPI(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/3/movie/"+strconv.Itoa(filmID), http.NoBody)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if code, _ := status(c.h, c.req); code != http.StatusUnauthorized {
				t.Errorf("got %d, want 401", code)
			}
		})
	}
}

// TestArrAdds: an add without the fake's quality profile and root
// folder is refused; what Seerr adds with them, a fake *arr lists and
// looks up from then on, with an id.
func TestArrAdds(t *testing.T) {
	t.Parallel()
	a := newArr("radarr", "key")
	if code, _ := status(a, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v3/movie?apikey=key",
		strings.NewReader(`{"tmdbId":990001}`))); code != http.StatusBadRequest {
		t.Errorf("an add with no profile or folder answered %d, want 400", code)
	}
	code, _ := status(a, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v3/movie?apikey=key", strings.NewReader(`{"tmdbId":990001,"qualityProfileId":1,"rootFolderPath":"/media"}`)))
	if code != http.StatusCreated {
		t.Fatalf("adding a film answered %d, want 201", code)
	}
	for _, path := range []string{"/api/v3/movie?apikey=key", "/api/v3/movie/lookup?apikey=key&term=tmdb:990001"} {
		_, body := status(a, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody))
		var got []struct {
			ID     int `json:"id"`
			TmdbID int `json:"tmdbId"`
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil || len(got) != 1 || got[0].ID != 1 || got[0].TmdbID != filmID {
			t.Errorf("GET %s answered %s, want the film added, with id 1", path, body)
		}
	}
}

// TestTMDBFiles: every file the fake TMDB serves is a JSON object, and
// every one is served.
func TestTMDBFiles(t *testing.T) {
	t.Parallel()
	names, err := fs.Glob(tmdbFiles, "tmdb/*.json")
	if err != nil || len(names) == 0 {
		t.Fatalf("no TMDB files: %v", err)
	}
	served := map[string]bool{}
	for _, path := range []string{
		"/3/discover/movie", "/3/discover/tv", "/3/search/multi", "/3/movie/" + strconv.Itoa(filmID), "/3/tv/" + strconv.Itoa(seriesID),
		"/3/find/" + strconv.Itoa(seriesTVDBID),
	} {
		code, body := status(tmdbAPI(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, path+"?api_key=k&query=Fixture",
			http.NoBody))
		var v map[string]any
		if code != http.StatusOK || json.Unmarshal([]byte(body), &v) != nil {
			t.Errorf("GET %s answered %d, not a JSON object", path, code)
		}
		if name, ok := strings.CutPrefix(path, "/3/search/"); ok && !strings.Contains(body, `"total_results": 2`) {
			t.Errorf("the %s search for Fixture found %s, want both fixtures", name, body)
		}
		served[body] = true
	}
	if _, body := status(tmdbAPI(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/3/search/multi?api_key=k&query=other",
		http.NoBody)); !strings.Contains(body, `"total_results":0`) {
		t.Errorf("a search for another word found %s, want nothing", body)
	}
	if len(served) != len(names) {
		t.Errorf("%d different answers for %d files", len(served), len(names))
	}
}
