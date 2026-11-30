// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// startLacks are what Seerr's log must never hold after a start in the
// image: sharp not finding its native module, a write that failed, Seerr
// finding /config unusable, and a native module's build or download
// tool, which only a module the build did not make would run.
var startLacks = []string{
	"Module `sharp`", "EROFS", "EACCES", "Read-only file system", "Failed to write image to cache",
	"Something went wrong while checking config folder", "prebuild-install", "node-gyp",
}

// TestStartsHealthy is a first start on an empty /config, under the
// contract, on a network with no route out: the shipped probe passes
// within the image's start period, and the engine itself then reports the
// container healthy. Seerr's log says its server is ready, and holds none
// of startLacks. How long each
// took is logged, as the measure the start period is set from.
func TestStartsHealthy(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	spec := seerrSpec(e, image, isolated(tb, e), harness.Contract(tmpfsSize), configVolume(tb, e))
	begun := time.Now()
	c, err := e.Start(tb.Context(), tb, &spec)
	if err != nil {
		tb.Fatal(err)
	}
	checks := harness.NewChecks(tb)
	err = waitHealthy(tb.Context(), c)
	probeTook := time.Since(begun)
	checks.True("the shipped probe passes within the start period, "+startPeriod.String(), err == nil && probeTook < startPeriod,
		probeTook.String()+": "+errString(err))
	hideKey(tb, c)
	if err != nil {
		return
	}
	err = c.EngineHealthy(tb.Context(), startPeriod)
	engineTook := time.Since(begun)
	checks.True(e.Name()+" reports the container healthy", err == nil, errString(err))
	tb.Logf("%s: the shipped probe passed %s after the start, and %s reported it healthy %s after it", e.Name(), probeTook, e.Name(), engineTook)
	logHasLine(tb, c, readyLine)
	for _, needle := range startLacks {
		harness.LogLacks(tb, c, "Seerr's log does not say "+needle, needle)
	}
}

// status is what GET /api/v1/status answers, asked not to look for an
// update, which it would ask GitHub for.
type status struct {
	Version   string `json:"version"`
	CommitTag string `json:"commitTag"`
}

// statusPath is Seerr's status, without the update check.
const statusPath = "/api/v1/status?checkUpdateAvailable=false"

// TestStatusVersion asks Seerr's status, which needs no sign-in: it
// reports the version and the commit the Containerfile pins, which the
// build wrote to committag.json; and it answers at once on a network with
// no route out, since it asks GitHub nothing.
func TestStatusVersion(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s := startSeerr(tb, e, image, harness.Contract(tmpfsSize), configVolume(tb, e))
	checks := harness.NewChecks(tb)
	begun := time.Now()
	var got status
	send(tb, s.C, http.MethodGet, statusPath, nil, nil, http.StatusOK, &got)
	took := time.Since(begun)
	harness.Equal(checks, "Seerr reports the version the Containerfile pins", containerfileArg(tb, "SEERR_VERSION"), got.Version)
	harness.Equal(checks, "Seerr reports the commit the Containerfile pins", containerfileArg(tb, "SEERR_COMMIT"), got.CommitTag)
	checks.True("the status answers within 5 s, asking GitHub nothing", took < 5*time.Second, took.String())
}

// TestAppDataStatus asks Seerr whether its data is on a volume, which its
// UI warns of when it is not: the image has no DOCKER marker in /config,
// which upstream's image has, so a new volume holds none either, and
// Seerr reports its data kept, in /config, which it can write.
func TestAppDataStatus(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s := startSeerr(tb, e, image, harness.Contract(tmpfsSize), configVolume(tb, e))
	checks := harness.NewChecks(tb)
	var got struct {
		AppData            *bool   `json:"appData"`
		AppDataPath        *string `json:"appDataPath"`
		AppDataPermissions *bool   `json:"appDataPermissions"`
	}
	send(tb, s.C, http.MethodGet, "/api/v1/status/appdata", nil, nil, http.StatusOK, &got)
	checks.True("appData is true: no false warning of a missing volume", got.AppData != nil && *got.AppData, "")
	checks.True("appDataPath is /config", got.AppDataPath != nil && *got.AppDataPath == configDir, "")
	checks.True("appDataPermissions is true", got.AppDataPermissions != nil && *got.AppDataPermissions, "")
}

// refs are the <script src> and <link href> tags of a page, and the URL
// each names.
var refs = regexp.MustCompile(`(?is)<(?:script|link)\b[^>]*?\s(?:src|href)="([^"]+)"[^>]*>`)

// pageRefs returns the paths on Seerr that page, served at at, has the
// browser load: its scripts, stylesheets, icons and manifest, each once,
// resolved against at. A preconnect link names an origin to connect to,
// no file, and is left out; so is a URL on another origin, which a check
// then reports.
func pageRefs(at, page string) []string {
	base := &url.URL{Path: at}
	var out []string
	for _, m := range refs.FindAllStringSubmatch(page, -1) {
		if strings.Contains(strings.ToLower(m[0]), `rel="preconnect"`) {
			continue
		}
		ref, err := url.Parse(strings.ReplaceAll(m[1], "&amp;", "&"))
		if err != nil || ref.Host != "" || ref.Scheme != "" {
			out = append(out, m[1])
			continue
		}
		out = append(out, base.ResolveReference(ref).RequestURI())
	}
	return slices.Compact(slices.Sorted(slices.Values(out)))
}

