// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package upstream checks, at lint time, what the Containerfile assumes of
// the Seerr commit it pins: the Node its package.json admits, the pnpm its
// packageManager names, the packages whose install scripts pnpm runs,
// which the build runs none of, and the paths upstream's .dockerignore
// keeps out of its image, which the native stage drops. Each file is read from GitHub at the
// pinned commit, which a commit hash fixes, so a bump of SEERR_COMMIT
// changes the Containerfile, and the next lint run reads the new commit's
// files.
package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// containerfile is the Containerfile, from this package's directory.
const containerfile = "../../Containerfile"

// fetchWithin bounds one file's download, retries included.
const fetchWithin = 2 * time.Minute

// builtByUpstream is every package pnpm.onlyBuiltDependencies lets run an
// install script at v3.5.2: those the build either builds from source
// itself (bcrypt, sharp, sqlite3) or needs nothing of (@swc/core, whose
// script only checks its binding, and cypress, whose binary the build
// never fetches).
var builtByUpstream = []string{"@swc/core", "bcrypt", "cypress", "sharp", "sqlite3"}

var (
	commitARG  = regexp.MustCompile(`(?m)^ARG SEERR_COMMIT=([0-9a-f]{40})$`)
	pnpmARG    = regexp.MustCompile(`(?m)^ARG PNPM_VERSION=(\S+)$`)
	nodeFROM   = regexp.MustCompile(`(?m)^FROM dhi\.io/node:(\d+\.\d+\.\d+)-debian13-dev@sha256:[0-9a-f]{64} AS toolchain$`)
	semverRe   = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)
	comparator = regexp.MustCompile(`^(\^|>=)?v?(\d+)\.(\d+)\.(\d+)$`)
	// The forms cmd/divbast-pins reads, and no other: a release, and
	// corepack's sha512 of it.
	pnpmPM = regexp.MustCompile(`^pnpm@(\d+\.\d+\.\d+)(?:\+sha512\.([0-9a-f]{128}))?$`)
)

// pnpmfiles are the hook files pnpm loads from a project's root.
var pnpmfiles = []string{".pnpmfile.cjs", ".pnpmfile.mjs"}

// errNotFound is a 404 from GitHub: the file is not at that commit.
var errNotFound = errors.New("not found")

// read returns the Containerfile's text.
func read(t *testing.T) string {
	t.Helper()

	b, err := os.ReadFile(containerfile)
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

// capture returns the one group re matches in text, which source names,
// or fails the test.
func capture(t *testing.T, re *regexp.Regexp, source, text, what string) string {
	t.Helper()

	m := re.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("%s has no %s matching %s", source, what, re)
	}

	return m[1]
}

// packageJSON is what the tests read of Seerr's package.json.
type packageJSON struct {
	PackageManager string            `json:"packageManager"`
	Engines        map[string]string `json:"engines"`
	Pnpm           *struct {
		OnlyBuiltDependencies *[]string `json:"onlyBuiltDependencies"`
	} `json:"pnpm"`
}

// readPackageJSON returns Seerr's package.json at the pinned commit.
func readPackageJSON(t *testing.T) packageJSON {
	t.Helper()

	body, err := upstreamFile(t, "package.json")
	if err != nil {
		t.Fatal(err)
	}

	var p packageJSON
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("package.json: %v", err)
	}

	return p
}

// upstreamFile returns path as Seerr has it at the commit the Containerfile
// pins, from GitHub's raw file service, with three tries, or errNotFound
// when the commit has no such file.
func upstreamFile(t *testing.T, path string) (string, error) {
	t.Helper()

	commit := capture(t, commitARG, "the Containerfile", read(t), "ARG SEERR_COMMIT")
	url := "https://raw.githubusercontent.com/seerr-team/seerr/" + commit + "/" + path

	ctx, cancel := context.WithTimeout(t.Context(), fetchWithin)
	defer cancel()

	var last error

	for try := range 3 {
		if try > 0 {
			select {
			case <-ctx.Done():
				t.Fatalf("%s: %v", url, ctx.Err())
			case <-time.After(time.Duration(try) * 5 * time.Second):
			}
		}

		body, err := get(ctx, url)
		if err == nil || errors.Is(err, errNotFound) {
			return body, err
		}

		last = err
	}

	t.Fatalf("%s: %v", url, last)

	return "", nil
}

// get downloads url, and fails on any status but 200.
func get(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return "", err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return "", errNotFound
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %s", resp.Status)
	}

	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}

	return string(b), nil
}

// version is a release's three numbers.
type version [3]int

