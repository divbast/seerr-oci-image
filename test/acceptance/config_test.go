// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// refuseWithin bounds a start that must stop before Seerr does, so that
// one that hangs still fails. It is generous on purpose: what a refusal
// proves is what happens, not how fast, and the engine's own record of a
// container's exit can lag seconds behind PID 1's under the suite's load.
const refuseWithin = 30 * time.Second

// seerrStarted are the lines Seerr logs as it starts, the first of them
// first: the commit tag, which it logs as it loads its modules, then its
// version. A refusal comes before Node, so neither is ever in its log.
var seerrStarted = []string{"Commit Tag: ", "Starting Seerr version "}

// refusal runs spec, detached, on no network, with the engine told never
// to restart it, and checks it exits non-zero within refuseWithin,
// printing exactly one line, want, and none of seerrStarted, so Seerr
// never started; and that the engine then has it exited, once it has
// cleaned up after it, never started again.
func refusal(tb testing.TB, e harness.Engine, spec *harness.RunSpec, want string) {
	tb.Helper()
	spec.Network, spec.HealthCmd = "none", nil
	spec.Extra = append(engineLogs(e), "--restart", "no")
	c, err := e.Start(tb.Context(), tb, spec)
	if err != nil {
		tb.Fatal(err)
	}
	checks := harness.NewChecks(tb)
	code, err := c.WaitExit(tb.Context(), refuseWithin)
	if err != nil {
		tb.Fatal(err)
	}
	checks.True("the start exits non-zero", code != 0, strconv.Itoa(code))
	logs, err := c.Logs(tb.Context())
	if err != nil {
		tb.Fatal(err)
	}
	got := lines(logs)
	checks.True("it prints one line: "+want, len(got) == 1 && got[0] == want, harness.Clip(logs))
	for _, line := range seerrStarted {
		checks.True("Seerr never started: its log has no "+strconv.Quote(line), !strings.Contains(logs, line), harness.Clip(logs))
	}
	// Podman has a container that ended "stopped" until its cleanup
	// process has unmounted it, and "exited" after
	var state string
	err = harness.Poll(tb.Context(), cleanupWithin, healthEvery, func(ctx context.Context) error {
		in, ierr := c.Inspect(ctx)
		if ierr != nil {
			return ierr
		}
		if state = in.State.Status; state != "exited" {
			return harness.NotYet(errors.New("the engine has it " + state))
		}
		return nil
	})
	checks.True("the engine has it exited", err == nil, state+" "+errString(err))
	st, err := stateOf(tb.Context(), e, c)
	if err != nil {
		tb.Fatal(err)
	}
	harness.Equal(checks, "the engine never started it again", 0, st.RestartCount)
}

// cleanupWithin bounds the engine's own cleanup of a container that
// ended.
const cleanupWithin = 10 * time.Second

// cannotWrite is the one line PID 1 prints when path, in /config, cannot
// be written by uid 65532, for the error it met: it says to give the
// folder mounted at /config to uid 65532.
func cannotWrite(path, reason string) string {
	return "divbast-seerr: " + path + " cannot be written by uid 65532 (" + reason + "). " +
		"Seerr writes everything in /config, so give it, and everything in it, to uid 65532: " +
		"chown -R 65532:65532 <dir> as root, where <dir> is the folder mounted at /config"
}

// upstreamLayoutCode is Node that fills /config as upstream's image
// leaves its /app/config, which a user carries over: its settings, with
// the copy Seerr's settings migrator writes at every start, its database
// and its logs, linked as Seerr's logger links them; then gives
// every entry to uid 1000, upstream's user, and /config itself to the
// owner process.argv[1] names, mode 0755.
const upstreamLayoutCode = `for (const d of ['db', 'logs', 'cache/images']) fs.mkdirSync('/config/' + d, { recursive: true });
fs.writeFileSync('/config/settings.json', '{"main":{"applicationTitle":"Seerr"}}');
fs.writeFileSync('/config/settings.old.json', '{"main":{"applicationTitle":"Seerr"}}');
for (const f of ['db/db.sqlite3', 'logs/seerr-2026-11-30.log', 'logs/.machinelogs-2026-11-30.json']) fs.writeFileSync('/config/' + f, '');
fs.symlinkSync('seerr-2026-11-30.log', '/config/logs/seerr.log');
fs.symlinkSync('.machinelogs-2026-11-30.json', '/config/logs/.machinelogs.json');
for (const p of fs.readdirSync('/config', { recursive: true })) fs.lchownSync('/config/' + p, 1000, 1000);
const top = Number(process.argv[1]);
fs.chownSync('/config', top, top);
fs.chmodSync('/config', 0o755);
`

