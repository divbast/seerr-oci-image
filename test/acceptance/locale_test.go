// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // the zone is read here as Seerr reads it, whatever the host holds

	"github.com/divbast/ci/harness"
)

// zone is the time zone TestLocaleAndZone gives Seerr, through TZ: one
// far from UTC, ten or eleven hours ahead of it.
const zone = "Australia/Melbourne"

// filmPage is the fake film's page, which Seerr renders on the server
// (getServerSideProps), with its release date, 2026-03-01, as a long date,
// and its budget, 1234567 US dollars, as a currency, each in the reader's
// locale.
var filmPage = "/movie/" + strconv.Itoa(filmID)

// localised is what filmPage says of the fake film's release date and
// budget in a locale, with ICU's full data, as Node's Intl formats them:
// a locale's own date, and its own grouping, decimal mark and currency
// placement. Japanese writes US dollars as English does, so for ja only
// the date tells the two apart.
type localised struct {
	locale, date, budget string
}

// TestLocaleAndZone runs Seerr with TZ set to zone, and a user who reads
// it in English, then Japanese, then German. The About
// API, which the About page shows, names the zone; a daily job's next run,
// as the jobs API gives it and the jobs page shows it, falls at the hour
// its schedule names in that zone; and the film's page, rendered on the
// server, gives the release date and the budget in the user's locale.
func TestLocaleAndZone(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	f := startFakes(tb, e, image, isolated(tb, e))
	s := startSeerrOn(tb, e, image, f.Network, map[string]string{"NODE_EXTRA_CA_CERTS": caFile, "TZ": zone},
		harness.Contract(tmpfsSize), configVolume(tb, e), f.certsMount())
	s.fakes = f
	u := setUp(tb, e, image, s)
	cookie := map[string]string{"Cookie": signIn(tb, s, u)}
	checks := harness.NewChecks(tb)

	var about struct {
		TZ string `json:"tz"`
	}
	s.api(tb, http.MethodGet, "/api/v1/settings/about", nil, http.StatusOK, &about)
	harness.Equal(checks, "the About API names the zone", zone, about.TZ)
	nextRunInZone(tb, s)

	var me struct {
		ID int `json:"id"`
	}
	send(tb, s.C, http.MethodGet, "/api/v1/auth/me", cookie, nil, http.StatusOK, &me)
	for _, l := range []localised{
		{"", "March 1, 2026", "$1,234,567.00"},
		{"ja", "2026年3月1日", "$1,234,567.00"},
		{"de", "1. März 2026", "1.234.567,00 $"},
	} {
		name := l.locale
		if name == "" {
			name = "the default, English"
		} else {
			var saved struct {
				Locale string `json:"locale"`
			}
			send(tb, s.C, http.MethodPost, "/api/v1/user/"+strconv.Itoa(me.ID)+"/settings/main", cookie,
				map[string]string{"username": "local", "email": u.Email, "locale": l.locale}, http.StatusOK, &saved)
			harness.Equal(checks, "the user's locale is saved", l.locale, saved.Locale)
		}
		page := send(tb, s.C, http.MethodGet, filmPage, cookie, nil, http.StatusOK, nil)
		checks.True(filmPage+" in "+name+" gives the release date as "+l.date, strings.Contains(page.Body, ">"+l.date+"<"), "")
		checks.True(filmPage+" in "+name+" gives the budget as "+l.budget, strings.Contains(page.Body, ">"+l.budget+"<"), "")
	}
	noErrors(tb, s)
}

// dailyJob is a job Seerr runs once a day, and the hour of its schedule,
// 0 0 5 * * *: 05:00 in Seerr's own time zone.
const (
	dailyJob     = "availability-sync"
	dailyJobHour = 5
)

// scheduled is one of Seerr's jobs, as its jobs API lists it.
type scheduled struct {
	ID                string    `json:"id"`
	CronSchedule      string    `json:"cronSchedule"`
	NextExecutionTime time.Time `json:"nextExecutionTime"`
}

// nextRunInZone checks dailyJob's next run, as the jobs API gives it, an
// instant, falls at dailyJobHour:00 in zone, within the day after the
// API was asked: in UTC that is 18:00 or 19:00, so a Seerr that kept UTC
// fails it. The jobs page shows that instant in the browser's own zone,
// so the API is where Seerr's zone shows.
func nextRunInZone(tb testing.TB, s *seerr) {
	tb.Helper()
	var jobs []scheduled
	before := time.Now()
	s.api(tb, http.MethodGet, "/api/v1/settings/jobs", nil, http.StatusOK, &jobs)
	i := slices.IndexFunc(jobs, func(j scheduled) bool { return j.ID == dailyJob })
	if i < 0 {
		tb.Fatalf("the jobs API lists no %s", dailyJob)
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		tb.Fatal(err)
	}
	next := jobs[i].NextExecutionTime.In(loc)
	checks := harness.NewChecks(tb)
	harness.Equal(checks, dailyJob+"'s schedule", "0 0 5 * * *", jobs[i].CronSchedule)
	checks.True(dailyJob+"'s next run is at 05:00 in "+zone+", within a day",
		next.Hour() == dailyJobHour && next.Minute() == 0 && next.After(before) && next.Sub(before) <= 24*time.Hour,
		next.Format(time.RFC3339)+", "+jobs[i].NextExecutionTime.UTC().Format(time.RFC3339))
}
