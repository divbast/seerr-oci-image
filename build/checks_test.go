// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package build tests the scripts the Containerfile runs inside its build
// stages against fixture trees: check-committag.sh against trees shaped as
// next build leaves Seerr's, check-native.sh, check-links.sh and
// check-libvips-version.sh against trees shaped as the native stage leaves
// /app, and check-sharp-links.sh against stub readelf and nm answering with
// what GNU binutils printed for the sharp module built there. It sees every
// way each can fail fail.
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
	return run(t, "check-committag", os.Getenv("PATH"), args...)
}

// run runs ./<script>.sh with args, with path as its PATH and nothing else
// of the host's environment.
func run(t *testing.T, script, path string, args ...string) result {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "./"+script+".sh", args...) //nolint:gosec // G204: the script is one of this package's own
	cmd.Env = []string{"PATH=" + path}
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			t.Fatalf("%s.sh: %v", script, err)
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
	// A chunk grep cannot read fails, though another chunk matched. Root
	// reads a file of mode 0 all the same, so the case needs another user.
	t.Run("an unreadable chunk", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("root reads a file of mode 0, so no chunk can be made unreadable")
		}
		dir := app(t, committag(commit), chunk(commit), chunk(commit))
		write(t, filepath.Join(dir, ".next", "static", "chunks", "unread.js"), chunk(commit))
		if err := os.Chmod(filepath.Join(dir, ".next", "static", "chunks", "unread.js"), 0); err != nil {
			t.Fatal(err)
		}
		if r := checkCommittag(t, dir); r.code != 1 || !strings.Contains(r.stderr, "grep could not read every file in") {
			t.Errorf("an unreadable chunk: exit %d, stderr:\n%s", r.code, r.stderr)
		}
	})
	if r := checkCommittag(t); r.code != 2 {
		t.Errorf("no argument: exit %d, want 2", r.code)
	}
}

// The three modules the native stage builds, where it builds them, under
// the /app it leaves.
const (
	bcryptDir = "node_modules/.pnpm/bcrypt@6.0.0/node_modules/bcrypt"
	sqliteDir = "node_modules/.pnpm/sqlite3@6.0.1/node_modules/sqlite3"
	sharpDir  = "node_modules/.pnpm/sharp@0.35.5_@types+node@22.19.0/node_modules/sharp"
	bcryptMod = bcryptDir + "/build/Release/bcrypt_lib.node"
	sqliteMod = sqliteDir + "/build/Release/node_sqlite3.node"
	sharpMod  = sharpDir + "/src/build/Release/sharp-linux-arm64-0.35.5.node"
)

// link makes a symbolic link at path to target, making its directory.
func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// elf is how every ELF file starts: its magic, then a 64-bit,
// little-endian, version 1 header.
const elf = "\x7fELF\x02\x01\x01\x00"

// nativeApp writes a tree as the native stage leaves /app: the three
// modules built, each package's sources beside them, pnpm's links from
// node_modules and from Turbopack's .next/node_modules into the store,
// and returns its path.
func nativeApp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{
		bcryptDir + "/binding.gyp",
		sqliteDir + "/binding.gyp", sqliteDir + "/lib/sqlite3.js",
		sharpDir + "/src/binding.gyp", sharpDir + "/dist/sharp.cjs",
		"node_modules/.pnpm/@img+colour@1.1.0/node_modules/@img/colour/package.json",
		"node_modules/.pnpm/axios@1.21.0/node_modules/axios/package.json",
		"dist/index.js",
		"public/logo_full.png",
	} {
		write(t, under(dir, f), "")
	}
	for _, f := range []string{bcryptMod, sqliteMod, sharpMod} {
		write(t, under(dir, f), elf)
	}
	link(t, ".pnpm/bcrypt@6.0.0/node_modules/bcrypt", filepath.Join(dir, "node_modules", "bcrypt"))
	link(t, ".pnpm/sharp@0.35.5_@types+node@22.19.0/node_modules/sharp", filepath.Join(dir, "node_modules", "sharp"))
	link(t, "../../../@img+colour@1.1.0/node_modules/@img/colour", under(dir, sharpDir+"/../@img/colour"))
	link(t, "../../node_modules/.pnpm/axios@1.21.0/node_modules/axios", filepath.Join(dir, ".next", "node_modules", "axios-f53bf7abae01b0ef"))
	return dir
}

