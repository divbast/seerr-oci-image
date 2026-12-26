// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/divbast/seerr-oci-image/internal/seerrsrc"
)

const (
	commit = "18a90b4ed962cc56abc9087e305da5c18a3c7275"
	// pnpm 10.24.0's dist.integrity on the npm registry, and its hex.
	integrity = "sha512-Af+K5xtEGZA7ZcYPstydNM+LtuBtA73hEu8496NNaQTEJLpmvqXNzxKJAjC/OflYBHMUDtnJRv7zKLblI4o0Wg=="
	sum       = "01ff8ae71b4419903b65c60fb2dc9d34cf8bb6e06d03bde112ef38f7a34d6904c424ba66bea5cdcf12890230bf39f9580473140ed9c946fef328b6e5238a345a"
)

// containerfile is a Containerfile with the lines the command reads, its
// pnpm pair set to version and hash.
func containerfile(version, hash string) string {
	return "# a comment\nARG SEERR_VERSION=3.5.2\nARG SEERR_COMMIT=" + commit + "\n" +
		"ARG PNPM_VERSION=" + version + "\nARG PNPM_SHA512=" + hash + "\nFROM scratch\n"
}

// stub serves packageJSON as Seerr's package.json at the commit, and
// registry answers for pnpm 10.24.0 with integ as its dist.integrity, and
// 404 to anything else.
func stub(t *testing.T, packageJSON, integ string) sources {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /seerr/"+commit+"/package.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(packageJSON))
	})
	mux.HandleFunc("GET /registry/pnpm/10.24.0", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"name":"pnpm","version":"10.24.0","dist":{"integrity":"` + integ +
			`","tarball":"https://registry.npmjs.org/pnpm/-/pnpm-10.24.0.tgz"}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return sources{seerr: seerrsrc.Repository{Raw: srv.URL + "/seerr"}, registry: srv.URL + "/registry"}
}

// fixture returns testdata/seerr-package.json, Seerr's package.json at
// v3.5.2 in brief. It is not named package.json, which Renovate's npm
// manager reads wherever it is: it would propose moving the test's pnpm on
// its own, a pull request for pnpm alone, which this repository never has.
func fixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "seerr-package.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// repo writes a Containerfile with text into a new directory, and
// returns the directory.
func repo(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Containerfile"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// runIn runs the command in dir with args, and returns its exit code,
// output, and the Containerfile afterwards.
func runIn(t *testing.T, src sources, dir string, args ...string) (code int, stdout, stderr, after string) {
	t.Helper()
	var out, errs strings.Builder
	code = run(t.Context(), append([]string{"-C", dir}, args...), src, &out, &errs)
	b, err := os.ReadFile(filepath.Join(dir, "Containerfile")) //nolint:gosec // G304: the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	return code, out.String(), errs.String(), string(b)
}

// TestWritesPnpmPin checks a stale pair is replaced by the version
// package.json names and the registry's sha512 of it, and nothing else in
// the Containerfile changes.
func TestWritesPnpmPin(t *testing.T) {
	t.Parallel()
	src := stub(t, fixture(t), integrity)
	dir := repo(t, containerfile("10.23.0", "00"))
	code, _, stderr, after := runIn(t, src, dir)
	if code != 0 {
		t.Fatalf("exit %d, want 0; stderr:\n%s", code, stderr)
	}
	if want := containerfile("10.24.0", sum); after != want {
		t.Errorf("the Containerfile is\n%s\nwant\n%s", after, want)
	}
	// Run again: nothing left to change, and -check agrees.
	if code, _, stderr, _ = runIn(t, src, dir, "-check"); code != 0 {
		t.Errorf("-check after writing: exit %d, want 0; stderr:\n%s", code, stderr)
	}
}

// TestCheckFailsOnMismatch checks -check exits 1 on a stale pair, names
// both pairs, and writes nothing.
func TestCheckFailsOnMismatch(t *testing.T) {
	t.Parallel()
	src := stub(t, fixture(t), integrity)
	for name, text := range map[string]string{
		"version": containerfile("10.23.0", sum),
		"hash":    containerfile("10.24.0", strings.Repeat("0", 128)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := repo(t, text)
			code, stdout, _, after := runIn(t, src, dir, "-check")
			if code != 1 {
				t.Errorf("exit %d, want 1", code)
			}
			if after != text {
				t.Errorf("-check wrote the Containerfile:\n%s", after)
			}
			if !strings.Contains(stdout, "+ARG PNPM_SHA512="+sum) || !strings.Contains(stdout, "+ARG PNPM_VERSION=10.24.0") {
				t.Errorf("stdout does not show the pair it wants:\n%s", stdout)
			}
		})
	}
}

// TestRefuses checks each input the pin cannot be made from fails, exit 1,
// with the Containerfile left as it was.
func TestRefuses(t *testing.T) {
	t.Parallel()
	good := containerfile("10.23.0", "00")
	for name, c := range map[string]struct {
		packageJSON, integrity, containerfile, want string
	}{
		"no commit": {fixture(t), integrity, strings.Replace(good, "ARG SEERR_COMMIT", "ARG OTHER", 1), "no line matching"},
		"pair apart": {
			fixture(t), integrity,
			strings.Replace(good, "\nARG PNPM_SHA512", "\n# between\nARG PNPM_SHA512", 1), "0 pairs",
		},
		"not pnpm":            {`{"packageManager":"yarn@4.0.0"}`, integrity, good, "not of the form pnpm@X.Y.Z"},
		"sha256 hash":         {`{"packageManager":"pnpm@10.24.0+sha256.` + strings.Repeat("a", 64) + `"}`, integrity, good, "not of the form pnpm@X.Y.Z"},
		"no release":          {`{"packageManager":"pnpm@10.99.0"}`, integrity, good, "404"},
		"sha1 integrity":      {fixture(t), "sha1-AAAAAAAAAAAAAAAAAAAAAAAAAAA=", good, "not one sha512"},
		"no engines.node":     {`{"packageManager":"pnpm@10.24.0"}`, integrity, good, "no engines.node"},
		"engines.node unread": {`{"packageManager":"pnpm@10.24.0","engines":{"node":"~22.19.0"}}`, integrity, good, "cannot read"},
		"corepack hash differs": {
			`{"packageManager":"pnpm@10.24.0+sha512.` + strings.Repeat("a", 128) + `"}`,
			integrity, good, "hashes pnpm 10.24.0 as",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := repo(t, c.containerfile)
			code, _, stderr, after := runIn(t, stub(t, c.packageJSON, c.integrity), dir)
			if code != 1 {
				t.Errorf("exit %d, want 1", code)
			}
			if !strings.Contains(stderr, c.want) {
				t.Errorf("stderr does not say %q:\n%s", c.want, stderr)
			}
			if after != c.containerfile {
				t.Errorf("the Containerfile changed:\n%s", after)
			}
			if _, err := os.Stat(filepath.Join(dir, boundsFile)); err == nil {
				t.Errorf("%s was written", boundsFile)
			}
		})
	}
}

// TestCorepackHashMatches checks a packageManager with the registry's own
// sha512 appended, as corepack writes it, gives the same pin.
func TestCorepackHashMatches(t *testing.T) {
	t.Parallel()
	src := stub(t, `{"packageManager":"pnpm@10.24.0+sha512.`+sum+`","engines":{"node":"^22.19.0"}}`, integrity)
	dir := repo(t, containerfile("10.23.0", "00"))
	if code, _, stderr, after := runIn(t, src, dir); code != 0 || after != containerfile("10.24.0", sum) {
		t.Errorf("exit %d, Containerfile:\n%s\nstderr:\n%s", code, after, stderr)
	}
}

// TestUsage checks a stray argument is exit 2.
func TestUsage(t *testing.T) {
	t.Parallel()
	var out, errs strings.Builder
	if code := run(t.Context(), []string{"extra"}, sources{}, &out, &errs); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
}

// nodeRule reads the bounds file in dir, which must hold one rule, and
// returns it.
func nodeRule(t *testing.T, dir string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, boundsFile)) //nolint:gosec // G304: the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	var preset struct {
		Schema       string           `json:"$schema"`
		PackageRules []map[string]any `json:"packageRules"`
	}
	if err := json.Unmarshal(b, &preset); err != nil {
		t.Fatalf("%s: %v\n%s", boundsFile, err, b)
	}
	if preset.Schema != "https://docs.renovatebot.com/renovate-schema.json" || len(preset.PackageRules) != 1 {
		t.Fatalf("%s is not a preset of one rule:\n%s", boundsFile, b)
	}
	return preset.PackageRules[0]
}

// TestWritesNodeBounds checks the bounds file holds DHI's Node images to
// the even majors engines.node admits, and that
// -check then finds nothing stale.
func TestWritesNodeBounds(t *testing.T) {
	t.Parallel()
	for engines, want := range map[string]string{
		"^22.19.0":             `/^22\./`,
		"^22.19.0 || ^24.22.1": `/^(22|24)\./`,
	} {
		t.Run(engines, func(t *testing.T) {
			t.Parallel()
			src := stub(t, `{"packageManager":"pnpm@10.24.0","engines":{"node":"`+engines+`"}}`, integrity)
			dir := repo(t, containerfile("10.24.0", sum))
			if code, _, stderr, _ := runIn(t, src, dir); code != 0 {
				t.Fatalf("exit %d, want 0; stderr:\n%s", code, stderr)
			}
			rule := nodeRule(t, dir)
			if got := rule["allowedVersions"]; got != want {
				t.Errorf("allowedVersions %v, want %s", got, want)
			}
			names, _ := json.Marshal(rule["matchPackageNames"])
			if string(names) != `["dhi.io/node"]` {
				t.Errorf("matchPackageNames %s", names)
			}
			if d, _ := rule["description"].(string); !strings.Contains(d, engines) {
				t.Errorf("the description does not name engines.node %q: %q", engines, d)
			}
			if code, stdout, stderr, _ := runIn(t, src, dir, "-check"); code != 0 {
				t.Errorf("-check after writing: exit %d, want 0; stdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
		})
	}
}

// TestCheckFailsOnStaleBounds checks -check exits 1 when the bounds file
// is missing or holds another bound, while the Containerfile is current,
// and writes nothing.
func TestCheckFailsOnStaleBounds(t *testing.T) {
	t.Parallel()
	src := stub(t, `{"packageManager":"pnpm@10.24.0","engines":{"node":"^22.19.0 || ^24.22.1"}}`, integrity)
	written := repo(t, containerfile("10.24.0", sum))
	if code, _, stderr, _ := runIn(t, src, written); code != 0 {
		t.Fatalf("exit %d; stderr:\n%s", code, stderr)
	}
	current, err := os.ReadFile(filepath.Join(written, boundsFile)) //nolint:gosec // G304: the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	stale := strings.Replace(string(current), `/^(22|24)\\./`, `/^22\\./`, 1)
	if stale == string(current) {
		t.Fatalf("the bound to replace is not in:\n%s", current)
	}
	for name, text := range map[string]*string{"missing": nil, "another bound": &stale} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := repo(t, containerfile("10.24.0", sum))
			path := filepath.Join(dir, boundsFile)
			if text != nil {
				if err := os.WriteFile(path, []byte(*text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			code, stdout, _, after := runIn(t, src, dir, "-check")
			if code != 1 {
				t.Errorf("exit %d, want 1", code)
			}
			if !strings.Contains(stdout, boundsFile+" is stale") || !strings.Contains(stdout, `/^(22|24)\\./`) {
				t.Errorf("stdout does not show the bound it wants:\n%s", stdout)
			}
			if after != containerfile("10.24.0", sum) {
				t.Errorf("the Containerfile changed:\n%s", after)
			}
			b, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary directory
			switch {
			case text == nil && err == nil:
				t.Errorf("-check wrote %s", boundsFile)
			case text != nil && string(b) != *text:
				t.Errorf("-check rewrote %s:\n%s", boundsFile, b)
			}
		})
	}
}