// oldSettingsForeignCode is upstreamLayoutCode, then everything given to
// uid 65532 but the settings migrator's copy, settings.old.json, which
// Seerr rewrites at every start, and stops on, exit 0, when it cannot.
const oldSettingsForeignCode = upstreamLayoutCode + `for (const p of fs.readdirSync('/config', { recursive: true })) fs.lchownSync('/config/' + p, 65532, 65532);
fs.lchownSync('/config/settings.old.json', 1000, 1000);
`

// TestServeRefusals starts the image on a /config Seerr cannot use, and
// with a PORT that is not the image's, as a compose file copied from
// upstream's documentation sets it. Under --restart no, each start stops
// before Seerr starts, non-zero, with one line saying what is wrong and what
// to do, and is not started again: a /config volume mounted read-only;
// none mounted, which leaves the image's own, on its read-only root, and
// is told to mount one; one
// carried over from upstream's image, all uid 1000's; the same, of which
// only the top folder was given to uid 65532, which Seerr would start on,
// and stop at its first write; the same, all given to uid 65532 but the
// settings.old.json Seerr rewrites at every start; and PORT=5055.
func TestServeRefusals(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	cases := map[string]struct {
		mount func(t *testing.T) []harness.Mount
		env   map[string]string
		want  string
	}{
		"a read-only volume": {
			mount: func(t *testing.T) []harness.Mount {
				t.Helper()
				vol := configVolume(t, e)
				vol.ReadOnly = true
				return []harness.Mount{vol}
			},
			want: cannotWrite("/config", "read-only file system"),
		},
		"no volume": {
			mount: func(*testing.T) []harness.Mount { return nil },
			want:  "divbast-seerr: nothing is mounted at /config. Seerr keeps all its state there, so mount a volume or a folder at /config",
		},
		"upstream's /config, uid 1000's": {
			mount: func(t *testing.T) []harness.Mount {
				t.Helper()
				vol := configVolume(t, e)
				prepare(t, e, image, vol, upstreamLayoutCode, "1000")
				return []harness.Mount{vol}
			},
			want: cannotWrite("/config", "permission denied"),
		},
		"upstream's /config, its top alone uid 65532's": {
			mount: func(t *testing.T) []harness.Mount {
				t.Helper()
				vol := configVolume(t, e)
				prepare(t, e, image, vol, upstreamLayoutCode, "65532")
				return []harness.Mount{vol}
			},
			want: cannotWrite("/config/settings.json", "permission denied"),
		},
		"upstream's /config, all uid 65532's but settings.old.json": {
			mount: func(t *testing.T) []harness.Mount {
				t.Helper()
				vol := configVolume(t, e)
				prepare(t, e, image, vol, oldSettingsForeignCode, "65532")
				return []harness.Mount{vol}
			},
			want: cannotWrite("/config/settings.old.json", "permission denied"),
		},
		"PORT=5055": {
			mount: func(t *testing.T) []harness.Mount {
				t.Helper()
				return []harness.Mount{configVolume(t, e)}
			},
			env:  map[string]string{"PORT": "5055"},
			want: "divbast-seerr: PORT is 5055; this image serves on 8080, so leave PORT unset",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			spec := seerrSpec(e, image, "none", harness.Contract(tmpfsSize), c.mount(t)...)
			spec.Env = c.env
			refusal(t, e, &spec, c.want)
		})
	}
}

// notEveryAddress is the line the shipped probe prints when Seerr listens
// on 8080 on loopback alone, as HOST=127.0.0.1 has it.
const notEveryAddress = "listen: 8080 is not listened on every address: Seerr listens on it only on loopback (127.0.0.1), " +
	"so nothing outside the container reaches it. It must listen on every address: leave HOST unset, or set it to :: or " +
	"0.0.0.0, and restart the container"

// unhealthyWithin bounds the engine's verdict, with the check run every
// healthQuick and two failures in a row making the container unhealthy:
// the verdict needs a check run after Seerr listens, at most two
// intervals after, 4 s; Seerr's slowest start measured, under load, was
// 12 s, so 16 s, and a minute leaves about four times that.
const (
	unhealthyWithin = time.Minute
	healthQuick     = "2s"
)

