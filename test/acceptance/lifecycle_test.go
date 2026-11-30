// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
	"github.com/divbast/seerr-oci-image/internal/supervise"
)

// stops is how many times TestDockerStop stops Seerr and starts it again.
const stops = 20

// notStopped is what PID 1 logs when Node has not ended supervise.StopBound
// after the SIGTERM, and it kills it: the container then exits 137.
var notStopped = fmt.Sprintf("divbast-seerr: seerr did not stop within %s", supervise.StopBound)

// dbCheckCode is Node that opens Seerr's database read-only, through the
// image's sqlite3, beside Seerr's own connection, and prints, as JSON,
// what SQLite's integrity check says of it and how many users it holds.
const dbCheckCode = `const sqlite3 = require('/app/node_modules/sqlite3');
const db = new sqlite3.Database('/config/db/db.sqlite3', sqlite3.OPEN_READONLY);
db.all('pragma integrity_check', (e, rows) => {
  if (e) throw e;
  db.get('select count(*) as n from user', (e, r) => {
    if (e) throw e;
    db.close(() => process.stdout.write(JSON.stringify({ integrity: rows.map((x) => x.integrity_check).join('; '), users: r.n })));
  });
});
`

// dbState is what dbCheckCode prints.
type dbState struct {
	Integrity string `json:"integrity"`
	Users     int    `json:"users"`
}

// checkDB reads dbState in s.
func checkDB(tb testing.TB, s *seerr) dbState {
	tb.Helper()
	out, err := inNode(tb.Context(), s.C, "", dbCheckCode)
	if err != nil {
		tb.Fatalf("checking the database: %v", err)
	}
	var st dbState
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		tb.Fatalf("the database check printed %s", harness.Clip(out))
	}
	return st
}

// TestDockerStop stops a healthy, set-up Seerr as a user does, with
// <engine> stop, stops times over, on one /config: each time the container
// exits 0, which PID 1 gives only when Node ended on the SIGTERM it passed
// on, before supervise.StopBound, past which it kills Node, logs
// notStopped and exits 137; and the next start, in the same container,
// is healthy again, its database passing SQLite's integrity check with
// both its users still in it. Node ends on the SIGTERM PID 1 passes on at
// once, with no handler of Seerr's, so whatever SQLite had not yet
// written back stays in the write-ahead log, which the next open replays.
// The engine's own time is not held to a bound but stopWithin, against a
// hang: under load it lags PID 1's exit by seconds. The slowest stop, and
// the slowest start, are logged.
func TestDockerStop(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	begun := time.Now()
	s := startSeerr(tb, e, image, harness.Contract(tmpfsSize), configVolume(tb, e))
	slowestStart := time.Since(begun)
	signIn(tb, s, setUp(tb, e, image, s))
	checks := harness.NewChecks(tb)
	var slowestStop time.Duration
	for i := 1; i <= stops; i++ {
		took, code := stop(tb, e, s.C)
		slowestStop = max(slowestStop, took)
		harness.Equal(checks, fmt.Sprintf("stop %d: the container exits 0, as PID 1 does when Node ended on the SIGTERM it passed on", i), 0, code)
		checks.True(fmt.Sprintf("stop %d: it ends within %s", i, stopWithin), took < stopWithin, took.String())
		logs, err := s.C.Logs(tb.Context())
		if err != nil {
			tb.Fatal(err)
		}
		checks.True(fmt.Sprintf("stop %d: PID 1 never had to kill Node: its log has no %q", i, notStopped), !strings.Contains(logs, notStopped), harness.Clip(logs))
		begun = time.Now()
		startAgain(tb, e, s.C)
		if err := waitHealthy(tb.Context(), s.C); err != nil {
			tb.Fatalf("the start after stop %d: Seerr never became healthy: %v", i, err)
		}
		slowestStart = max(slowestStart, time.Since(begun))
		db := checkDB(tb, s)
		harness.Equal(checks, fmt.Sprintf("start %d: the database passes SQLite's integrity check", i+1), "ok", db.Integrity)
		harness.Equal(checks, fmt.Sprintf("start %d: the database holds both users", i+1), 2, db.Users)
		if tb.Failed() {
			return
		}
	}
	tb.Logf("%s, %d stops: the slowest took %s until the engine had it exited; the slowest of %d starts took %s to healthy",
		e.Name(), stops, slowestStop, stops+1, slowestStart)
}

// writableRoot is the contract less its read-only root and its /tmp: a
// container whose own filesystem takes every write, so the engine's diff
// shows anything written outside the volume.
var writableRoot = harness.Confinement{User: "65532:65532", CapDropAll: true, NoNewPrivileges: true}

