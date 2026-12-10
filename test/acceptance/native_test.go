// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// nativeCode is Node, run in /app as Seerr runs, that loads the image's
// three native modules from Seerr's own node_modules and prints, as JSON:
// whether Seerr's database and its write-ahead log are files; whether the
// local user process.argv[1] names has a bcrypt hash for a password, read
// through sqlite3, and the SQLite that sqlite3 runs; the libvips sharp
// loads; and the libvips the carrier's own record in the image's SBOM
// names.
const nativeCode = `const fs = require('node:fs');
const sqlite3 = require('/app/node_modules/sqlite3');
const sharp = require('/app/node_modules/sharp');
const isFile = (p) => { try { return fs.statSync(p).isFile(); } catch { return false; } };
const sbom = JSON.parse(fs.readFileSync('/usr/local/share/divbast/sbom.cdx.json', 'utf8'));
const out = {
  db: isFile('/config/db/db.sqlite3'), wal: isFile('/config/db/db.sqlite3-wal'),
  vips: sharp.versions.vips, carrier: (sbom.components.find((c) => c.name === 'libvips') ?? {}).version ?? '',
};
const db = new sqlite3.Database('/config/db/db.sqlite3', sqlite3.OPEN_READONLY);
db.get('select sqlite_version() as v', (e, r) => {
  if (e) throw e;
  out.sqlite = r.v;
  db.get('select password from user where email = ?', process.argv[1], (e, r) => {
    if (e) throw e;
    out.bcrypt = /^\$2[aby]\$\d\d\$[./A-Za-z0-9]{53}$/.test(r?.password ?? '');
    db.close(() => process.stdout.write(JSON.stringify(out)));
  });
});
`

// TestNativeModules proves each native module the image built from
// source works in Seerr itself. bcrypt: a local user, added through
// Seerr's API once the setup wizard ran, has a bcrypt hash stored, and
// signs in with their password, through POST /api/v1/auth/local, which
// bcrypt checks, and is refused with another. sqlite3: Seerr's database
// is in /config/db, in WAL mode, with its write-ahead log beside it, and
// runs the SQLite of the libsqlite3-0 apt.lock.json locks, DHI's, not
// one of its own. sharp: it loads the libvips of the carrier, as the
// carrier's record in the image's SBOM names it.
func TestNativeModules(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s := startSeerr(tb, e, image, harness.Contract(tmpfsSize), configVolume(tb, e))
	u := setUp(tb, e, image, s)
	checks := harness.NewChecks(tb)

	signIn(tb, s, u)
	wrong := u
	wrong.Password = secret(tb)
	send(tb, s.C, http.MethodPost, "/api/v1/auth/local", nil, map[string]string{"email": wrong.Email, "password": wrong.Password},
		http.StatusForbidden, nil)

	out, err := inNode(tb.Context(), s.C, "", nativeCode, u.Email)
	if err != nil {
		tb.Fatal(err)
	}
	var got struct {
		DB      bool   `json:"db"`
		WAL     bool   `json:"wal"`
		Bcrypt  bool   `json:"bcrypt"`
		SQLite  string `json:"sqlite"`
		Vips    string `json:"vips"`
		Carrier string `json:"carrier"`
	}
	if err = json.Unmarshal([]byte(out), &got); err != nil {
		tb.Fatalf("the modules' answer is no JSON: %v: %s", err, harness.Clip(out))
	}
	checks.True("the local user's password is stored as a bcrypt hash", got.Bcrypt, "")
	checks.True(database+" is a file", got.DB, "")
	checks.True(database+"-wal, its write-ahead log, is a file", got.WAL, "")
	pin := lockedVersion(tb, "runtimelibs", "libsqlite3-0")
	want, _, _ := strings.Cut(pin, "-")
	harness.Equal(checks, "sqlite3 runs the SQLite of the libsqlite3-0 apt.lock.json locks, "+pin, want, got.SQLite)
	checks.True("the SBOM names the carrier's libvips", got.Carrier != "", "")
	harness.Equal(checks, "sharp loads the carrier's libvips", got.Carrier, got.Vips)
}
