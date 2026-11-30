// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// servesPage checks GET path in s answers 200 with HTML that names
// scripts, each of which, and each stylesheet, icon and manifest it names,
// is on Seerr itself and answers 200 with a body.
func servesPage(tb testing.TB, s *seerr, path string) {
	tb.Helper()
	checks := harness.NewChecks(tb)
	page, err := s.get(tb.Context(), path)
	if err != nil {
		checks.True("GET "+path+" answers", false, err.Error())
		return
	}
	harness.Equal(checks, "GET "+path+" answers 200", http.StatusOK, page.Status)
	checks.True(path+" is HTML", strings.HasPrefix(page.Type, "text/html"), page.Type)
	names := pageRefs(path, page.Body)
	js := slices.IndexFunc(names, func(r string) bool { return strings.HasSuffix(r, ".js") })
	checks.True(path+" names scripts", js >= 0, strings.Join(names, ", "))
	for _, ref := range names {
		if !strings.HasPrefix(ref, "/") {
			checks.True(path+" names "+ref+" on Seerr itself", false, "")
			continue
		}
		a, err := s.get(tb.Context(), ref)
		checks.True("GET "+ref+", which "+path+" names, answers 200 with a body",
			err == nil && a.Status == http.StatusOK && a.Body != "", errString(err))
	}
}

// TestUIServed is the web UI from a fresh install through its setup: /
// sends the browser to /setup, which is served with every script,
// stylesheet, icon and manifest it names; once set up, /login is, the same
// way. The API's documentation is at /api-docs/, where /api-docs sends
// the browser.
func TestUIServed(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s := startSeerr(tb, e, image, harness.Contract(tmpfsSize), configVolume(tb, e))
	checks := harness.NewChecks(tb)

	root, err := s.get(tb.Context(), "/")
	checks.True("before setup, / sends the browser to /setup", err == nil && root.Status == http.StatusTemporaryRedirect &&
		strings.HasSuffix(root.Location, "/setup"), root.Location+errString(err))
	servesPage(tb, s, "/setup")
	setUp(tb, e, image, s)
	servesPage(tb, s, "/login")

	docs, err := s.get(tb.Context(), "/api-docs")
	checks.True("/api-docs sends the browser to /api-docs/", err == nil && docs.Status == http.StatusMovedPermanently &&
		docs.Location == "/api-docs/", docs.Location+errString(err))
	servesPage(tb, s, "/api-docs/")
}

// logLine is one line of Seerr's log, as its Logs page lists it.
type logLine struct {
	Timestamp time.Time `json:"timestamp"`
	Level     string    `json:"level"`
	Label     string    `json:"label"`
	Message   string    `json:"message"`
}

// jobs are Seerr's scheduled jobs once a Jellyfin administrator has set it
// up, each with the schedule it has by default (server/lib/settings's
// defaults), cron with seconds.
var jobs = map[string]string{
	"jellyfin-recently-added-scan": "0 */5 * * * *",
	"jellyfin-full-scan":           "0 0 3 * * *",
	"radarr-scan":                  "0 0 4 * * *",
	"sonarr-scan":                  "0 30 4 * * *",
	"availability-sync":            "0 0 5 * * *",
	"download-sync":                "0 * * * * *",
	"download-sync-reset":          "0 0 1 * * *",
	"image-cache-cleanup":          "0 0 5 * * *",
	"process-blocklisted-tags":     "0 30 1 */7 * *",
}

// TestLogsAndJobs is Seerr's Logs page and its Jobs & Cache page, set
// up: the logs API returns Seerr's log lines, which it reads from
// /config/logs/.machinelogs.json, a link to the day's file, and among them
// the setup's; and the jobs API lists every job Seerr schedules, each
// with its schedule and its next run, in the future.
func TestLogsAndJobs(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s := startSeerr(tb, e, image, harness.Contract(tmpfsSize), configVolume(tb, e))
	setUp(tb, e, image, s)
	checks := harness.NewChecks(tb)

	link, err := inNode(tb.Context(), s.C, "", `process.stdout.write(require('node:fs').readlinkSync(process.argv[1]))`,
		configDir+"/logs/.machinelogs.json")
	checks.True("the Logs page's file is a link to the day's", err == nil && strings.HasPrefix(link, ".machinelogs-"), link+errString(err))
	// Seerr's logger writes the file in the background, so the setup's
	// line can come a moment after the setup's answer
	var lines int
	err = harness.Poll(tb.Context(), logWithin, healthEvery, func(ctx context.Context) error {
		a, herr := inHTTP(ctx, s.C, http.MethodGet, loopbackOrigin+"/api/v1/settings/logs?take=100",
			map[string]string{"X-Api-Key": s.key, "Accept": "application/json"}, "")
		switch {
		case herr != nil:
			return herr
		case a.Status != http.StatusOK:
			return fmt.Errorf("GET /api/v1/settings/logs answered %d: %s", a.Status, harness.Clip(a.Body))
		}
		var logs struct {
			Results []logLine `json:"results"`
		}
		if jerr := json.Unmarshal([]byte(a.Body), &logs); jerr != nil {
			return fmt.Errorf("GET /api/v1/settings/logs answered no JSON: %w", jerr)
		}
		lines = len(logs.Results)
		if !slices.ContainsFunc(logs.Results, func(l logLine) bool { return l.Message == "Scheduled jobs loaded" }) {
			return harness.NotYet(fmt.Errorf("%d lines, none the setup's", lines))
		}
		return nil
	})
	checks.True("the logs API returns lines, among them the setup's 'Scheduled jobs loaded'", err == nil && lines > 0, errString(err))

	var listed []struct {
		ID   string    `json:"id"`
		Cron string    `json:"cronSchedule"`
		Next time.Time `json:"nextExecutionTime"`
	}
	s.api(tb, http.MethodGet, "/api/v1/settings/jobs", nil, http.StatusOK, &listed)
	got := map[string]string{}
	now := time.Now()
	for _, j := range listed {
		got[j.ID] = j.Cron
		checks.True(j.ID+"'s next run is in the future", j.Next.After(now.Add(-time.Minute)), j.Next.String())
	}
	harness.Equal(checks, "the jobs API lists every job, each with its schedule", show(jobs), show(got))
}

// show is m as "key=value" pairs, by key.
func show(m map[string]string) string {
	out := make([]string, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, k+"="+m[k])
	}
	return strings.Join(out, " ")
}