// parseVersion reads the numbers m holds from index 1 on.
func parseVersion(t *testing.T, m []string) version {
	t.Helper()

	var v version

	for i := range v {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			t.Fatal(err)
		}

		v[i] = n
	}

	return v
}

// less reports whether a sorts before b.
func (a version) less(b version) bool {
	return slices.Compare(a[:], b[:]) < 0
}

// admits reports whether the npm range r, a list of ^X.Y.Z, >=X.Y.Z or
// X.Y.Z alternatives joined by ||, takes v. Any other form fails the test,
// so a range it cannot read is never taken for one that admits v.
func admits(t *testing.T, r string, v version) bool {
	t.Helper()

	for alt := range strings.SplitSeq(r, "||") {
		alt = strings.TrimSpace(alt)

		m := comparator.FindStringSubmatch(alt)
		if m == nil {
			t.Fatalf("engines.node %q: cannot read %q; this test reads ^X.Y.Z, >=X.Y.Z and X.Y.Z, joined by ||", r, alt)
		}

		floor := parseVersion(t, m[1:])

		switch m[1] {
		case "^":
			if v[0] == floor[0] && !v.less(floor) {
				return true
			}
		case ">=":
			if !v.less(floor) {
				return true
			}
		default:
			if v == floor {
				return true
			}
		}
	}

	return false
}

// TestNodeMajorInEngines checks the toolchain's Node, whose major the
// runtime shares, is a release package.json's engines.node admits: Seerr's
// .npmrc sets engine-strict, so pnpm refuses to install on any other.
func TestNodeMajorInEngines(t *testing.T) {
	t.Parallel()

	image := capture(t, nodeFROM, "the Containerfile", read(t), "toolchain stage on dhi.io/node, pinned by digest")
	v := parseVersion(t, semverRe.FindStringSubmatch(image))

	r, ok := readPackageJSON(t).Engines["node"]
	if !ok {
		t.Fatal("package.json has no engines.node")
	}

	if !admits(t, r, v) {
		t.Errorf("the toolchain runs Node %s, major %d; package.json's engines.node is %q", image, v[0], r)
	}
}

// TestPnpmPinMatchesPackageManager checks the pnpm the build runs is the
// one package.json names in packageManager, which Seerr's own builds use.
func TestPnpmPinMatchesPackageManager(t *testing.T) {
	t.Parallel()

	pinned := capture(t, pnpmARG, "the Containerfile", read(t), "ARG PNPM_VERSION")
	pm := readPackageJSON(t).PackageManager
	want := capture(t, pnpmPM, "package.json", pm, "packageManager of the form pnpm@X.Y.Z or pnpm@X.Y.Z+sha512.<hex>")

	if pinned != want {
		t.Errorf("the Containerfile pins pnpm %s; package.json's packageManager is %q: run go run ./cmd/divbast-pins", pinned, pm)
	}
}

// TestNoNewLifecycleNeeds checks the packages whose install scripts pnpm
// would run are still the five the build knows, and that Seerr has no
// file that makes pnpm run code of its own. The build installs with
// --ignore-scripts and builds what it needs itself, so a package upstream
// newly lets build would be installed with nothing built: pnpm runs a
// dependency's install script only for the packages its build list
// allows, so that list is what upstream needs built. pnpm 10 reads it from
// package.json's pnpm.onlyBuiltDependencies, as v3.5.2 has it, and pnpm 11
// from pnpm-workspace.yaml's allowBuilds, as Seerr's pnpm 11 branch has
// it; pnpmProblems reads both, and the rest of pnpm-workspace.yaml. A
// .pnpmfile.cjs holds hooks pnpm runs, which the build turns off with
// --ignore-pnpmfile: one arriving fails, so that it is read first.
func TestNoNewLifecycleNeeds(t *testing.T) {
	t.Parallel()

	var pkg *[]string
	if p := readPackageJSON(t); p.Pnpm != nil {
		pkg = p.Pnpm.OnlyBuiltDependencies
	}

	for _, name := range pnpmfiles {
		if _, err := upstreamFile(t, name); !errors.Is(err, errNotFound) {
			t.Errorf("Seerr now has %s, whose hooks pnpm runs unless told not to: read it, check the build's --ignore-pnpmfile leaves nothing it needs undone, then let it through here", name)
		}
	}

	var workspace *string
	if ws, err := upstreamFile(t, "pnpm-workspace.yaml"); err == nil {
		workspace = &ws
	}

	for _, p := range pnpmProblems(pkg, workspace) {
		t.Error(p)
	}
}
