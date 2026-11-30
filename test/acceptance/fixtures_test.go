// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// Where Seerr keeps its state, and what the suite reads there.
const (
	// settingsJSON is Seerr's settings file, which it writes at its first
	// start, with the API key in it.
	settingsJSON = configDir + "/settings.json"
	// database is Seerr's SQLite database, which it keeps in WAL mode.
	database = configDir + "/db/db.sqlite3"
)

// nodeBin is the image's Node, which runs Seerr, and which the suite runs
// its own small programs in: the image has no shell and no other
// interpreter.
const nodeBin = "/usr/bin/node"

// loopbackOrigin is Seerr from inside its own container. Every container
// here is on a network with no route out, which the engine publishes no
// port from, so every request to Seerr is sent from inside.
var loopbackOrigin = "http://127.0.0.1:" + strconv.Itoa(appPort)

// healthEvery is how often a wait asks again.
const healthEvery = time.Second

// asRoot runs the image's Node as root, for the setup of a volume a test
// needs owned otherwise: on no network, read-only, with no new privileges.
var asRoot = harness.Confinement{User: "0:0", ReadOnly: true, NoNewPrivileges: true}

// engineLogs keeps Podman's container logs in a file of its own, k8s-file:
// journald, Podman's default, rate-limits, and a test that reads a log
// would see lines go missing.
func engineLogs(e harness.Engine) []string {
	if e.Name() == "podman" {
		return []string{"--log-driver", "k8s-file"}
	}
	return nil
}

// configVolume is a new, empty volume at /config, which the engine gives
// the image's owner of /config, uid 65532, on its first mount.
func configVolume(tb testing.TB, e harness.Engine) harness.Mount {
	tb.Helper()
	name, err := e.Volume(tb.Context(), tb, "")
	if err != nil {
		tb.Fatal(err)
	}
	return harness.Mount{Source: name, Target: configDir, Volume: true}
}

// isolated is a new network with no route out, removed when tb ends:
// Seerr calls TMDB, GitHub and plex.tv, and no test here may wait on them,
// or reach them.
func isolated(tb testing.TB, e harness.Engine) string {
	tb.Helper()
	network, err := e.Network(tb.Context(), tb, "", "", true)
	if err != nil {
		tb.Fatal(err)
	}
	return network
}

// prepare runs code, a Node program with fs in scope, in the image as
// root, on no network, with vol at /config and args as process.argv[1:]:
// to own it, or fill it, as a test needs. It leaves a
// file there, so the engine never re-owns the volume, which it does to an
// empty one on each mount.
func prepare(tb testing.TB, e harness.Engine, image string, vol harness.Mount, code string, args ...string) {
	tb.Helper()
	prepareWith(tb, e, image, []harness.Mount{vol}, code, args...)
}

// prepareWith is prepare with mounts, the first of them /config's, and
// the rest beside it, such as a fixture's folder to copy in.
func prepareWith(tb testing.TB, e harness.Engine, image string, mounts []harness.Mount, code string, args ...string) {
	tb.Helper()
	vol := mounts[0]
	res, err := e.Run(tb.Context(), tb, &harness.RunSpec{
		Image:      image,
		Network:    "none",
		Confine:    asRoot,
		Mounts:     mounts,
		Entrypoint: []string{nodeBin},
		Args:       slices.Concat([]string{"-e", "const fs = require('node:fs');\nfs.writeFileSync('/config/.prepared', '');\n" + code}, args),
	})
	if err != nil || res.Code != 0 {
		tb.Fatalf("preparing %s: %v, exit %d: %s", vol.Source, err, res.Code, res.Stderr)
	}
}

// seerrSpec is a container of the image under confine, as every test
// starts Seerr: on network, with mounts, the health command Podman needs,
// and Podman's log kept whole.
func seerrSpec(e harness.Engine, image, network string, confine harness.Confinement, mounts ...harness.Mount) harness.RunSpec {
	return harness.RunSpec{
		Image:     image,
		Network:   network,
		Confine:   confine,
		Mounts:    mounts,
		HealthCmd: healthCmd,
		Extra:     engineLogs(e),
	}
}

// seerr is a Seerr container a test started, healthy, its API key,
// which the test's redactor hides, and the fakes on its network, once a
// test has started them there.
type seerr struct {
	C       *harness.Container
	Network string
	key     string
	fakes   *fakes
}

// startSeerr starts Seerr from image under confine, on a network of its
// own with no route out, with mounts, waits until the shipped probe
// passes, and reads the API key Seerr made, which r hides from then on.
func startSeerr(r *redactor, e harness.Engine, image string, confine harness.Confinement, mounts ...harness.Mount) *seerr {
	r.Helper()
	return startSeerrOn(r, e, image, isolated(r, e), nil, confine, mounts...)
}

