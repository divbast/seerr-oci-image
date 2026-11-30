// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// titled is a discover or search answer's results, as far as a test
// reads them: a film's title, or a series' name.
type titled struct {
	Results []struct {
		Title string `json:"title"`
		Name  string `json:"name"`
	} `json:"results"`
}

// titles are the results' titles and names, in order.
func (t *titled) titles() []string {
	out := make([]string, 0, len(t.Results))
	for _, r := range t.Results {
		out = append(out, r.Title+r.Name)
	}
	return out
}

// startOnFakes starts the fakes on a new network with no route out, then
// Seerr there, trusting them, as every test that checks Seerr's log for
// errors must, and sets it up with the fake Jellyfin.
func startOnFakes(r *redactor, e harness.Engine, image string) (*seerr, localUser) {
	r.Helper()
	f := startFakes(r, e, image, isolated(r, e))
	s := startTrusting(r, e, image, f)
	return s, setUp(r, e, image, s)
}

// TestDiscoverAndPages is Seerr's discovery against the fake TMDB, which
// holds one film and one series: the discover API's films and series,
// and its search, list them; the discover and search pages render; and
// the film's and the series' pages render on the server with their
// titles. Seerr's update check, which asks GitHub's API for Seerr's
// releases, finds the fake's newer one.
func TestDiscoverAndPages(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s, u := startOnFakes(tb, e, image)
	cookie := map[string]string{"Cookie": signIn(tb, s, u)}
	checks := harness.NewChecks(tb)

	for path, want := range map[string][]string{
		"/api/v1/discover/movies":             {filmTitle},
		"/api/v1/discover/tv":                 {seriesTitle},
		"/api/v1/search?query=Fixture&page=1": {filmTitle, seriesTitle},
	} {
		var got titled
		s.api(tb, http.MethodGet, path, nil, http.StatusOK, &got)
		harness.Equal(checks, path+" lists the fake TMDB's titles", strings.Join(want, ", "), strings.Join(got.titles(), ", "))
	}
	for path, want := range map[string]string{
		"/discover/movies":               "",
		"/search?query=Fixture":          "",
		"/movie/" + strconv.Itoa(filmID): filmTitle,
		"/tv/" + strconv.Itoa(seriesID):  seriesTitle,
	} {
		a, err := inHTTP(tb.Context(), s.C, http.MethodGet, loopbackOrigin+path, cookie, "")
		checks.True(path+" renders, as HTML", err == nil && a.Status == http.StatusOK && strings.HasPrefix(a.Type, "text/html"),
			errString(err)+" "+strconv.Itoa(a.Status))
		if want != "" {
			checks.True(path+" renders "+want+" on the server", strings.Contains(a.Body, want), "")
		}
	}

	var st struct {
		UpdateAvailable bool `json:"updateAvailable"`
	}
	send(tb, s.C, http.MethodGet, "/api/v1/status", nil, nil, http.StatusOK, &st)
	checks.True("the update check finds GitHub's newer release, "+newerRelease, st.UpdateAvailable, "")

	f := s.fakes
	for _, call := range []string{
		`tmdb "GET /3/discover/movie" 200`, `tmdb "GET /3/discover/tv" 200`, `tmdb "GET /3/search/multi" 200`,
		`tmdb "GET /3/movie/` + strconv.Itoa(filmID) + `" 200`, `tmdb "GET /3/tv/` + strconv.Itoa(seriesID) + `" 200`,
		`github "GET /repos/seerr-team/seerr/releases" 200`,
	} {
		f.saw(tb, call)
	}
	harness.Equal(checks, "the fakes answered every call", "none", none(f.unanswered(tb)))
	noErrors(tb, s)
}

// posterPath is a TMDB picture, in a size Seerr's pages ask for, which
// the fake image.tmdb.org serves.
const posterPath = "/t/p/w300/x.jpg"

// TestImageProxy is Seerr's image cache: with "cache images" off,
// /imageproxy/tmdb serves nothing; turned on, it serves a TMDB picture,
// fetched from the fake image.tmdb.org, and keeps it under
// /config/cache/images/tmdb.
func TestImageProxy(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s, _ := startOnFakes(tb, e, image)
	checks := harness.NewChecks(tb)

	off, err := s.get(tb.Context(), "/imageproxy/tmdb"+posterPath)
	checks.True("with cache images off, /imageproxy serves nothing", err == nil && off.Status == http.StatusNotFound,
		errString(err)+" "+strconv.Itoa(off.Status))
	s.api(tb, http.MethodPost, "/api/v1/settings/main", map[string]bool{"cacheImages": true}, http.StatusOK, nil)
	img, err := s.get(tb.Context(), "/imageproxy/tmdb"+posterPath)
	// Seerr names the type image/<the cached file's extension>
	checks.True("with cache images on, /imageproxy serves the picture, a JPEG", err == nil && img.Status == http.StatusOK &&
		img.Type == "image/jpg" && hasMagic(img.Body, jpegMagic), errString(err)+" "+strconv.Itoa(img.Status)+" "+img.Type)
	s.fakes.saw(tb, `tmdb-image "GET `+posterPath+`" 200`)
	cached := cachedFiles(tb, s, "tmdb")
	checks.True("Seerr keeps the picture under /config/cache/images/tmdb",
		slices.ContainsFunc(cached, func(p string) bool { return strings.HasSuffix(p, ".jpeg") || strings.HasSuffix(p, ".jpg") }),
		none(cached))
	noErrors(tb, s)
}

// animeList is where Seerr keeps the anime list it downloads.
const animeList = configDir + "/anime-list.xml"

// animeWithin bounds a scan's download of the anime list.
const animeWithin = 30 * time.Second

// TestAnimeList is the anime list Seerr's media server scan downloads:
// the Jellyfin full scan, run from the jobs API, fetches it from the fake
// raw.githubusercontent.com into /config/anime-list.xml, byte for byte,
// and loads its two entries.
func TestAnimeList(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s, _ := startOnFakes(tb, e, image)
	want, err := os.ReadFile("fakes/anime-list.xml")
	if err != nil {
		tb.Fatal(err)
	}
	s.api(tb, http.MethodPost, "/api/v1/settings/jobs/jellyfin-full-scan/run", nil, http.StatusOK, nil)
	var got string
	err = harness.Poll(tb.Context(), animeWithin, healthEvery, func(ctx context.Context) error {
		var rerr error
		got, rerr = inNode(ctx, s.C, "", `const fs = require('node:fs');
if (fs.existsSync(process.argv[1])) process.stdout.write(fs.readFileSync(process.argv[1], 'utf8'));`, animeList)
		switch {
		case rerr != nil:
			return rerr
		case got != string(want):
			return harness.NotYet(errors.New("not yet the fake's list"))
		}
		return nil
	})
	harness.NewChecks(tb).True("the scan downloads the anime list into "+animeList, err == nil, errString(err)+" "+harness.Clip(got))
	s.fakes.saw(tb, `raw.githubusercontent "GET /Anime-Lists/anime-lists/master/anime-list.xml" 200`)
	logHasLine(tb, s.C, "Loaded 2 AniDB items from mapping file")
	noErrors(tb, s)
}