// bundleTag is where Seerr's client compares the commit tag next build
// baked into it with the one /api/v1/status reports, and shows its
// "Seerr Updated" modal, which asks for a reload, when they differ
// (src/components/StatusChecker): the minifier keeps the baked tag as a
// string literal.
var bundleTag = regexp.MustCompile(`"([^"\\]*)"!==[\w$]+\.commitTag\b`)

// TestNoReloadModal reads the scripts the setup page names, as a browser
// loads them: the commit tag the client was built with, where it compares
// it with the server's, is exactly the one /api/v1/status reports, so the
// UI never asks for a reload that changes nothing.
func TestNoReloadModal(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s := startSeerr(tb, e, image, harness.Contract(tmpfsSize), configVolume(tb, e))
	checks := harness.NewChecks(tb)
	var st status
	send(tb, s.C, http.MethodGet, statusPath, nil, nil, http.StatusOK, &st)
	page, err := s.get(tb.Context(), "/setup")
	if err != nil || page.Status != http.StatusOK {
		tb.Fatalf("GET /setup: %d %v", page.Status, err)
	}
	var tags []string
	for _, ref := range pageRefs("/setup", page.Body) {
		if !strings.HasSuffix(ref, ".js") {
			continue
		}
		js, err := s.get(tb.Context(), ref)
		if err != nil || js.Status != http.StatusOK {
			tb.Fatalf("GET %s, which /setup names: %d %v", ref, js.Status, err)
		}
		for _, m := range bundleTag.FindAllStringSubmatch(js.Body, -1) {
			tags = append(tags, m[1])
		}
	}
	checks.True("the client compares the server's commit tag with one it was built with", len(tags) > 0, "")
	harness.Equal(checks, "each commit tag the client was built with is the server's", st.CommitTag,
		strings.Join(slices.Compact(slices.Sorted(slices.Values(tags))), " "))
}

// optimisedIcon asks Next's image optimiser, in s, for one of Seerr's own
// icons, 64 pixels wide, as WebP: the first such request writes Next's
// cache, through /app/.next/cache, which leads to /config/cache/next.
func optimisedIcon(tb testing.TB, s *seerr) answer {
	tb.Helper()
	a, err := inHTTP(tb.Context(), s.C, http.MethodGet, loopbackOrigin+"/_next/image?url=%2Fandroid-chrome-192x192.png&w=64&q=75",
		map[string]string{"Accept": "image/webp"}, "")
	if err != nil {
		tb.Fatal(err)
	}
	return a
}

// optimiserCacheCode is Node that prints, as JSON, every file under
// /config/cache/next/images: where Next's image optimiser caches.
const optimiserCacheCode = `const fs = require('node:fs');
let files = [];
try { files = fs.readdirSync('/config/cache/next/images', { recursive: true, withFileTypes: true })
  .filter((d) => d.isFile()).map((d) => d.parentPath + '/' + d.name); } catch {}
process.stdout.write(JSON.stringify(files));
`

// optimiserCache returns the files Next's image optimiser cached in s.
func optimiserCache(tb testing.TB, s *seerr) []string {
	tb.Helper()
	out, err := inNode(tb.Context(), s.C, "", optimiserCacheCode)
	if err != nil {
		tb.Fatal(err)
	}
	var files []string
	if err := json.Unmarshal([]byte(out), &files); err != nil {
		tb.Fatalf("reading the optimiser's cache: %v: %s", err, harness.Clip(out))
	}
	return files
}

// writeTmpCode is Node that tries to write a file in /tmp, and prints the
// error's code, or "written".
const writeTmpCode = `try { require('node:fs').writeFileSync('/tmp/divbast-check', 'x'); console.log('written'); }
catch (e) { console.log(e.code); }
`

// TestRunsWithoutTmp runs Seerr under the contract less its one tmpfs:
// /tmp is the read-only root's, so nothing can write there. Seerr starts
// healthy all the same, sets up, signs a user in, serves its sign-in page
// and an image through Next's optimiser, which caches in /config, and its
// log says its server is ready, and holds none of startLacks: Seerr, Next
// and Node need no /tmp, since TMPDIR is /config/tmp.
func TestRunsWithoutTmp(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s := startSeerr(tb, e, image, harness.Contract(""), configVolume(tb, e))
	checks := harness.NewChecks(tb)
	out, err := inNode(tb.Context(), s.C, "", writeTmpCode)
	harness.Equal(checks, "/tmp cannot be written", "EROFS", strings.TrimSpace(out)+errString(err))
	signIn(tb, s, setUp(tb, e, image, s))
	login, err := s.get(tb.Context(), "/login")
	checks.True("GET /login answers 200", err == nil && login.Status == http.StatusOK, errString(err))
	img := optimisedIcon(tb, s)
	checks.True("Next's optimiser answers 200 with WebP", img.Status == http.StatusOK && img.Type == "image/webp", img.Type)
	checks.True("it cached the image in /config/cache/next/images", len(optimiserCache(tb, s)) > 0, "")
	logHasLine(tb, s.C, readyLine)
	for _, needle := range startLacks {
		harness.LogLacks(tb, s.C, "Seerr's log does not say "+needle, needle)
	}
}