// startSeerrOn is startSeerr on network, with env.
func startSeerrOn(r *redactor, e harness.Engine, image, network string, env map[string]string, confine harness.Confinement,
	mounts ...harness.Mount,
) *seerr {
	r.Helper()
	spec := seerrSpec(e, image, network, confine, mounts...)
	spec.Env = env
	c, err := e.Start(r.Context(), r, &spec)
	if err != nil {
		r.Fatal(err)
	}
	if err = waitHealthy(r.Context(), c); err != nil {
		hideKey(r, c)
		r.Fatalf("Seerr never became healthy: %v", err)
	}
	key, err := apiKey(r.Context(), c)
	if err != nil {
		r.Fatal(err)
	}
	r.hide(key)
	return &seerr{C: c, Network: network, key: key}
}

// hideKey has r hide the API key in c's settings.json, if Seerr has
// written one, before a failure prints the container's log: the harness
// prints it when the test ends failed.
func hideKey(r *redactor, c *harness.Container) {
	r.Helper()
	if key, err := apiKey(r.Context(), c); err == nil {
		r.hide(key)
	}
}

// readyLine is what Seerr's log says once its server listens, which a
// start always prints.
const readyLine = "Server ready on port 8080"

// logWithin bounds the wait for a line to reach the engine's log.
const logWithin = 10 * time.Second

// logHasLine checks c's log holds needle within logWithin: the line the
// checks for what a log lacks stand on, since an empty or lost log lacks
// everything.
func logHasLine(tb testing.TB, c *harness.Container, needle string) {
	tb.Helper()
	var logs string
	err := harness.Poll(tb.Context(), logWithin, healthEvery, func(ctx context.Context) error {
		var lerr error
		if logs, lerr = c.Logs(ctx); lerr != nil {
			return harness.NotYet(lerr)
		}
		if !strings.Contains(logs, needle) {
			return harness.NotYet(errors.New("not yet in the log"))
		}
		return nil
	})
	harness.NewChecks(tb).True("Seerr's log says "+needle, err == nil, errString(err)+" "+harness.Clip(logs))
}

// inNode runs code, a Node program, in c as the container's user, with
// stdin when it is not empty and args as process.argv[1:], and returns
// what it printed to stdout. An exit status other than 0 is an error.
func inNode(ctx context.Context, c *harness.Container, stdin, code string, args ...string) (string, error) {
	var in io.Reader
	if stdin != "" {
		in = strings.NewReader(stdin)
	}
	res, err := c.Exec(ctx, in, slices.Concat([]string{nodeBin, "-e", code}, args)...)
	if err != nil {
		return "", err
	}
	if res.Code != 0 {
		return string(res.Stdout), fmt.Errorf("node in %s: exit status %d: %s", c, res.Code, harness.Clip(string(res.Stderr)))
	}
	return string(res.Stdout), nil
}

// apiKey returns the API key Seerr made at its first start, main.apiKey
// in its settings.json in c. An empty one is an error: no redactor would
// hide it, and no API call would pass.
func apiKey(ctx context.Context, c *harness.Container) (string, error) {
	out, err := inNode(ctx, c, "", `process.stdout.write(JSON.parse(require('node:fs').readFileSync(process.argv[1], 'utf8')).main?.apiKey ?? '')`, settingsJSON)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", settingsJSON, err)
	}
	if out == "" {
		return "", fmt.Errorf("%s holds no main.apiKey", settingsJSON)
	}
	return out, nil
}

// answer is what one request inHTTP sent got back.
type answer struct {
	Status int `json:"status"`
	// Location is the Location header, and Cookies the Set-Cookie ones.
	Location string   `json:"location"`
	Cookies  []string `json:"cookies"`
	Type     string   `json:"type"`
	// Cache is Next's X-Nextjs-Cache header: HIT or MISS for an image
	// its optimiser served from its cache, or did not.
	Cache string `json:"cache"`
	Body  string `json:"body"`
}

// inHTTPCode is Node that sends one request from inside the container:
// the method, URL, headers and body come as JSON on stdin, so that no
// secret sits in a command line. It follows no redirect, gives up after
// 10 s, and prints the answer as JSON, its body in base64 when it is not
// text; it exits 3 when no answer came.
const inHTTPCode = `const chunks = [];
process.stdin.on('data', (d) => chunks.push(d));
process.stdin.on('end', async () => {
  const req = JSON.parse(Buffer.concat(chunks).toString());
  try {
    const res = await fetch(req.url, {
      method: req.method, headers: req.headers, body: req.body === '' ? undefined : req.body,
      redirect: 'manual', signal: AbortSignal.timeout(10000),
    });
    const type = res.headers.get('content-type') ?? '';
    const buf = Buffer.from(await res.arrayBuffer());
    const text = /^(text\/|application\/(json|javascript))/.test(type);
    process.stdout.write(JSON.stringify({
      status: res.status, location: res.headers.get('location') ?? '', cookies: res.headers.getSetCookie(),
      type, cache: res.headers.get('x-nextjs-cache') ?? '', body: text ? buf.toString() : buf.toString('base64'),
    }));
  } catch (e) {
    console.error(String(e.cause ?? e));
    process.exit(3);
  }
});
`

