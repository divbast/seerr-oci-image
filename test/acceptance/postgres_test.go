// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"context"
	"fmt"
	"maps"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// testImages names, by stage, each image the suite runs beside Seerr's,
// pinned by tag and digest, where Renovate's dockerfile manager moves it.
const testImages = "testdata/images.Dockerfile"

// fromLine is one FROM of testImages: the image, then its stage's name.
var fromLine = regexp.MustCompile(`(?m)^FROM (\S+:\S+@sha256:[0-9a-f]{64}) AS (\S+)$`)

// testImage is the image testImages names for stage.
func testImage(tb testing.TB, stage string) string {
	tb.Helper()
	data, err := os.ReadFile(testImages)
	if err != nil {
		tb.Fatal(err)
	}
	for _, m := range fromLine.FindAllStringSubmatch(string(data), -1) {
		if m[2] == stage {
			return m[1]
		}
	}
	tb.Fatalf("%s has no FROM <name>:<tag>@sha256:<digest> AS %s", testImages, stage)
	return ""
}

// postgresReadyWithin bounds PostgreSQL's first start: initdb, then the
// server.
const postgresReadyWithin = 2 * time.Minute

// pgUser is the database, and its owner, Seerr is given.
const pgUser = "seerr"

// startPostgres starts testImages' postgres on f's network as postgres,
// with pgUser's database and password, and returns it once it answers on
// TCP. With tls set it runs as uid 65532, which owns the fakes'
// certificate key, and serves TLS with the fakes' certificate, which
// names postgres.
func startPostgres(r *redactor, e harness.Engine, f *fakes, password string, tls bool) *harness.Container {
	r.Helper()
	spec := harness.RunSpec{
		Image: testImage(r, "postgres"), Network: f.Network, Confine: harness.Unconfined(),
		Env:   map[string]string{"POSTGRES_USER": pgUser, "POSTGRES_PASSWORD": password, "POSTGRES_DB": pgUser},
		Extra: append(engineLogs(e), "--network-alias", "postgres"),
	}
	if tls {
		spec.Confine = harness.Confinement{User: "65532:65532"}
		spec.Mounts = []harness.Mount{f.certsMount()}
		spec.Args = []string{
			"postgres", "-c", "ssl=on", "-c", "ssl_cert_file=" + certsDir + "/tls.crt", "-c", "ssl_key_file=" + certsDir + "/tls.key",
		}
	}
	pg, err := e.Start(r.Context(), r, &spec)
	if err != nil {
		r.Fatal(err)
	}
	// pg_isready over TCP: the server initdb starts first listens on its
	// socket alone, so only the server that stays answers on 5432
	err = harness.Poll(r.Context(), postgresReadyWithin, healthEvery, func(ctx context.Context) error {
		res, perr := pg.Exec(ctx, nil, "pg_isready", "-h", "127.0.0.1", "-p", "5432", "-U", pgUser)
		switch {
		case perr != nil:
			return harness.NotYet(perr)
		case res.Code != 0:
			return harness.NotYet(fmt.Errorf("pg_isready exits %d: %s", res.Code, res.Stdout))
		}
		return nil
	})
	if err != nil {
		r.Fatalf("PostgreSQL never became ready: %v", err)
	}
	return pg
}

// psql runs query in pg's pgUser database, over its socket, and returns
// what it printed, unaligned, with no headers.
func psql(tb testing.TB, pg *harness.Container, query string) string {
	tb.Helper()
	res, err := pg.Exec(tb.Context(), nil, "psql", "-U", pgUser, "-d", pgUser, "-tAc", query)
	if err != nil || res.Code != 0 {
		tb.Fatalf("psql %q: %v, exit %d: %s", query, err, res.Code, res.Stderr)
	}
	return strings.TrimSpace(string(res.Stdout))
}

// postgresMigrations counts Seerr's PostgreSQL migrations, the files
// TypeORM runs.
const postgresMigrations = `process.stdout.write(String(require('node:fs').readdirSync('/app/dist/migration/postgres')
  .filter((f) => f.endsWith('.js')).length))`

