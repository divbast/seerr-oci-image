// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"embed"
	"net/http"
	"strconv"
	"strings"
)

// tmdbFiles are TMDB's answers, one JSON file for each call the fake
// answers, written to the shape Seerr's server/api/themoviedb/interfaces.ts
// reads: one film and one series, which exist nowhere else.
//
//go:embed tmdb/*.json
var tmdbFiles embed.FS

// The film's and the series' ids, as tmdb/*.json give them: TMDB's for
// each, and TheTVDB's for the series, which Sonarr takes.
const (
	filmID       = 990001
	seriesID     = 990002
	seriesTVDBID = 990003
)

// tmdbAPI answers, under /3, the calls Seerr's discover, search, film
// and series pages make, a search with both fixtures only when its query
// holds "fixture", and with nothing otherwise, and Sonarr's scan's lookup of the series by its
// TheTVDB id, from tmdbFiles. Every call needs an api_key, as TMDB's own
// does; Seerr sends its built-in one.
func tmdbAPI() http.Handler {
	files := map[string]string{
		"GET /3/discover/movie":                     "tmdb/discover-movie.json",
		"GET /3/discover/tv":                        "tmdb/discover-tv.json",
		"GET /3/search/multi":                       "tmdb/search-multi.json",
		"GET /3/movie/" + strconv.Itoa(filmID):      "tmdb/movie.json",
		"GET /3/tv/" + strconv.Itoa(seriesID):       "tmdb/tv.json",
		"GET /3/find/" + strconv.Itoa(seriesTVDBID): "tmdb/find-tvdb.json",
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api_key") == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"status_code": 7, "status_message": "Invalid API key"})
			return
		}
		name := files[route(r)]
		// A search finds the fixtures only by a word of their titles, as
		// TMDB's would
		if route(r) == "GET /3/search/multi" && !strings.Contains(strings.ToLower(r.URL.Query().Get("query")), "fixture") {
			writeJSON(w, http.StatusOK, map[string]any{"page": 1, "total_pages": 1, "total_results": 0, "results": []any{}})
			return
		}
		if name == "" {
			writeJSON(w, http.StatusNotFound, map[string]any{"status_code": 34, "status_message": "not found"})
			return
		}
		data, err := tmdbFiles.ReadFile(name)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, nil)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data) // a failed write is Seerr's to see
	})
}
