// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// arrServer is Sonarr's or Radarr's settings in Seerr, for the fake at
// hostname on port, over HTTPS when tls is set, with key: what the
// settings test takes, and the rest of what saving it as the default
// server takes.
func arrServer(name, hostname string, port int, tls bool, key string) map[string]any {
	return map[string]any{
		"name": name, "hostname": hostname, "port": port, "apiKey": key, "useSsl": tls, "baseUrl": "",
		"activeProfileId": 1, "activeProfileName": "Any", "activeDirectory": "/media", "is4k": false,
		"isDefault": true, "externalUrl": "", "syncEnabled": true, "preventSearch": true, "tags": []int{},
		"tagRequests": false,
	}
}

// arrTest is what a settings test answers: the server's quality
// profiles.
type arrTest struct {
	Profiles []struct {
		Name string `json:"name"`
	} `json:"profiles"`
}

// requestApproved is the status Seerr records for a request it sent on
// (MediaRequestStatus.APPROVED in server/constants/media.ts).
const requestApproved = 2

// arrJobs are the jobs that read Sonarr and Radarr: their scans and the
// download sync.
var arrJobs = []string{"radarr-scan", "sonarr-scan", "download-sync"}

// jobsWithin bounds the jobs' runs.
const jobsWithin = time.Minute

// TestRequestsReachArrs is a request's way to Radarr and Sonarr: each
// passes Seerr's settings test against its fake and is saved as the
// default server; a film request then reaches Radarr, which is asked to
// add the film by its TMDB id (POST /api/v3/movie), and a series request
// Sonarr, by the series' TheTVDB id (POST /api/v3/series), each request
// approved. The Radarr and Sonarr scans and the download sync, run from
// the jobs API, then finish, and Seerr logs no error, then or in the
// logWithin after.
func TestRequestsReachArrs(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s, _ := startOnFakes(tb, e, image)
	f := s.fakes
	checks := harness.NewChecks(tb)

	for _, arr := range []struct {
		app  string
		port int
		more map[string]any
	}{
		{"radarr", radarrPort, map[string]any{"minimumAvailability": "released"}},
		{"sonarr", sonarrPort, map[string]any{"enableSeasonFolders": true, "seriesType": "standard", "animeSeriesType": "anime"}},
	} {
		server := arrServer(arr.app, arr.app, arr.port, false, f.ArrKey)
		var test arrTest
		s.api(tb, http.MethodPost, "/api/v1/settings/"+arr.app+"/test", server, http.StatusOK, &test)
		checks.True(arr.app+"'s settings test lists its profiles", len(test.Profiles) == 1 && test.Profiles[0].Name == "Any", "")
		maps.Copy(server, arr.more)
		s.api(tb, http.MethodPost, "/api/v1/settings/"+arr.app, server, http.StatusCreated, nil)
	}

	s.api(tb, http.MethodPost, "/api/v1/request", map[string]any{"mediaType": "movie", "mediaId": filmID}, http.StatusCreated, nil)
	f.saw(tb, "radarr added tmdbId="+strconv.Itoa(filmID))
	s.api(tb, http.MethodPost, "/api/v1/request", map[string]any{"mediaType": "tv", "mediaId": seriesID, "seasons": []int{1}},
		http.StatusCreated, nil)
	f.saw(tb, "sonarr added tvdbId="+strconv.Itoa(seriesTVDBID))
	var requests struct {
		Results []struct {
			Status int `json:"status"`
		} `json:"results"`
	}
	s.api(tb, http.MethodGet, "/api/v1/request?take=10", nil, http.StatusOK, &requests)
	statuses := make([]string, 0, len(requests.Results))
	for _, r := range requests.Results {
		statuses = append(statuses, strconv.Itoa(r.Status))
	}
	approved := strconv.Itoa(requestApproved)
	harness.Equal(checks, "both requests are approved", approved+", "+approved, strings.Join(statuses, ", "))

	for _, job := range arrJobs {
		s.api(tb, http.MethodPost, "/api/v1/settings/jobs/"+job+"/run", nil, http.StatusOK, nil)
	}
	err := jobsFinish(tb.Context(), s, arrJobs)
	checks.True("the scans and the download sync finish", err == nil, errString(err))
	logHasLine(tb, s.C, "Radarr scan complete")
	logHasLine(tb, s.C, "Sonarr scan complete")
	noErrorsWithin(tb, s, logWithin)

	for _, call := range []string{
		`radarr "POST /api/v3/movie" 201`, `sonarr "POST /api/v3/series" 201`, `radarr "GET /api/v3/movie" 200`,
		`sonarr "GET /api/v3/series" 200`, `radarr "GET /api/v3/queue" 200`, `sonarr "GET /api/v3/queue" 200`,
	} {
		f.saw(tb, call)
	}
	harness.Equal(checks, "the fakes answered every call", "none", none(f.unanswered(tb)))
}

// jobsFinish waits up to jobsWithin until none of ids is running.
func jobsFinish(ctx context.Context, s *seerr, ids []string) error {
	return harness.Poll(ctx, jobsWithin, healthEvery, func(ctx context.Context) error {
		a, err := inHTTP(ctx, s.C, http.MethodGet, loopbackOrigin+"/api/v1/settings/jobs",
			map[string]string{"X-Api-Key": s.key, "Accept": "application/json"}, "")
		if err != nil {
			return err
		}
		var listed []struct {
			ID      string `json:"id"`
			Running bool   `json:"running"`
		}
		if err = json.Unmarshal([]byte(a.Body), &listed); err != nil {
			return fmt.Errorf("GET /api/v1/settings/jobs answered %d: %w", a.Status, err)
		}
		for _, j := range listed {
			if j.Running && slices.Contains(ids, j.ID) {
				return harness.NotYet(errors.New(j.ID + " is running"))
			}
		}
		return nil
	})
}

// noErrors checks Seerr's log has no error line, as a call to a name
// the fakes do not answer, which only Seerr sees, leaves one. Seerr must
// trust the fakes: its scheduled jobs call them in the background, the
// Jellyfin scan every five minutes fetching the anime list over HTTPS.
func noErrors(tb testing.TB, s *seerr) {
	tb.Helper()
	harness.Equal(harness.NewChecks(tb), "Seerr logs no error", "none", none(loggedErrors(tb, s)))
}

// noErrorsWithin is noErrors, read again every healthEvery for within,
// failing on the first error line: for work that ends with nothing to
// wait for, as the download sync, which logs only a failure.
func noErrorsWithin(tb testing.TB, s *seerr, within time.Duration) {
	tb.Helper()
	deadline := time.Now().Add(within)
	for {
		if errs := loggedErrors(tb, s); len(errs) > 0 || time.Now().After(deadline) {
			harness.Equal(harness.NewChecks(tb), "Seerr logs no error, within "+within.String(), "none", none(errs))
			return
		}
		select {
		case <-tb.Context().Done():
			tb.Fatal(tb.Context().Err())
		case <-time.After(healthEvery):
		}
	}
}

// loggedErrors are the error lines of Seerr's log, as its Logs page
// lists them, each "<label>: <message>".
func loggedErrors(tb testing.TB, s *seerr) []string {
	tb.Helper()
	var logs struct {
		Results []logLine `json:"results"`
	}
	s.api(tb, http.MethodGet, "/api/v1/settings/logs?take=1000&filter=error", nil, http.StatusOK, &logs)
	out := make([]string, 0, len(logs.Results))
	for _, l := range logs.Results {
		out = append(out, l.Label+": "+l.Message)
	}
	return out
}