// diffOf returns the paths the engine's diff lists for c, each as
// "<kind> <path>": what c changed in its own filesystem, outside its
// mounts.
func diffOf(tb testing.TB, e harness.Engine, c *harness.Container) []string {
	tb.Helper()
	out, err := exec.CommandContext(tb.Context(), e.Name(), "diff", c.ID).Output() //nolint:gosec // G204: the engine and the container are the harness's own
	if err != nil {
		tb.Fatalf("%s diff %s: %v", e.Name(), c, err)
	}
	return lines(string(out))
}

// nodeEnvCode is Node that prints, as JSON, the environment of the
// process running Seerr's server: TMPDIR and XDG_CACHE_HOME alone.
const nodeEnvCode = `const fs = require('node:fs');
const pids = fs.readdirSync('/proc').filter((d) => /^\d+$/.test(d) && d !== String(process.pid)).filter((d) => {
  try { return fs.readFileSync('/proc/' + d + '/cmdline', 'utf8').split('\0').includes('/app/dist/index.js'); } catch { return false; }
});
const out = { pids: pids.length };
if (pids.length === 1) {
  for (const kv of fs.readFileSync('/proc/' + pids[0] + '/environ', 'utf8').split('\0')) {
    const [k, ...v] = kv.split('=');
    if (k === 'TMPDIR' || k === 'XDG_CACHE_HOME') out[k] = v.join('=');
  }
}
process.stdout.write(JSON.stringify(out));
`

// TestNoWritesOutsideConfig runs Seerr on a root it could write, with no
// tmpfs: through its first start, its setup, a local user's sign-in, its
// sign-in page and an image through Next's optimiser, then <engine>
// stop. Seerr's Node has TMPDIR at /config/tmp and XDG_CACHE_HOME at
// /config/cache; the optimiser caches in /config/cache/next, where the
// image's /app/.next/cache leads; and the engine's diff of that container
// lists nothing outside /config beyond what it lists for a container of
// the same image and flags that only printed the version: what the engine
// itself writes.
func TestNoWritesOutsideConfig(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)

	bspec := seerrSpec(e, image, isolated(tb, e), writableRoot, configVolume(tb, e))
	bspec.Entrypoint, bspec.Args = []string{binary}, []string{"version"}
	baseline, err := e.Start(tb.Context(), tb, &bspec)
	if err != nil {
		tb.Fatal(err)
	}
	if code, werr := baseline.WaitExit(tb.Context(), time.Minute); werr != nil || code != 0 {
		tb.Fatalf("%s version: exit %d: %v", binary, code, werr)
	}
	engineOwn := diffOf(tb, e, baseline)

	s := startSeerr(tb, e, image, writableRoot, configVolume(tb, e))
	checks := harness.NewChecks(tb)
	out, err := inNode(tb.Context(), s.C, "", nodeEnvCode)
	var env struct {
		PIDs     int    `json:"pids"`
		TmpDir   string `json:"TMPDIR"`
		CacheDir string `json:"XDG_CACHE_HOME"`
	}
	if err == nil {
		err = json.Unmarshal([]byte(out), &env)
	}
	checks.True("one process runs Seerr's server", err == nil && env.PIDs == 1, out+errString(err))
	harness.Equal(checks, "Seerr's Node has TMPDIR at /config/tmp", configDir+"/tmp", env.TmpDir)
	harness.Equal(checks, "Seerr's Node has XDG_CACHE_HOME at /config/cache", configDir+"/cache", env.CacheDir)

	signIn(tb, s, setUp(tb, e, image, s))
	login, err := s.get(tb.Context(), "/login")
	checks.True("GET /login answers 200", err == nil && login.Status == http.StatusOK, errString(err))
	img := optimisedIcon(tb, s)
	checks.True("Next's optimiser answers 200 with WebP", img.Status == http.StatusOK && img.Type == "image/webp", img.Type)
	cached := optimiserCache(tb, s)
	checks.True("it cached the image in /config/cache/next/images, through /app/.next/cache", len(cached) > 0, "")
	if _, code := stop(tb, e, s.C); code != 0 {
		tb.Fatalf("%s stop: exit %d", e.Name(), code)
	}

	var outside []string
	for _, l := range diffOf(tb, e, s.C) {
		p := l[strings.IndexByte(l, ' ')+1:]
		if p != configDir && !strings.HasPrefix(p, configDir+"/") && !slices.Contains(engineOwn, l) {
			outside = append(outside, l)
		}
	}
	harness.Equal(checks, "what Seerr wrote outside /config", "none", none(outside))
	tb.Logf("%s diff of a container that only printed the version: %s", e.Name(), none(engineOwn))
}