// inHTTP sends method to url from inside c, with header and body, and
// returns the answer. An error is a request that got no answer.
func inHTTP(ctx context.Context, c *harness.Container, method, url string, header map[string]string, body string) (answer, error) {
	if header == nil {
		header = map[string]string{}
	}
	req, err := json.Marshal(map[string]any{"method": method, "url": url, "headers": header, "body": body})
	if err != nil {
		return answer{}, err
	}
	out, err := inNode(ctx, c, string(req), inHTTPCode)
	if err != nil {
		return answer{}, fmt.Errorf("%s %s from inside %s: %w", method, url, c, err)
	}
	var a answer
	if err = json.Unmarshal([]byte(out), &a); err != nil {
		return answer{}, fmt.Errorf("%s %s from inside %s printed %s", method, url, c, harness.Clip(out))
	}
	return a, nil
}

// get sends GET path to Seerr in s, with no credentials.
func (s *seerr) get(ctx context.Context, path string) (answer, error) {
	return inHTTP(ctx, s.C, http.MethodGet, loopbackOrigin+path, nil, "")
}

// api sends method path to Seerr's API in s, with the API key, which acts
// as the first user, and body as JSON when it is not nil, and fails tb
// unless the answer is want. v, when not nil, takes the answer's JSON.
func (s *seerr) api(tb testing.TB, method, path string, body any, want int, v any) {
	tb.Helper()
	send(tb, s.C, method, path, map[string]string{"X-Api-Key": s.key}, body, want, v)
}

// send sends method path to Seerr in c with header, and body as JSON when
// it is not nil, and returns the answer once it is want, failing tb
// otherwise. v, when not nil, takes the answer's JSON.
func send(tb testing.TB, c *harness.Container, method, path string, header map[string]string, body any, want int, v any) answer {
	tb.Helper()
	h := map[string]string{"Accept": "application/json"}
	maps.Copy(h, header)
	var text string
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			tb.Fatal(err)
		}
		text, h["Content-Type"] = string(b), "application/json"
	}
	a, err := inHTTP(tb.Context(), c, method, loopbackOrigin+path, h, text)
	if err != nil {
		tb.Fatal(err)
	}
	if a.Status != want {
		tb.Fatalf("%s %s answered %d, want %d: %s", method, path, a.Status, want, harness.Clip(a.Body))
	}
	if v != nil {
		if err := json.Unmarshal([]byte(a.Body), v); err != nil {
			tb.Fatalf("%s %s answered no JSON: %v: %s", method, path, err, harness.Clip(a.Body))
		}
	}
	return a
}

// probeHealth runs the shipped probe in c, and returns its exit status and
// what it printed.
func probeHealth(ctx context.Context, c *harness.Container) (code int, out string, err error) {
	res, err := c.Exec(ctx, nil, healthCmd...)
	if err != nil {
		return -1, "", err
	}
	return res.Code, strings.TrimSpace(string(res.Stdout) + string(res.Stderr)), nil
}

// waitHealthy runs the shipped probe in c every healthEvery until it
// passes, exit 0 printing nothing, for as long as a start may take.
func waitHealthy(ctx context.Context, c *harness.Container) error {
	return harness.Poll(ctx, startPeriod, healthEvery, func(ctx context.Context) error {
		code, out, err := probeHealth(ctx, c)
		switch {
		case err != nil:
			return harness.NotYet(err)
		case code == 0 && out == "":
			return nil
		}
		return harness.NotYet(fmt.Errorf("the probe exits %d, printing %s", code, harness.Clip(out)))
	})
}

// engineState is what the engine records of a container's process and
// its restarts, which harness.Inspect does not read.
type engineState struct {
	StartedAt, FinishedAt time.Time
	RestartCount          int
}

// stateOf returns what e records of c now.
func stateOf(ctx context.Context, e harness.Engine, c *harness.Container) (engineState, error) {
	out, err := exec.CommandContext(ctx, e.Name(), "inspect", "--format", //nolint:gosec // G204: the engine and the container are the harness's own
		"{{json .State.StartedAt}} {{json .State.FinishedAt}} {{.RestartCount}}", c.ID).Output()
	if err != nil {
		return engineState{}, fmt.Errorf("%s inspect %s: %w", e.Name(), c, err)
	}
	f := strings.Fields(string(out))
	if len(f) != 3 {
		return engineState{}, fmt.Errorf("%s inspect %s printed %q", e.Name(), c, out)
	}
	var st engineState
	if jerr := errors.Join(json.Unmarshal([]byte(f[0]), &st.StartedAt), json.Unmarshal([]byte(f[1]), &st.FinishedAt)); jerr != nil {
		return engineState{}, fmt.Errorf("reading the state of %s: %w", c, jerr)
	}
	if st.RestartCount, err = strconv.Atoi(f[2]); err != nil {
		return engineState{}, fmt.Errorf("reading the restart count of %s: %w", c, err)
	}
	return st, nil
}

