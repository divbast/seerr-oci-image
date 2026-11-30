// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The loader's listing for each of the three modules, as it printed it in
// the image's tree, by the module's path under /app.
var listings = map[string]string{
	bcryptMod: "list-bcrypt.txt",
	sqliteMod: "list-sqlite3.txt",
	sharpMod:  "list-sharp.txt",
}

// recorded is testdata/runtime's file name.
func recorded(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "runtime", name)) //nolint:gosec // G304: the test's own testdata
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// elfMagic is the first line of every module runtimeTree writes: ELF's
// magic, by which check-runtime knows a module, whatever its name.
const elfMagic = "\x7fELF\n"

// runtimeTree writes a tree as the image's filesystem holds it, for the
// stubs in testdata/runtime/stubs: /usr/bin/node holding what readelf
// -lW printed for DHI's node, and each module under /app, after ELF's
// magic, holding what the runtime's loader listed for it, with edit
// applied, by the module's path, and a script beside them, which is no
// module. It returns the tree's path.
func runtimeTree(t *testing.T, edit func(lists map[string]string)) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "app"), 0o750); err != nil {
		t.Fatal(err)
	}
	write(t, under(root, "usr/bin/node"), recorded(t, "node-lW.txt"))
	lists := map[string]string{}
	for mod, name := range listings {
		lists[mod] = recorded(t, name)
	}
	edit(lists)
	for mod, list := range lists {
		write(t, under(root, "app/"+mod), elfMagic+list)
	}
	write(t, under(root, "app/node_modules/sharp/lib/index.js"), "module.exports = {};\n")
	return root
}

// checkRuntime runs ./check-runtime.sh with args, with the stubs in
// testdata/runtime/stubs found as readelf and chroot before the host's
// own tools.
func checkRuntime(t *testing.T, args ...string) result {
	t.Helper()
	bin := t.TempDir()
	for _, tool := range []string{"readelf", "chroot"} {
		stub, err := filepath.Abs(filepath.Join("testdata", "runtime", "stubs", tool+".sh"))
		if err != nil {
			t.Fatal(err)
		}
		link(t, stub, filepath.Join(bin, tool))
	}
	return run(t, "check-runtime", bin+string(os.PathListSeparator)+os.Getenv("PATH"), args...)
}

// TestCheckRuntimePasses checks the image's tree as the build left it
// passes, sharp loading the carrier's libraries and DHI's libz and
// libzstd, and sqlite3 DHI's libsqlite3; as it does with an empty line
// in a listing, which names nothing.
func TestCheckRuntimePasses(t *testing.T) {
	t.Parallel()
	r := checkRuntime(t, runtimeTree(t, func(l map[string]string) {
		l[bcryptMod] = strings.Replace(l[bcryptMod], "\n", "\n\n", 1)
	}))
	if r.code != 0 {
		t.Fatalf("exit %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	for _, want := range []string{
		"/app/" + bcryptMod + " loads 4 libraries, from /lib/aarch64-linux-gnu",
		"/app/" + sqliteMod + " loads 5 libraries, from /lib/aarch64-linux-gnu",
		"/app/" + sharpMod + " loads 20 libraries, from /usr/local/lib/libvips /lib/aarch64-linux-gnu",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout does not say %q:\n%s", want, r.stdout)
		}
	}
}