// TestCheckNativePasses checks the tree the native stage should leave
// passes, naming the three modules.
func TestCheckNativePasses(t *testing.T) {
	t.Parallel()
	r := run(t, "check-native", os.Getenv("PATH"), nativeApp(t))
	if r.code != 0 {
		t.Fatalf("exit %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	for _, mod := range []string{bcryptMod, sqliteMod, sharpMod} {
		if !strings.Contains(r.stdout, mod) {
			t.Errorf("stdout does not name %s:\n%s", mod, r.stdout)
		}
	}
}

// TestCheckNativeRefusesPrebuild checks a prebuilt module left in a
// prebuilds directory fails, listing both.
func TestCheckNativeRefusesPrebuild(t *testing.T) {
	t.Parallel()
	dir := nativeApp(t)
	write(t, filepath.Join(dir, bcryptDir, "prebuilds", "linux-x64", "x.node"), "")
	r := run(t, "check-native", os.Getenv("PATH"), dir)
	if r.code != 1 {
		t.Fatalf("exit %d, want 1; stdout:\n%s", r.code, r.stdout)
	}
	for _, want := range []string{
		"ERROR: a native module not built here: " + bcryptDir + "/prebuilds/linux-x64/x.node",
		"ERROR: a prebuilds directory: " + bcryptDir + "/prebuilds",
	} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr does not say %q:\n%s", want, r.stderr)
		}
	}
}

// TestCheckNativeFails checks each other thing the native stage must not
// leave fails, naming it. Each case writes data to the file at add, links link[1]
// to link[0], or deletes remove, each a path under the tree.
func TestCheckNativeFails(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		add, data, remove string
		link              [2]string
		want              string
	}{
		"an ELF executable": {
			add:  "node_modules/.pnpm/esbuild@0.25.0/node_modules/esbuild/bin/esbuild",
			data: elf,
			want: "an ELF file not built here: node_modules/.pnpm/esbuild@0.25.0/node_modules/esbuild/bin/esbuild",
		},
		"an ELF shared library": {
			add:  "node_modules/.pnpm/x@1.0.0/node_modules/x/lib/libx.so.1",
			data: elf,
			want: "an ELF file not built here: node_modules/.pnpm/x@1.0.0/node_modules/x/lib/libx.so.1",
		},
		"an ELF file outside node_modules": {
			add:  "public/tool",
			data: elf,
			want: "an ELF file not built here: public/tool",
		},
		"another package's module": {
			add:  "node_modules/.pnpm/x@1.0.0/node_modules/x/x.node",
			want: "a native module not built here: node_modules/.pnpm/x@1.0.0/node_modules/x/x.node",
		},
		"a second sharp module": {
			add:  sharpDir + "/src/build/Release/sharp-linux-x64-0.35.5.node",
			want: "2 sharp modules built",
		},
		"no sqlite3 module": {
			remove: sqliteMod,
			want:   "0 sqlite3 modules built",
		},
		"an @img package": {
			add:  "node_modules/.pnpm/@img+sharp-libvips-linux-arm64@1.3.4/node_modules/@img/sharp-libvips-linux-arm64/package.json",
			want: "a prebuilt sharp package: node_modules/.pnpm/@img+sharp-libvips-linux-arm64@1.3.4",
		},
		"a link to an @img package": {
			link: [2]string{
				"../../../@img+sharp-linux-arm64@0.35.5/node_modules/@img/sharp-linux-arm64",
				"node_modules/.pnpm/sharp@0.35.5_@types+node@22.19.0/node_modules/@img/sharp-linux-arm64",
			},
			want: "a prebuilt sharp package: node_modules/.pnpm/sharp@0.35.5_@types+node@22.19.0/node_modules/@img/sharp-linux-arm64",
		},
		"an object file": {
			add:  bcryptDir + "/build/Release/obj.target/bcrypt_lib/src/bcrypt.o",
			want: "left by the build: " + bcryptDir + "/build/Release/obj.target",
		},
		"node-gyp's output for node-addon-api": {
			add:  sharpDir + "/src/node-addon-api@8.5.0/node_modules/node-addon-api/nothing.o",
			want: "left by the build: " + sharpDir + "/src/node-addon-api@8.5.0",
		},
		"node-gyp's stamp for node-addon-api": {
			add:  bcryptDir + "/node-addon-api@8.5.0/node_modules/node-addon-api/node_addon_api_except.stamp",
			want: "left by the build: " + bcryptDir + "/node-addon-api@8.5.0",
		},
		"node-gyp's Makefile": {
			add:  sharpDir + "/src/build/Makefile",
			want: "left by the build: " + sharpDir + "/src/build/Makefile",
		},
		"sqlite3's bundled SQLite": {
			add:  sqliteDir + "/deps/sqlite-autoconf-3520000.tar.gz",
			want: "sqlite3's bundled SQLite is still there: " + sqliteDir + "/deps",
		},
		"another package's binding.gyp": {
			add:  "node_modules/.pnpm/y@2.0.0/node_modules/y/binding.gyp",
			want: "a package with native sources not built here: node_modules/.pnpm/y@2.0.0/node_modules/y/binding.gyp",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := nativeApp(t)
			if c.add != "" {
				write(t, under(dir, c.add), c.data)
			}
			if c.link[1] != "" {
				link(t, c.link[0], under(dir, c.link[1]))
			}
			if c.remove != "" {
				if err := os.Remove(under(dir, c.remove)); err != nil {
					t.Fatal(err)
				}
			}
			r := run(t, "check-native", os.Getenv("PATH"), dir)
			if r.code != 1 {
				t.Errorf("exit %d, want 1; stdout:\n%s", r.code, r.stdout)
			}
			if !strings.Contains(r.stderr, "ERROR: ") || !strings.Contains(r.stderr, c.want) {
				t.Errorf("stderr does not say %q:\n%s", c.want, r.stderr)
			}
		})
	}
	if r := run(t, "check-native", os.Getenv("PATH")); r.code != 2 {
		t.Errorf("no argument: exit %d, want 2", r.code)
	}
}

