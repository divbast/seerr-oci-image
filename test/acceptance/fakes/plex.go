// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"fmt"
	"net/http"
)

// The fake Plex account and server: the account's id and email, and the
// server's machine identifier and name, which Seerr saves from the
// server's own answer.
const (
	plexAccountID = 1001
	plexEmail     = "plex-admin@example.test"
	plexMachineID = "f0000000000000000000000000000c01"
	plexName      = "divbast test Plex"
)

// plexTV answers what Seerr's server asks plex.tv (Seerr's
// server/api/plextv.ts) with the account's token: the account itself, the
// devices it owns, which are one server, and a ping. Without the token,
// each answers 401, as plex.tv does.
func plexTV(token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != token {
			writeJSON(w, http.StatusUnauthorized, nil)
			return
		}
		switch route(r) {
		case "GET /users/account.json":
			writeJSON(w, http.StatusOK, map[string]any{"user": map[string]any{
				"id": plexAccountID, "uuid": "f0000000000000000000000000000c02", "email": plexEmail,
				"username": "plexadmin", "title": "plexadmin", "thumb": "https://plex.tv/users/f0c02/avatar",
				"authToken": token, "hasPassword": true,
			}})
		case "GET /api/resources":
			w.Header().Set("Content-Type", "application/xml")
			_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<MediaContainer size="1">
  <Device name=%q product="Plex Media Server" productVersion="1.42.2" platform="Linux" platformVersion="6.12"
    device="PC" clientIdentifier=%q createdAt="1764460800" lastSeenAt="1764460800" provides="server" owned="1"
    accessToken=%q publicAddressMatches="1" presence="1">
    <Connection protocol="http" address="plex" port="32400" uri="http://plex:32400" local="1"/>
  </Device>
</MediaContainer>
`, plexName, plexMachineID, token) // a failed write is Seerr's to see
		case "GET /api/v2/ping":
			writeJSON(w, http.StatusOK, map[string]bool{"pong": true})
		default:
			writeJSON(w, http.StatusNotFound, nil)
		}
	})
}

// plexServer answers what Seerr asks a Plex server (Seerr's
// server/api/plexapi.ts) with the account's token: its identity, at /,
// and its libraries, one of films. Without the token, 401.
func plexServer(token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != token {
			writeJSON(w, http.StatusUnauthorized, nil)
			return
		}
		switch route(r) {
		case "GET /":
			writeJSON(w, http.StatusOK, map[string]any{"MediaContainer": map[string]any{
				"machineIdentifier": plexMachineID, "friendlyName": plexName,
			}})
		case "GET /library/sections":
			writeJSON(w, http.StatusOK, map[string]any{"MediaContainer": map[string]any{"Directory": []map[string]string{
				{"key": "1", "type": "movie", "title": "Films", "agent": "tv.plex.agents.movie"},
			}}})
		default:
			writeJSON(w, http.StatusNotFound, nil)
		}
	})
}