// TestCheckRuntime checks a module the loader cannot load, as one that
// needs a library the image does not ship, or that finds one outside the
// directories the image holds libraries in, or one the loader lists a
// line for that names no library found, fails; that an ELF file is a
// module whatever its name, and a file that is not ELF none, whatever its
// name; and that a tree with no module, or a node that names no loader,
// fails.
func TestCheckRuntime(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edit func(map[string]string)
		want string
	}{
		// What the loader printed in the build with libsqlite3-0 left out.
		"libsqlite3 not shipped": {
			edit: func(l map[string]string) {
				l[sqliteMod] = "exit 127\n/app/" + sqliteMod + ": error while loading shared libraries: libsqlite3.so.0: cannot open shared object file: No such file or directory\n"
			},
			want: "the runtime's loader cannot load /app/" + sqliteMod + ": /app/" + sqliteMod + ": error while loading shared libraries: libsqlite3.so.0",
		},
		// What it printed with libzstd, which libtiff needs, left out.
		"libzstd not shipped": {
			edit: func(l map[string]string) {
				l[sharpMod] = "exit 127\n/app/" + sharpMod + ": error while loading shared libraries: libzstd.so.1: cannot open shared object file: No such file or directory\n"
			},
			want: "the runtime's loader cannot load /app/" + sharpMod + ": /app/" + sharpMod + ": error while loading shared libraries: libzstd.so.1",
		},
		"libvips from the build's /opt": {
			edit: func(l map[string]string) {
				l[sharpMod] = strings.ReplaceAll(l[sharpMod], "/usr/local/lib/libvips/libvips.so.42", "/opt/libvips/lib/libvips.so.42")
			},
			want: "loads libvips.so.42 from /opt/libvips/lib/libvips.so.42, outside",
		},
		"a library bundled under /app": {
			edit: func(l map[string]string) {
				l[bcryptMod] = strings.Replace(l[bcryptMod], "/lib/aarch64-linux-gnu/libstdc++.so.6", "/app/lib/libstdc++.so.6", 1)
			},
			want: "bcrypt_lib.node loads libstdc++.so.6 from /app/lib/libstdc++.so.6, outside",
		},
		"no module": {
			edit: func(l map[string]string) { clear(l) },
			want: "holds no native module",
		},
		// An ELF file under /app is checked whatever its name.
		"a library not named .node": {
			edit: func(l map[string]string) {
				l["node_modules/x/lib/libx.so.1"] = "exit 127\n/app/node_modules/x/lib/libx.so.1: error while loading shared libraries: liby.so.1: cannot open shared object file: No such file or directory\n"
			},
			want: "cannot load /app/node_modules/x/lib/libx.so.1",
		},
		// What glibc's loader prints for a symbol version a library lacks,
		// with no " => ".
		"a version not found": {
			edit: func(l map[string]string) {
				l[bcryptMod] += "\t/app/" + bcryptMod + ": /lib/aarch64-linux-gnu/libstdc++.so.6: version `GLIBCXX_3.4.34' not found (required by /app/" + bcryptMod + ")\n"
			},
			want: "printed a line that names no library found: \t/app/" + bcryptMod + ": /lib/aarch64-linux-gnu/libstdc++.so.6: version `GLIBCXX_3.4.34' not found",
		},
		"a library not found": {
			edit: func(l map[string]string) {
				l[sqliteMod] = strings.Replace(l[sqliteMod], "=> /lib/aarch64-linux-gnu/libsqlite3.so.0", "=> not found", 1)
			},
			want: "loads libsqlite3.so.0 from not found, outside",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := checkRuntime(t, runtimeTree(t, c.edit))
			if r.code != 1 {
				t.Errorf("exit %d, want 1; stdout:\n%s", r.code, r.stdout)
			}
			if !strings.Contains(r.stderr, "ERROR: ") || !strings.Contains(r.stderr, c.want) {
				t.Errorf("stderr does not say %q:\n%s", c.want, r.stderr)
			}
		})
	}

	root := runtimeTree(t, func(map[string]string) {})
	for mod := range listings {
		write(t, under(root, "app/"+mod), "not ELF\n")
	}
	if r := checkRuntime(t, root); r.code != 1 || !strings.Contains(r.stderr, "holds no native module") {
		t.Errorf("modules that are not ELF: exit %d, stderr:\n%s", r.code, r.stderr)
	}
	root = runtimeTree(t, func(map[string]string) {})
	write(t, under(root, "usr/bin/node"), "Program Headers:\n  LOAD 0x000000\n")
	if r := checkRuntime(t, root); r.code != 1 || !strings.Contains(r.stderr, "names no program interpreter") {
		t.Errorf("a static node: exit %d, stderr:\n%s", r.code, r.stderr)
	}
	write(t, under(root, "usr/bin/node"), "")
	if r := checkRuntime(t, root); r.code != 1 || !strings.Contains(r.stderr, "readelf cannot read") {
		t.Errorf("node not ELF: exit %d, stderr:\n%s", r.code, r.stderr)
	}
	if r := checkRuntime(t); r.code != 2 {
		t.Errorf("no argument: exit %d, want 2", r.code)
	}
}
