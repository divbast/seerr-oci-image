// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package probe

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// answer is a server that answers GET /api/v1/settings/public with status
// and body, and 404 to every other path and method, so a probe that asks
// for the wrong one fails.
func answer(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/settings/public" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if status == http.StatusTemporaryRedirect {
			w.Header().Set("Location", "/setup")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestHealthPublicSettings: health is Seerr's public settings answering
// 200 and a JSON object whose initialized is true or false, as Seerr
// answers before its setup and after it; anything else is one
// "settings:" line that says what came back.
func TestHealthPublicSettings(t *testing.T) {
	t.Parallel()
	const within = 300 * time.Millisecond
	// A port nothing listens on
	closed := func() string {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		_ = l.Close()
		return "http://" + addr
	}
	// A listener that accepts and never answers
	silent := func() string {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				t.Cleanup(func() { _ = c.Close() })
			}
		}()
		return "http://" + l.Addr().String()
	}
	const want = `, want 200 and a JSON object whose initialized is true or false` + "\n"
	const line = `settings: GET /api/v1/settings/public answered `
	for _, tt := range []struct {
		name, origin string
		wantCode     int
		want         string
	}{
		// Before setup, as a fresh /config gives it
		{"before-setup", answer(t, 200, `{"initialized":false,"applicationTitle":"Seerr","locale":"en","movie4kEnabled":false}`), 0, ""},
		{"after-setup", answer(t, 200, "{\"applicationTitle\":\"Seerr\",\"initialized\":true}\n"), 0, ""},
		{"empty-object", answer(t, 200, `{}`), 1, line + `200 "{}"` + want},
		{"not-a-boolean", answer(t, 200, `{"initialized":"no"}`), 1, line + `200 "{\"initialized\":\"no\"}"` + want},
		{"null", answer(t, 200, `{"initialized":null}`), 1, line + `200 "{\"initialized\":null}"` + want},
		{"number", answer(t, 200, `{"initialized":1}`), 1, line + `200 "{\"initialized\":1}"` + want},
		{"array", answer(t, 200, `[]`), 1, line + `200 "[]"` + want},
		{"not-json", answer(t, 200, "OK"), 1, line + `200 "OK"` + want},
		{"trailing-data", answer(t, 200, `{"initialized":true} {}`), 1, line + `200 "{\"initialized\":true} {}"` + want},
		// A long answer, an HTML page say, is cut short in the line
		{"long", answer(t, 200, strings.Repeat("x", 1000)), 1, line + `200 "` + strings.Repeat("x", 128) + `"…` + want},
		{"redirect", answer(t, 307, ""), 1, line + `307 ""` + want},
		{"error", answer(t, 500, `{"initialized":true}`), 1, line + `500 "{\"initialized\":true}"` + want},
		{"refused", closed(), 1, "settings: "},
		{"silent", silent(), 1, "settings: "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer
			at := time.Now()
			code := Probe(t.Context(), Options{Origin: tt.origin, Within: within}, &stderr)
			took := time.Since(at)
			if code != tt.wantCode {
				t.Errorf("Probe() = %d, want %d; stderr %q", code, tt.wantCode, stderr.String())
			}
			if tt.want == "" && stderr.Len() > 0 || !strings.HasPrefix(stderr.String(), tt.want) {
				t.Errorf("stderr = %q, want it to start %q", stderr.String(), tt.want)
			}
			if n := strings.Count(stderr.String(), "\n"); tt.wantCode == 1 && n != 1 {
				t.Errorf("stderr = %q, %d lines; want one", stderr.String(), n)
			}
			if took > within+time.Second {
				t.Errorf("Probe() took %v, past its budget of %v", took, within)
			}
		})
	}
}
