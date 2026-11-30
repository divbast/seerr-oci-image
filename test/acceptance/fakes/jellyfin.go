// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"
)

// The fake Jellyfin's ids: its server, its one user, who administers it,
// that user's sign-in token, and its two libraries. Seerr takes a
// Jellyfin id as 32 hex digits.
const (
	jellyfinServerID = "f0000000000000000000000000000002"
	jellyfinUserID   = "f0000000000000000000000000000001"
	jellyfinToken    = "f0000000000000000000000000000003"
	filmsLibraryID   = "f00000000000000000000000000000a1"
	seriesLibraryID  = "f00000000000000000000000000000a2"
)

// avatarModified is when the user's picture last changed, which Seerr
// reads from Last-Modified as the picture's version.
var avatarModified = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

// jellyfin answers the calls Seerr makes of a Jellyfin server (Seerr's
// server/api/jellyfin.ts): the sign-in of its one administrator, the
// server's name and details, the API keys Seerr makes for itself, the
// libraries, the users, the administrator's picture, and the libraries'
// contents, which are empty. Every call but the sign-in and the public
// details needs a token the fake gave out.
type jellyfin struct {
	user, password string

	mu   sync.Mutex
	keys []map[string]string
}

func newJellyfin(user, password string) *jellyfin {
	return &jellyfin{user: user, password: password}
}

// tokenRE finds the token in the Authorization header Seerr sends:
// MediaBrowser Client="Seerr", …, Token="<token>".
var tokenRE = regexp.MustCompile(`Token="([^"]*)"`)

// authorised reports whether r carries the sign-in token or a key the
// fake made.
func (j *jellyfin) authorised(r *http.Request) bool {
	m := tokenRE.FindStringSubmatch(r.Header.Get("Authorization"))
	if m == nil {
		return false
	}
	if m[1] == jellyfinToken {
		return true
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.ContainsFunc(j.keys, func(k map[string]string) bool { return k["AccessToken"] == m[1] })
}

func (j *jellyfin) account() map[string]any {
	return map[string]any{
		"Id": jellyfinUserID, "Name": j.user, "ServerId": jellyfinServerID,
		"Policy":        map[string]any{"IsAdministrator": true},
		"Configuration": map[string]any{"GroupedFolders": []string{}},
	}
}

func (j *jellyfin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch route(r) {
	case "POST /users/authenticatebyname":
		var creds struct{ Username, Pw string }
		if err := json.NewDecoder(r.Body).Decode(&creds); err != nil || creds.Username != j.user || creds.Pw != j.password {
			writeJSON(w, http.StatusUnauthorized, nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"User": j.account(), "AccessToken": jellyfinToken})
		return
	case "GET /system/info/public":
		writeJSON(w, http.StatusOK, map[string]any{"ServerName": "divbast test Jellyfin", "Id": jellyfinServerID, "Version": "10.11.0"})
		return
	case "GET /userimage", "HEAD /userimage":
		// Jellyfin serves a user's picture to anyone
		if r.URL.Query().Get("UserId") != jellyfinUserID {
			writeJSON(w, http.StatusNotFound, nil)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Last-Modified", avatarModified.Format(http.TimeFormat))
		w.Header().Set("Content-Length", strconv.Itoa(len(avatarPNG)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(avatarPNG) // a failed write is Seerr's to see
		}
		return
	}
	if !j.authorised(r) {
		writeJSON(w, http.StatusUnauthorized, nil)
		return
	}
	switch route(r) {
	case "GET /system/info":
		writeJSON(w, http.StatusOK, map[string]any{
			"ServerName": "divbast test Jellyfin", "Id": jellyfinServerID, "Version": "10.11.0", "OperatingSystem": "Linux",
		})
	case "POST /auth/keys":
		j.mu.Lock()
		j.keys = append(j.keys, map[string]string{
			"AppName": r.URL.Query().Get("App"), "AccessToken": "f00000000000000000000000000000b" + strconv.Itoa(len(j.keys)),
		})
		j.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case "GET /auth/keys":
		j.mu.Lock()
		keys := slices.Clone(j.keys)
		j.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"Items": keys, "TotalRecordCount": len(keys)})
	case "GET /library/mediafolders":
		writeJSON(w, http.StatusOK, map[string]any{"Items": []map[string]string{
			{"Id": filmsLibraryID, "Name": "Films", "Type": "CollectionFolder", "CollectionType": "movies"},
			{"Id": seriesLibraryID, "Name": "Series", "Type": "CollectionFolder", "CollectionType": "tvshows"},
		}})
	case "GET /users":
		writeJSON(w, http.StatusOK, []any{j.account()})
	case "GET /users/" + jellyfinUserID, "GET /users/me":
		writeJSON(w, http.StatusOK, j.account())
	case "GET /items":
		writeJSON(w, http.StatusOK, map[string]any{"Items": []any{}, "TotalRecordCount": 0})
	case "GET /items/latest", "GET /users/" + jellyfinUserID + "/items/latest":
		writeJSON(w, http.StatusOK, []any{})
	default:
		writeJSON(w, http.StatusNotFound, nil)
	}
}
