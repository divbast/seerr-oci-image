// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// arr is a fake Sonarr 4 or Radarr 6, app saying which: it answers the
// calls Seerr makes of each (Seerr's server/api/servarr), its settings
// test, a request's lookup and add, its scan, and the download sync. It
// starts with nothing in its library, and holds what Seerr adds, which
// must name its one quality profile, 1, and its one root folder, /media;
// it prints each add as "<app> added tmdbId=<id>" for a film and "<app>
// added tvdbId=<id>" for a series. Every call needs the API key, as apikey,
// which Seerr sends, or X-Api-Key.
type arr struct {
	app, key string

	mu    sync.Mutex
	added []map[string]any
}

func newArr(app, key string) *arr {
	return &arr{app: app, key: key}
}

// The library item each app adds and looks up: a film by its TMDB id,
// and a series by its TheTVDB id.
func (a *arr) item() (path, idKey string) {
	if a.app == "radarr" {
		return "/api/v3/movie", "tmdbId"
	}
	return "/api/v3/series", "tvdbId"
}

func (a *arr) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("apikey") != a.key && r.Header.Get("X-Api-Key") != a.key {
		writeJSON(w, http.StatusUnauthorized, nil)
		return
	}
	path, idKey := a.item()
	switch route(r) {
	case "GET /api/v3/system/status":
		version := "4.0.17.2952"
		if a.app == "radarr" {
			version = "6.0.4.10291"
		}
		writeJSON(w, http.StatusOK, map[string]any{"appName": a.app, "version": version, "urlBase": ""})
	case "GET /api/v3/qualityprofile":
		writeJSON(w, http.StatusOK, []map[string]any{{"id": 1, "name": "Any"}})
	case "GET /api/v3/rootfolder":
		writeJSON(w, http.StatusOK, []map[string]any{{"id": 1, "path": "/media", "accessible": true, "freeSpace": 1 << 30}})
	case "GET /api/v3/tag":
		writeJSON(w, http.StatusOK, []any{})
	case "GET /api/v3/queue":
		writeJSON(w, http.StatusOK, map[string]any{"page": 1, "pageSize": 20, "totalRecords": 0, "records": []any{}})
	case "POST /api/v3/command":
		writeJSON(w, http.StatusCreated, map[string]any{"id": 1, "name": "fake", "status": "queued"})
	case "GET /api/v3/episode":
		writeJSON(w, http.StatusOK, []any{})
	case "GET " + path + "/lookup":
		id, _ := strings.CutPrefix(q.Get("term"), strings.TrimSuffix(idKey, "Id")+":")
		writeJSON(w, http.StatusOK, []map[string]any{a.lookup(idKey, id)})
	case "GET " + path:
		a.mu.Lock()
		list := make([]map[string]any, 0, len(a.added))
		for _, it := range a.added {
			if want := q.Get(idKey); want == "" || want == strconv.Itoa(intOf(it[idKey])) {
				list = append(list, it)
			}
		}
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, list)
	case "POST " + path:
		var body map[string]any
		// The add must carry the profile and folder the fake offers, as
		// Seerr's saved server settings name them
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || intOf(body["qualityProfileId"]) != 1 ||
			body["rootFolderPath"] != "/media" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": "an add needs qualityProfileId 1 and rootFolderPath /media"})
			return
		}
		a.mu.Lock()
		body["id"] = len(a.added) + 1
		body["hasFile"], body["isAvailable"] = false, true
		body["titleSlug"] = strconv.Itoa(intOf(body[idKey]))
		a.added = append(a.added, body)
		a.mu.Unlock()
		log.Printf("%s added %s=%d", a.app, idKey, intOf(body[idKey]))
		writeJSON(w, http.StatusCreated, body)
	default:
		writeJSON(w, http.StatusNotFound, nil)
	}
}

// lookup is what the app's lookup gives for the item with id under
// idKey: the item it added, or else one not in its library, with no id.
func (a *arr) lookup(idKey, id string) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, it := range a.added {
		if strconv.Itoa(intOf(it[idKey])) == id {
			return it
		}
	}
	n, _ := strconv.Atoi(id)
	it := map[string]any{idKey: n, "title": "Divbast Fixture", "monitored": false, "hasFile": false, "tags": []int{}}
	if a.app == "sonarr" {
		it["seasons"] = []map[string]any{{"seasonNumber": 1, "monitored": false}}
	}
	return it
}

// intOf is v, a JSON number, as an int, and 0 for anything else.
func intOf(v any) int {
	f, _ := v.(float64)
	return int(f)
}
