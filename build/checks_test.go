// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package build tests the script the Containerfile runs inside its build
// stage, check-committag.sh, against fixture trees shaped as next build
// leaves Seerr's, and sees every way it can fail fail.
package build

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	commit = "18a90b4ed962cc56abc9087e305da5c18a3c7275"
	other  = "564bfb08b54caa374bddaf820abfd226e5e69151"
)

// result is how the script ended.
type result struct {
	code           int
	stdout, stderr string
}

// checkCommittag runs ./check-committag.sh with args, with the host's PATH
// alone of its environment.
func checkCommittag(t *testing.T, args ...string) result {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "./check-committag.sh", args...) //nolint:gosec // G204: the script is this package's own
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			t.Fatalf("check-committag.sh: %v", err)
		}
	}
	return result{code: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String()}
}

// write writes data to the file at path, making its directory.
func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// chunk is a minified bundle as Next 16 writes Seerr's StatusChecker,
// with tag baked in.
func chunk(tag string) string {
	return `onOk:()=>{d(!0),"` + tag + `"!==a.commitTag&&location.reload()}` +
		`,show:!l&&(s(x.l.ADMIN)&&a.restartRequired||"` + tag + `"!==a.commitTag),children:s(x.`
}

// app writes a tree as the build stage leaves /app: committag.json, and a
// client and a server chunk with the tags given, and returns its path.
func app(t *testing.T, committag, client, server string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "committag.json"), committag)
	write(t, filepath.Join(dir, ".next", "static", "chunks", "2nd35z5vvqiyu.js"), client)
	write(t, filepath.Join(dir, ".next", "static", "css", "a.css"), "body{}")
	write(t, filepath.Join(dir, ".next", "server", "chunks", "ssr", "[root-of-the-server]__1g169vh2s1oc2._.js"), server)
	return dir
}

// committag is committag.json as the build stage writes it.
func committag(tag string) string {
	return `{"commitTag": "` + tag + `"}` + "\n"
}

// TestCommittagMatches checks the bundles of a build with the commit,
// in either order of the comparison, pass, beside Seerr's own comparison
// with 'local', which SettingsAbout makes.
func TestCommittagMatches(t *testing.T) {
	t.Parallel()
	for name, client := range map[string]string{
		"literal first":  chunk(commit),
		"property first": `e.commitTag!=="` + commit + `"&&location.reload()`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			about := `e.currentSettings.versionCheck?u&&"local"!==u.commitTag?u.updateAvailable?(`
			r := checkCommittag(t, app(t, committag(commit), client+about, chunk(commit)+about))
			if r.code != 0 {
				t.Fatalf("exit %d, want 0; stderr:\n%s", r.code, r.stderr)
			}
			if !strings.Contains(r.stdout, "check-committag: "+commit) {
				t.Errorf("stdout:\n%s", r.stdout)
			}
		})
	}
}

// TestCommittagFails checks each way the bundles and committag.json can
// disagree, or the tag go missing, fails with its own ERROR line.
func TestCommittagFails(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		committag, client, server, want string
	}{
		"another commit in the client": {committag(commit), chunk(other), chunk(commit), `.next/static has the commit tag "` + other + `"`},
		"another commit in the server": {committag(commit), chunk(commit), chunk(other), `.next/server has the commit tag "` + other + `"`},
		"local, Next's default":        {committag(commit), chunk("local"), chunk("local"), `has the commit tag "local"`},
		"one of two differs":           {committag(commit), chunk(commit) + chunk(other), chunk(commit), `has the commit tag "` + other + `"`},
		"no tag in the client":         {committag(commit), "console.log(1)", chunk(commit), "no commit tag in"},
		"no tag in the server":         {committag(commit), chunk(commit), "module.exports={}", "no commit tag in"},
		"committag.json says local":    {committag("local"), chunk(commit), chunk(commit), "is not {"},
		"committag.json other shape":   {`{"commitTag":"` + commit + `"}`, chunk(commit), chunk(commit), "is not {"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := checkCommittag(t, app(t, c.committag, c.client, c.server))
			if r.code != 1 {
				t.Errorf("exit %d, want 1; stdout:\n%s", r.code, r.stdout)
			}
			if !strings.HasPrefix(r.stderr, "ERROR: ") || !strings.Contains(r.stderr, c.want) {
				t.Errorf("stderr does not say %q:\n%s", c.want, r.stderr)
			}
		})
	}
}

// TestCommittagMissingFiles checks a tree with no committag.json or no
// bundles fails, and a wrong command line is exit 2.
func TestCommittagMissingFiles(t *testing.T) {
	t.Parallel()
	dir := app(t, committag(commit), chunk(commit), chunk(commit))
	if err := os.Remove(filepath.Join(dir, "committag.json")); err != nil {
		t.Fatal(err)
	}
	if r := checkCommittag(t, dir); r.code != 1 || !strings.Contains(r.stderr, "committag.json does not exist") {
		t.Errorf("no committag.json: exit %d, stderr:\n%s", r.code, r.stderr)
	}
	dir = app(t, committag(commit), chunk(commit), chunk(commit))
	if err := os.RemoveAll(filepath.Join(dir, ".next", "server")); err != nil {
		t.Fatal(err)
	}
	if r := checkCommittag(t, dir); r.code != 1 || !strings.Contains(r.stderr, "is not a directory") {
		t.Errorf("no .next/server: exit %d, stderr:\n%s", r.code, r.stderr)
	}
	// A chunk grep cannot read fails, though another chunk matched.
	dir = app(t, committag(commit), chunk(commit), chunk(commit))
	write(t, filepath.Join(dir, ".next", "static", "chunks", "unread.js"), chunk(commit))
	if err := os.Chmod(filepath.Join(dir, ".next", "static", "chunks", "unread.js"), 0); err != nil {
		t.Fatal(err)
	}
	if r := checkCommittag(t, dir); r.code != 1 || !strings.Contains(r.stderr, "grep could not read every file in") {
		t.Errorf("an unreadable chunk: exit %d, stderr:\n%s", r.code, r.stderr)
	}
	if r := checkCommittag(t); r.code != 2 {
		t.Errorf("no argument: exit %d, want 2", r.code)
	}
}
