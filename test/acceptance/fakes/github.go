// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	_ "embed"
	"net/http"
)

// newerRelease is the release GitHub's API lists first here: newer than
// any Seerr, so Seerr's update check finds an update.
const newerRelease = "v99.0.0"

// githubAPI answers Seerr's update check (Seerr's server/api/github.ts):
// its releases, newest first, which here are newerRelease alone.
func githubAPI() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if route(r) != "GET /repos/seerr-team/seerr/releases" {
			writeJSON(w, http.StatusNotFound, nil)
			return
		}
		writeJSON(w, http.StatusOK, []map[string]any{{
			"id": 1, "tag_name": newerRelease, "name": newerRelease, "draft": false, "prerelease": false,
			"html_url":     "https://github.com/seerr-team/seerr/releases/tag/" + newerRelease,
			"published_at": "2026-11-29T00:00:00Z", "body": "",
		}})
	})
}

// animeListXML is the anime list raw.githubusercontent.com serves here:
// two entries, in the Anime-Lists project's format, which Seerr's
// server/api/animelist.ts reads.
//
//go:embed anime-list.xml
var animeListXML []byte

// rawGitHub answers the one file Seerr fetches from
// raw.githubusercontent.com, the anime list, with animeListXML.
func rawGitHub() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if route(r) != "GET /anime-lists/anime-lists/master/anime-list.xml" {
			writeJSON(w, http.StatusNotFound, nil)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(animeListXML) // a failed write is Seerr's to see
	})
}
