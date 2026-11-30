// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package upstream checks, at lint time, what the Containerfile assumes of
// the Seerr commit it pins: the Node its package.json admits, the pnpm its
// packageManager names, and the packages whose install scripts pnpm runs,
// which the build runs none of. Each file is read from GitHub at the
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
	// A top-level key of a YAML file.
	yamlKey = regexp.MustCompile(`(?m)^([A-Za-z][A-Za-z0-9_-]*):`)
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
// newly lets build would be installed with nothing built: pnpm 10 runs a
// dependency's install script only for the packages its
// onlyBuiltDependencies lists, so that list is what upstream needs built.
// A .pnpmfile.cjs holds hooks pnpm runs, which the build turns off with
// --ignore-pnpmfile; and a pnpm-workspace.yaml can hold the build lists
// too, and configDependencies, packages pnpm installs before anything
// else and can take hooks from. v3.5.2 has neither, so either one arriving fails, naming
// what it holds, so that the build and this test are read again.
func TestNoNewLifecycleNeeds(t *testing.T) {
	t.Parallel()

	if p := readPackageJSON(t); p.Pnpm == nil || p.Pnpm.OnlyBuiltDependencies == nil {
		t.Error("package.json has no pnpm.onlyBuiltDependencies: find where upstream now says which packages pnpm builds")
	} else {
		checkBuilt(t, slices.Sorted(slices.Values(*p.Pnpm.OnlyBuiltDependencies)))
	}

	for _, name := range pnpmfiles {
		if _, err := upstreamFile(t, name); !errors.Is(err, errNotFound) {
			t.Errorf("Seerr now has %s, whose hooks pnpm runs unless told not to: read it, check the build's --ignore-pnpmfile leaves nothing it needs undone, then let it through here", name)
		}
	}

	ws, err := upstreamFile(t, "pnpm-workspace.yaml")
	if errors.Is(err, errNotFound) {
		return
	}

	var keys []string
	for _, m := range yamlKey.FindAllStringSubmatch(ws, -1) {
		keys = append(keys, m[1])
	}

	t.Errorf("Seerr now has pnpm-workspace.yaml, with the keys %s: read each, above all configDependencies, packages pnpm installs before anything else and can take hooks from, and any build list, then let it through here", strings.Join(keys, ", "))
}

// checkBuilt fails on each name in got, upstream's onlyBuiltDependencies,
// that builtByUpstream lacks, and on each of builtByUpstream it lacks.
func checkBuilt(t *testing.T, got []string) {
	t.Helper()

	for _, name := range got {
		if !slices.Contains(builtByUpstream, name) {
			t.Errorf("package.json's pnpm.onlyBuiltDependencies adds %s, whose install script the build does not run: build it in the Containerfile as the native modules are, or say why it needs nothing, then add it here", name)
		}
	}

	for _, name := range builtByUpstream {
		if !slices.Contains(got, name) {
			t.Errorf("package.json's pnpm.onlyBuiltDependencies no longer names %s: check whether the build still needs to build it, then remove it here", name)
		}
	}
}