// TestHostLoopbackUnhealthy starts the image with HOST=127.0.0.1, as a
// compose file copied from upstream's documentation for building from
// source sets it: Seerr starts and listens on loopback alone, so the
// shipped probe fails with the line saying 8080 is not listened on every
// address and what to change, and the engine, running the image's own
// check every healthQuick rather than every 30 s, marks the container
// unhealthy with that line as its newest check (loopbackVerdict): a
// verdict on Seerr listening on loopback, not on the checks that failed
// while it started. Every page still renders,
// since Seerr's pages ask its API on HOST.
func TestHostLoopbackUnhealthy(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	spec := seerrSpec(e, image, isolated(tb, e), harness.Contract(tmpfsSize), configVolume(tb, e))
	spec.Env = map[string]string{"HOST": "127.0.0.1"}
	spec.Extra = append(spec.Extra, "--health-interval", healthQuick, "--health-start-period", healthQuick, "--health-retries", "2")
	c, err := e.Start(tb.Context(), tb, &spec)
	if err != nil {
		tb.Fatal(err)
	}
	checks := harness.NewChecks(tb)
	// Seerr names the address it listens on when HOST is set
	logHasLine(tb, c, "Server ready on 127.0.0.1 port 8080")
	hideKey(tb, c)
	code, out, err := probeHealth(tb.Context(), c)
	checks.True("the shipped probe fails, saying 8080 is not listened on every address",
		err == nil && code == 1 && out == notEveryAddress, fmt.Sprintf("exit %d: %s %v", code, out, err))

	var health *harness.Health
	err = harness.Poll(tb.Context(), unhealthyWithin, healthEvery, func(ctx context.Context) error {
		in, ierr := c.Inspect(ctx)
		if ierr != nil {
			return harness.NotYet(ierr)
		}
		if health = in.State.Health; !loopbackVerdict(health) {
			return harness.NotYet(errors.New("not unhealthy with the line as its newest check yet"))
		}
		return nil
	})
	checks.True(e.Name()+" marks the container unhealthy, its newest health check the line", err == nil, errString(err)+" "+healthShown(health))

	key, err := apiKey(tb.Context(), c)
	if err != nil {
		tb.Fatal(err)
	}
	s := &seerr{C: c, Network: spec.Network, key: key}
	servesPage(tb, s, "/setup")
	u := setUp(tb, e, image, s)
	signIn(tb, s, u)
	servesPage(tb, s, "/login")
}

// carriedOver is where the carried-over /config folders are, which
// testdata/carried-over/make-fixtures.sh made, and fixtureDir where a
// preparing container sees one.
const (
	carriedOver = "testdata/carried-over"
	fixtureDir  = "/fixture"
)

// carryOverCode is Node that copies the fixture at fixtureDir into
// /config, links as links and without the REUSE sidecars, which are the
// repository's and no image's, and gives /config and all in it to the
// uid and gid process.argv[1] names, as a user's chown -R does.
const carryOverCode = `fs.cpSync('/fixture', '/config', { recursive: true, verbatimSymlinks: true, filter: (p) => !p.endsWith('.license') });
const id = Number(process.argv[1]);
for (const p of fs.readdirSync('/config', { recursive: true })) fs.lchownSync('/config/' + p, id, id);
fs.chownSync('/config', id, id);
`

// carriedUser is the local user upstream's image made in the seerr
// fixture, with their password: a test fixture's, in the open.
var carriedUser = localUser{Email: "carried@example.test", Password: "carried-over-password"}