// stop stops c as a user does, with <engine> stop -t 10, and returns the
// container's exit status, and how long PID 1 took to exit: from just
// before the stop command to the time the engine records for PID 1's exit.
//
// That is not how long the stop command takes. After PID 1 has exited,
// the engine still unmounts the container's files and removes its
// network, and only then does the command return; with many containers
// starting and stopping at once, as in this suite, that is the engine's
// time, not the image's, so it does not count. stop logs how long the
// command took all the same.
//
// The stop's start is read from this host's clock and the exit from the
// engine's. The two are one when the engine runs on this host, and can
// drift apart when it runs in a VM. A recorded exit outside the stop
// command's own run, on this host's clock, cannot be true, so it fails,
// rather than give a wrong time.
func stop(tb testing.TB, e harness.Engine, c *harness.Container) (took time.Duration, code int) {
	tb.Helper()
	start := time.Now()
	out, err := exec.CommandContext(tb.Context(), e.Name(), "stop", "-t", "10", c.ID).CombinedOutput() //nolint:gosec // G204: the engine and the container are the harness's own
	command := time.Since(start)
	if err != nil {
		tb.Fatalf("%s stop %s: %v: %s", e.Name(), c, err, out)
	}
	code, err = c.WaitExit(tb.Context(), time.Second)
	if err != nil {
		tb.Fatal(err)
	}
	st, err := stateOf(tb.Context(), e, c)
	if err != nil {
		tb.Fatal(err)
	}
	if !st.FinishedAt.After(st.StartedAt) {
		tb.Fatalf("%s records no exit for %s after its start: started %s, finished %s", e.Name(), c, st.StartedAt, st.FinishedAt)
	}
	if err := exitWithin(e.Name(), start, command, st.FinishedAt); err != nil {
		tb.Fatal(err)
	}
	took = st.FinishedAt.Sub(start)
	tb.Logf("%s stop %s: PID 1 exited %s after the stop began, with status %d; the command took %s", e.Name(), c, took, code, command)
	return took, code
}

// exitWithin is nil when exited, the exit engine records, falls in the
// stop command's run, from start for command on this host's clock, as it
// must when the two clocks agree.
func exitWithin(engine string, start time.Time, command time.Duration, exited time.Time) error {
	if end := start.Add(command); exited.Before(start) || exited.After(end) {
		return fmt.Errorf("%s records PID 1's exit at %s, outside the stop command's run, from %s to %s on this host's clock: the engine's clock and this host's disagree, so the time to PID 1's exit cannot be read",
			engine, exited.UTC().Format(time.RFC3339Nano), start.UTC().Format(time.RFC3339Nano), end.UTC().Format(time.RFC3339Nano))
	}
	return nil
}

// startAgain starts c again after it stopped, as <engine> start does, in
// the same container with the same volume.
func startAgain(tb testing.TB, e harness.Engine, c *harness.Container) {
	tb.Helper()
	out, err := exec.CommandContext(tb.Context(), e.Name(), "start", c.ID).CombinedOutput() //nolint:gosec // G204: the engine and the container are the harness's own
	if err != nil {
		tb.Fatalf("%s start %s: %v: %s", e.Name(), c, err, out)
	}
}

// containerfileArg returns what the Containerfile sets name to: the value
// of its line `ARG <name>=<value>`, or the version of an apt package it
// pins, on an indented line `<name>=<version>`. It is what the image must
// report.
func containerfileArg(tb testing.TB, name string) string {
	tb.Helper()
	data, err := os.ReadFile("../../Containerfile")
	if err != nil {
		tb.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^(?:ARG |\s+)` + regexp.QuoteMeta(name) + `=(\S+)`).FindSubmatch(data)
	if m == nil {
		tb.Fatalf("the Containerfile has no ARG %s= line, nor a %s= pin", name, name)
	}
	return string(m[1])
}

// lines are text's lines that are not empty.
func lines(text string) []string {
	return slices.DeleteFunc(strings.Split(text, "\n"), func(s string) bool { return strings.TrimSpace(s) == "" })
}

// none is what a check shows for an empty list.
func none(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

// errString is err's message, and "" for none.
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// jsonOf is v as JSON.
func jsonOf(tb testing.TB, v any) string {
	tb.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		tb.Fatal(err)
	}
	return string(b)
}