// TestPostgres runs Seerr on PostgreSQL, testImages' postgres, with
// DB_TYPE=postgres and the DB_* variables Seerr's server/datasource.ts
// reads: Seerr starts healthy, every one of its PostgreSQL migrations is
// applied, it makes no SQLite database, and it sets up and signs a user
// in, and logs no error. Then the same over TLS, DB_USE_SSL=true, against a PostgreSQL that
// serves the fakes' certificate, which Seerr trusts through
// DB_SSL_CA_FILE alone, with no NODE_EXTRA_CA_CERTS: PostgreSQL reports
// every connection of Seerr's encrypted. (The test's own psql, on the
// server's socket, is left out.) Given a CA file that did not sign the
// server's certificate, Seerr refuses the server and does not start.
func TestPostgres(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	for _, tls := range []bool{false, true} {
		t.Run("tls="+strconv.FormatBool(tls), func(t *testing.T) {
			t.Parallel()
			tb := redacting(t)
			f := startFakes(tb, e, image, isolated(tb, e))
			password := secret(tb)
			pg := startPostgres(tb, e, f, password, tls)
			env := map[string]string{
				"DB_TYPE": "postgres", "DB_HOST": "postgres", "DB_PORT": "5432", "DB_USER": pgUser, "DB_PASS": password, "DB_NAME": pgUser,
			}
			if tls {
				env["DB_USE_SSL"], env["DB_SSL_CA_FILE"] = "true", caFile
			} else {
				env["NODE_EXTRA_CA_CERTS"] = caFile
			}
			s := startSeerrOn(tb, e, image, f.Network, env, harness.Contract(tmpfsSize), configVolume(tb, e), f.certsMount())
			s.fakes = f
			checks := harness.NewChecks(tb)

			want, err := inNode(tb.Context(), s.C, "", postgresMigrations)
			if err != nil {
				tb.Fatal(err)
			}
			harness.Equal(checks, "every one of Seerr's PostgreSQL migrations is applied", want, psql(tb, pg, "SELECT count(*) FROM migrations"))
			sqlite, err := inNode(tb.Context(), s.C, "", `process.stdout.write(String(require('node:fs').existsSync(process.argv[1])))`,
				database)
			checks.True("Seerr made no SQLite database", err == nil && sqlite == "false", sqlite+errString(err))
			u := setUp(tb, e, image, s)
			signIn(tb, s, u)
			harness.Equal(checks, "the users are in PostgreSQL", "2", psql(tb, pg, `SELECT count(*) FROM "user"`))
			if tls {
				encrypted := psql(tb, pg, "SELECT count(*) FILTER (WHERE s.ssl) || '/' || count(*) FROM pg_stat_ssl s "+
					"JOIN pg_stat_activity a USING (pid) WHERE a.usename = '"+pgUser+"' AND a.client_addr IS NOT NULL")
				n, _, _ := strings.Cut(encrypted, "/")
				checks.True("every connection of Seerr's is encrypted", n != "0" && encrypted == n+"/"+n, encrypted)
				wrongCA(tb, e, image, f, env)
				// This Seerr trusts the fakes only for its database, so its
				// scheduled scans' HTTPS calls to them fail, and log errors
				return
			}
			noErrors(tb, s)
		})
	}
}

// publicCAs is the image's own bundle of public certificate authorities,
// none of which signed the fakes' certificate.
const publicCAs = "/etc/ssl/certs/ca-certificates.crt"

// wrongCAWithin bounds a start that must fail on its database.
const wrongCAWithin = time.Minute

// wrongCA starts Seerr on f's network with env, its PostgreSQL over TLS,
// but with DB_SSL_CA_FILE naming publicCAs, and the engine told never to
// restart it: Seerr exits, not 0, within wrongCAWithin, having logged that
// it could not verify the server's certificate.
func wrongCA(r *redactor, e harness.Engine, image string, f *fakes, env map[string]string) {
	r.Helper()
	wrong := maps.Clone(env)
	wrong["DB_SSL_CA_FILE"] = publicCAs
	spec := seerrSpec(e, image, f.Network, harness.Contract(tmpfsSize), configVolume(r, e), f.certsMount())
	spec.Env = wrong
	spec.Extra = append(spec.Extra, "--restart", "no")
	c, err := e.Start(r.Context(), r, &spec)
	if err != nil {
		r.Fatal(err)
	}
	code, err := c.WaitExit(r.Context(), wrongCAWithin)
	checks := harness.NewChecks(r)
	checks.True("with a CA file that did not sign PostgreSQL's certificate, Seerr does not start", err == nil && code != 0,
		fmt.Sprintf("exit %d %v", code, err))
	logHasLine(r, c, untrustedDB)
}

// untrustedDB is what Seerr logs when PostgreSQL's certificate does not
// verify against the CA file it was given.
const untrustedDB = "Error: unable to verify the first certificate"