// TestCarriedOverConfig carries a /config over from upstream's image and
// from Overseerr's, each as that image left it (testdata/carried-over),
// owned by uid 1000, upstream's user: the image refuses it, with the line
// that says to chown it to 65532. Once chowned, as that line says, Seerr
// starts on it. Upstream's keeps its settings, its API key and the
// application title, and its users, the local one signing in with the
// password upstream's bcrypt hashed. Each keeps the logs the old image
// wrote, and Seerr logs on beside them. Overseerr's, whose settings name no
// media server, migrates: Seerr logs the migration, and the settings now
// name Plex, and Seerr's title in place of Overseerr's.
func TestCarriedOverConfig(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	for _, from := range []string{"seerr", "overseerr"} {
		t.Run(from, func(t *testing.T) {
			t.Parallel()
			tb := redacting(t)
			dir, err := filepath.Abs(filepath.Join(carriedOver, from))
			if err != nil {
				tb.Fatal(err)
			}
			fixture := harness.Mount{Source: dir, Target: fixtureDir, ReadOnly: true}
			var settings struct {
				Main struct {
					APIKey string `json:"apiKey"`
				} `json:"main"`
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				tb.Fatal(err)
			}
			data, err := root.ReadFile("settings.json")
			_ = root.Close() // read-only, so nothing to lose
			if err != nil {
				tb.Fatal(err)
			}
			if err = json.Unmarshal(data, &settings); err != nil {
				tb.Fatal(err)
			}
			tb.hide(settings.Main.APIKey)
			vol := configVolume(tb, e)
			prepareWith(tb, e, image, []harness.Mount{vol, fixture}, carryOverCode, "1000")
			spec := seerrSpec(e, image, "none", harness.Contract(tmpfsSize), vol)
			refusal(tb, e, &spec, cannotWrite("/config", "permission denied"))

			prepareWith(tb, e, image, []harness.Mount{vol, fixture}, carryOverCode, "65532")
			s := startSeerr(tb, e, image, harness.Contract(tmpfsSize), vol)
			checks := harness.NewChecks(tb)
			// Overseerr's carries no user, for the API key to act as, so
			// the settings are read from Seerr's own file
			out, err := inNode(tb.Context(), s.C, "", `process.stdout.write(require('node:fs').readFileSync(process.argv[1], 'utf8'))`,
				settingsJSON)
			if err != nil {
				tb.Fatal(err)
			}
			var now struct {
				Main struct {
					APIKey           string `json:"apiKey"`
					ApplicationTitle string `json:"applicationTitle"`
					MediaServerType  int    `json:"mediaServerType"`
				} `json:"main"`
			}
			if err = json.Unmarshal([]byte(out), &now); err != nil {
				tb.Fatal(err)
			}
			main := now.Main
			checks.True("Seerr keeps the carried-over API key", main.APIKey == settings.Main.APIKey, "")
			if from == "overseerr" {
				logHasLine(tb, s.C, "Overseerr to Seerr migration completed successfully")
				carriedLogs(tb, s)
				checks.True("the settings now name Plex, and Seerr's title", main.MediaServerType == plexServer &&
					main.ApplicationTitle == "Seerr", main.ApplicationTitle)
				return
			}
			carriedLogs(tb, s)
			harness.Equal(checks, "Seerr keeps the carried-over title", "Carried Over", main.ApplicationTitle)
			var users struct {
				Results []struct {
					Email string `json:"email"`
				} `json:"results"`
			}
			s.api(tb, http.MethodGet, "/api/v1/user?take=10&sort=created", nil, http.StatusOK, &users)
			emails := make([]string, 0, len(users.Results))
			for _, u := range users.Results {
				emails = append(emails, u.Email)
			}
			slices.Sort(emails)
			harness.Equal(checks, "Seerr keeps the carried-over users", "admin@example.test, carried@example.test",
				strings.Join(emails, ", "))
			signIn(tb, s, carriedUser)
		})
	}
}

// carriedLogsCode is Node that prints, as JSON, the files and links in
// /config/logs, each with its owner, and what /config/logs/seerr.log, the
// link Seerr's logger keeps to the day's file, holds.
const carriedLogsCode = `const fs = require('node:fs');
const entries = fs.readdirSync('/config/logs').map((n) => [n, fs.lstatSync('/config/logs/' + n).uid]);
process.stdout.write(JSON.stringify({ entries, today: fs.readFileSync('/config/logs/seerr.log', 'utf8') }));`

// carriedLogs checks the logs folder carried over: every file in it
// Seerr's, as the chown left it, those the old image wrote still there,
// and Seerr's own log, through its link, holding this start. When the
// fixture's day is today, that is the carried file, appended to.
func carriedLogs(tb testing.TB, s *seerr) {
	tb.Helper()
	out, err := inNode(tb.Context(), s.C, "", carriedLogsCode)
	if err != nil {
		tb.Fatal(err)
	}
	var got struct {
		Entries [][2]any `json:"entries"`
		Today   string   `json:"today"`
	}
	if err = json.Unmarshal([]byte(out), &got); err != nil {
		tb.Fatal(err)
	}
	checks := harness.NewChecks(tb)
	names := make([]string, 0, len(got.Entries))
	var foreign []string
	for _, e := range got.Entries {
		name, _ := e[0].(string)
		names = append(names, name)
		if uid, _ := e[1].(float64); uid != 65532 {
			foreign = append(foreign, name)
		}
	}
	harness.Equal(checks, "every file in /config/logs is uid 65532's", "none", none(foreign))
	checks.True("the old image's logs are still there", slices.ContainsFunc(names, func(n string) bool {
		return strings.HasSuffix(n, "-2026-11-30.log")
	}), strings.Join(names, ", "))
	checks.True("Seerr's log, through its link, holds this start", strings.Contains(got.Today, readyLine), harness.Clip(got.Today))
}

// plexServer is the media server type Seerr records for Plex
// (MediaServerType.PLEX in server/constants/server.ts).
const plexServer = 1
