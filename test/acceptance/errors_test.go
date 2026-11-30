// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// errorsSince are lines, as "<label>: <message>", that Seerr logged
// after since.
func errorsSince(lines []logLine, since time.Time) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if l.Timestamp.After(since) {
			out = append(out, l.Label+": "+l.Message)
		}
	}
	return out
}

// noErrors checks Seerr's log has no error line since it started, as a
// call to a name
// the fakes do not answer, which only Seerr sees, leaves one. Seerr must
// trust the fakes: its scheduled jobs call them in the background, the
// Jellyfin scan every five minutes fetching the anime list over HTTPS.
func noErrors(tb testing.TB, s *seerr) {
	tb.Helper()
	noErrorsSince(tb, s, time.Time{})
}

// noErrorsSince is noErrors for the lines Seerr logged after since, a
// time seerrNow read: for a test whose setup leaves Seerr's jobs running
// before the server they need is set, as Plex's sign-in does.
func noErrorsSince(tb testing.TB, s *seerr, since time.Time) {
	tb.Helper()
	what := "Seerr logs no error"
	if !since.IsZero() {
		what += " after " + since.Format(time.RFC3339Nano)
	}
	harness.Equal(harness.NewChecks(tb), what, "none", none(loggedErrorsSince(tb, s, since)))
}

// seerrNow is the time in Seerr's container, the clock its log's
// timestamps come from: a mark for noErrorsSince that does not wait on
// the log file being written.
func seerrNow(tb testing.TB, s *seerr) time.Time {
	tb.Helper()
	out, err := inNode(tb.Context(), s.C, "", `process.stdout.write(new Date().toISOString())`)
	if err != nil {
		tb.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339Nano, out)
	if err != nil {
		tb.Fatalf("Seerr's container gave the time as %q: %v", out, err)
	}
	return now
}

// noErrorsWithin is noErrors, read again every healthEvery for within,
// failing on the first error line: for work that ends with nothing to
// wait for, as the download sync, which logs only a failure.
func noErrorsWithin(tb testing.TB, s *seerr, within time.Duration) {
	tb.Helper()
	deadline := time.Now().Add(within)
	for {
		if errs := loggedErrorsSince(tb, s, time.Time{}); len(errs) > 0 || time.Now().After(deadline) {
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

// loggedErrorsSince are the error lines of Seerr's log, as its Logs page
// lists them, that it logged after since, each "<label>: <message>".
func loggedErrorsSince(tb testing.TB, s *seerr, since time.Time) []string {
	tb.Helper()
	var logs struct {
		Results []logLine `json:"results"`
	}
	s.api(tb, http.MethodGet, "/api/v1/settings/logs?take=1000&filter=error", nil, http.StatusOK, &logs)
	return errorsSince(logs.Results, since)
}

// at is a time of the recorded run, on 2026-11-30, in UTC.
func at(tb testing.TB, clock string) time.Time {
	tb.Helper()
	t, err := time.Parse(time.RFC3339Nano, "2026-11-30T"+clock+"Z")
	if err != nil {
		tb.Fatal(err)
	}
	return t
}

// TestErrorsSince: the lines are Seerr's, from a full Docker run in which
// TestPlexSignIn's sign-in started Seerr's jobs at 12:59:59.961, and the
// five-minute Plex scan ran at 13:00:00.028, before the test saved the
// Plex server, and stopped with no URL to scan. An error before the mark,
// the moment the server is saved, is Seerr's own start-up order, and does
// not count; the same error after it does. It needs no image.
func TestErrorsSince(t *testing.T) {
	t.Parallel()
	scan := logLine{Timestamp: at(t, "13:00:00.028"), Level: "error", Label: "Plex Scan", Message: "Scan interrupted"}
	later := scan
	later.Timestamp = at(t, "13:05:00.031")
	saved := at(t, "13:00:00.400")
	cases := map[string]struct {
		lines []logLine
		since time.Time
		want  []string
	}{
		"every error, from Seerr's start (the old check)": {[]logLine{scan}, time.Time{}, []string{"Plex Scan: Scan interrupted"}},
		"the scan's error before the save":                {[]logLine{scan}, saved, nil},
		"the same error after the save":                   {[]logLine{later}, saved, []string{"Plex Scan: Scan interrupted"}},
		"no error":                                        {nil, saved, nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := errorsSince(c.lines, c.since); !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}