// under is the path rel, written with slashes, under dir.
func under(dir, rel string) string {
	return filepath.Join(dir, filepath.FromSlash(rel))
}

// TestCheckLinksPasses checks a tree whose links all resolve inside it
// passes.
func TestCheckLinksPasses(t *testing.T) {
	t.Parallel()
	r := run(t, "check-links", os.Getenv("PATH"), nativeApp(t))
	if r.code != 0 {
		t.Fatalf("exit %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	if !strings.Contains(r.stdout, "check-links: 4 links") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
}

// TestCheckLinksDangling checks a link that resolves to nothing, or to
// something outside the tree, fails, naming it, as a tree without a
// .next/node_modules does.
func TestCheckLinksDangling(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	for name, c := range map[string]struct {
		target, path, want string
	}{
		"dangling in node_modules": {
			"../../../@img+sharp-linux-arm64@0.35.5/node_modules/@img/sharp-linux-arm64",
			"node_modules/.pnpm/sharp@0.35.5_@types+node@22.19.0/node_modules/@img/sharp-linux-arm64",
			"resolves to nothing: node_modules/.pnpm/sharp@0.35.5_@types+node@22.19.0/node_modules/@img/sharp-linux-arm64",
		},
		"dangling in .next/node_modules": {
			"../../node_modules/.pnpm/typescript@5.4.5/node_modules/typescript",
			".next/node_modules/typescript-1a2b3c4d5e6f7a8b",
			"resolves to nothing: .next/node_modules/typescript-1a2b3c4d5e6f7a8b",
		},
		"absolute, outside": {
			outside,
			"node_modules/outside",
			"resolves outside",
		},
		"relative, outside": {
			"../../..",
			".next/node_modules/up",
			"resolves outside",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := nativeApp(t)
			link(t, c.target, under(dir, c.path))
			r := run(t, "check-links", os.Getenv("PATH"), dir)
			if r.code != 1 {
				t.Errorf("exit %d, want 1; stdout:\n%s", r.code, r.stdout)
			}
			if !strings.Contains(r.stderr, "ERROR: ") || !strings.Contains(r.stderr, c.want) {
				t.Errorf("stderr does not say %q:\n%s", c.want, r.stderr)
			}
		})
	}
	dir := nativeApp(t)
	if err := os.RemoveAll(filepath.Join(dir, ".next", "node_modules")); err != nil {
		t.Fatal(err)
	}
	if r := run(t, "check-links", os.Getenv("PATH"), dir); r.code != 1 || !strings.Contains(r.stderr, "is not a directory") {
		t.Errorf("no .next/node_modules: exit %d, stderr:\n%s", r.code, r.stderr)
	}
	if r := run(t, "check-links", os.Getenv("PATH")); r.code != 2 {
		t.Errorf("no argument: exit %d, want 2", r.code)
	}
}

// answers is what the stub readelf and nm in testdata/stubs answer for
// one library: readelf -d, nm -D --defined-only and nm -D
// --undefined-only. An empty one is an answer they do not have.
type answers struct {
	readelf, defined, undefined string
}

// standIn writes a stand-in for the library testdata/<name> holds the
// answers of, with edit applied to them, for the stubs: a file, called
// file, naming a directory of the answers. It returns its path.
func standIn(t *testing.T, name, file string, edit func(*answers)) string {
	t.Helper()
	read := func(answer string) string {
		data, err := os.ReadFile(filepath.Join("testdata", name, answer)) //nolint:gosec // G304: the test's own testdata
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(data)
	}
	a := answers{read("readelf-d.txt"), read("nm-D.txt"), read("nm-U.txt")}
	edit(&a)
	dir := t.TempDir()
	for answer, text := range map[string]string{"readelf-d.txt": a.readelf, "nm-D.txt": a.defined, "nm-U.txt": a.undefined} {
		if text != "" {
			write(t, filepath.Join(dir, answer), text)
		}
	}
	path := filepath.Join(t.TempDir(), file)
	write(t, path, dir)
	return path
}

// unchanged leaves a library's answers as recorded.
func unchanged(*answers) {}

// sharpModule is a stand-in for sharp's module as the native stage built
// it, with edit applied.
func sharpModule(t *testing.T, edit func(*answers)) string {
	t.Helper()
	return standIn(t, "sharp", "sharp-linux-arm64-0.35.5.node", edit)
}

// libvipsCpp is a stand-in for the carrier's libvips-cpp.so.42, with edit
// applied.
func libvipsCpp(t *testing.T, edit func(*answers)) string {
	t.Helper()
	return standIn(t, "libvips-cpp", "libvips-cpp.so.42", edit)
}

// checkSharpLinks runs ./check-sharp-links.sh with args, with the stubs
// in testdata/stubs found as readelf and nm before the host's own tools.
func checkSharpLinks(t *testing.T, args ...string) result {
	t.Helper()
	bin := t.TempDir()
	for _, tool := range []string{"readelf", "nm"} {
		stub, err := filepath.Abs(filepath.Join("testdata", "stubs", tool+".sh"))
		if err != nil {
			t.Fatal(err)
		}
		link(t, stub, filepath.Join(bin, tool))
	}
	return run(t, "check-sharp-links", bin+string(os.PathListSeparator)+os.Getenv("PATH"), args...)
}

// needed is a NEEDED line as GNU readelf -d prints it.
func needed(lib string) string {
	return " 0x0000000000000001 (NEEDED)             Shared library: [" + lib + "]\n"
}

// TestCheckSharpLinksPasses checks the module as the native stage built
// it, beside the carrier's libvips-cpp.so.42, passes.
func TestCheckSharpLinksPasses(t *testing.T) {
	t.Parallel()
	r := checkSharpLinks(t, sharpModule(t, unchanged), libvipsCpp(t, unchanged))
	if r.code != 0 {
		t.Fatalf("exit %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	for _, want := range []string{
		"libvips-cpp.so.42 libvips.so.42 libstdc++.so.6 libgcc_s.so.1 libc.so.6",
		"takes 7 GLib functions from outside itself",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout does not say %q:\n%s", want, r.stdout)
		}
	}
}

// TestCheckSharpLinks checks a module that would bring a GLib of its own,
// by linking one, by defining GLib's functions itself, or by holding one
// hidden so it takes none from outside, fails, as one that would not find
// the carrier's libvips does, and as a libvips-cpp.so.42 that defines
// GLib's functions does.
func TestCheckSharpLinks(t *testing.T) {
	t.Parallel()
	libvips := needed("libvips.so.42")
	for name, c := range map[string]struct {
		module, cpp func(*answers)
		want        string
	}{
		"needs libglib-2.0.so.0": {
			module: func(a *answers) {
				a.readelf = strings.Replace(a.readelf, libvips, libvips+needed("libglib-2.0.so.0"), 1)
			},
			want: "needs libglib-2.0.so.0",
		},
		"defines g_type_register_static": {
			module: func(a *answers) { a.defined += "00000000000a1b20 T g_type_register_static\n" },
			want:   "defines GLib's g_type_register_static",
		},
		"defines another GLib function": {
			module: func(a *answers) { a.defined += "00000000000a1c40 T g_object_unref\n" },
			want:   "defines GLib's g_object_unref",
		},
		"takes no GLib function from outside": {
			module: func(a *answers) {
				var kept []string
				for line := range strings.Lines(a.undefined) {
					if !strings.Contains(line, " U g_") {
						kept = append(kept, line)
					}
				}
				a.undefined = strings.Join(kept, "")
			},
			want: "takes no GLib function from outside itself",
		},
		"libvips-cpp defines g_type_register_static": {
			cpp:  func(a *answers) { a.defined += "0000000000051d00 T g_type_register_static\n" },
			want: "libvips-cpp.so.42 defines GLib's g_type_register_static",
		},
		"does not need libvips.so.42": {
			module: func(a *answers) { a.readelf = strings.Replace(a.readelf, libvips, "", 1) },
			want:   "does not need libvips.so.42",
		},
		"another runpath": {
			module: func(a *answers) {
				a.readelf = strings.Replace(a.readelf, "[/usr/local/lib/libvips]", "[/opt/libvips/lib]", 1)
			},
			want: `its RUNPATH is "/opt/libvips/lib"`,
		},
		"an RPATH": {
			module: func(a *answers) {
				a.readelf = strings.Replace(a.readelf, "(RUNPATH)            Library runpath", "(RPATH)              Library rpath", 1)
			},
			want: "has an RPATH",
		},
		"module not ELF": {
			module: func(a *answers) { *a = answers{} },
			want:   "readelf cannot read",
		},
		"libvips-cpp not ELF": {
			cpp:  func(a *answers) { *a = answers{} },
			want: "nm cannot read",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			module, cpp := c.module, c.cpp
			if module == nil {
				module = unchanged
			}
			if cpp == nil {
				cpp = unchanged
			}
			r := checkSharpLinks(t, sharpModule(t, module), libvipsCpp(t, cpp))
			if r.code != 1 {
				t.Errorf("exit %d, want 1; stdout:\n%s", r.code, r.stdout)
			}
			if !strings.Contains(r.stderr, "ERROR: ") || !strings.Contains(r.stderr, c.want) {
				t.Errorf("stderr does not say %q:\n%s", c.want, r.stderr)
			}
		})
	}
	if r := checkSharpLinks(t, sharpModule(t, unchanged)); r.code != 2 {
		t.Errorf("one argument: exit %d, want 2", r.code)
	}
}

// libvipsVersion runs ./check-libvips-version.sh on a sharp package.json
// whose config.libvips is config and a vips.pc whose Version is version,
// with nothing written for an empty one.
func libvipsVersion(t *testing.T, config, version string) result {
	t.Helper()
	dir := t.TempDir()
	pkg := `{
  "name": "sharp",
  "version": "0.35.5",
  "keywords": [
    "libvips",
    "vips"
  ],
  "config": {
` + config + `
  }
}
`
	write(t, filepath.Join(dir, "package.json"), pkg)
	pc := "prefix=${pcfiledir}/../..\n\nName: vips\nDescription: Image processing library\n"
	if version != "" {
		pc += "Version: " + version + "\n"
	}
	write(t, filepath.Join(dir, "vips.pc"), pc+"Libs: -L${libdir} -lvips\n")
	return run(t, "check-libvips-version", os.Getenv("PATH"), filepath.Join(dir, "package.json"), filepath.Join(dir, "vips.pc"))
}

// TestCheckLibvipsVersion checks a carrier at or above sharp's minimum
// passes, and one below it, compared by number, fails, saying which to
// move first, as a minimum or a Version it cannot read does.
func TestCheckLibvipsVersion(t *testing.T) {
	t.Parallel()
	const minimum = `    "libvips": ">=8.18.7"`
	for _, version := range []string{"8.18.7", "8.18.8", "8.19.0", "9.0.0"} {
		if r := libvipsVersion(t, minimum, version); r.code != 0 {
			t.Errorf("libvips %s: exit %d, want 0; stderr:\n%s", version, r.code, r.stderr)
		}
	}
	for _, c := range []struct {
		config, version, want string
	}{
		{minimum, "8.18.6", "sharp 0.35.5 needs libvips 8.18.7; move native-tools' libvips:seerr first"},
		{minimum, "8.9.99", "sharp 0.35.5 needs libvips 8.18.7; move native-tools' libvips:seerr first"},
		{minimum, "7.99.99", "sharp 0.35.5 needs libvips 8.18.7; move native-tools' libvips:seerr first"},
		{`    "libvips": "^8.18.7"`, "8.18.7", `config.libvips is not ">=X.Y.Z"`},
		{`    "other": ">=8.18.7"`, "8.18.7", `config.libvips is not ">=X.Y.Z"`},
		{minimum, "", "has no Version: X.Y.Z"},
		{minimum, "8.18", "has no Version: X.Y.Z"},
	} {
		r := libvipsVersion(t, c.config, c.version)
		if r.code != 1 || !strings.Contains(r.stderr, "ERROR: ") || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%s against %q: exit %d, want 1 saying %q; stderr:\n%s", c.config, c.version, r.code, c.want, r.stderr)
		}
	}
	if r := run(t, "check-libvips-version", os.Getenv("PATH")); r.code != 2 {
		t.Errorf("no argument: exit %d, want 2", r.code)
	}
}
