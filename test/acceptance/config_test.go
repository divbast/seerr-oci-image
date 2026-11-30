// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// refuseWithin bounds a start that must stop at once: PID 1 checks PORT
// and /config before it starts Node.
const refuseWithin = 5 * time.Second

// refusal runs spec, detached, on no network, with the engine told never
// to restart it, and checks it exits 1 within refuseWithin of its start,
// as the engine records both, printing exactly one line, want; and that
// the engine then has it exited, once it has cleaned up after it, never
// started again.
func refusal(tb testing.TB, e harness.Engine, spec *harness.RunSpec, want string) {
	tb.Helper()
	spec.Network, spec.HealthCmd = "none", nil
	spec.Extra = append(engineLogs(e), "--restart", "no")
	c, err := e.Start(tb.Context(), tb, spec)
	if err != nil {
		tb.Fatal(err)
	}
	checks := harness.NewChecks(tb)
	code, err := c.WaitExit(tb.Context(), time.Minute)
	if err != nil {
		tb.Fatal(err)
	}
	harness.Equal(checks, "the start exits 1", 1, code)
	st, err := stateOf(tb.Context(), e, c)
	if err != nil {
		tb.Fatal(err)
	}
	took := st.FinishedAt.Sub(st.StartedAt)
	checks.True("the start ends within "+refuseWithin.String(), took > 0 && took < refuseWithin, took.String())
	logs, err := c.Logs(tb.Context())
	if err != nil {
		tb.Fatal(err)
	}
	got := lines(logs)
	checks.True("it prints one line: "+want, len(got) == 1 && got[0] == want, harness.Clip(logs))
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
	if st, err = stateOf(tb.Context(), e, c); err != nil {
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
// leaves its /app/config, which a user carries over: its settings, its
// database and its logs, linked as Seerr's logger links them; then gives
// every entry to uid 1000, upstream's user, and /config itself to the
// owner process.argv[1] names, mode 0755.
const upstreamLayoutCode = `for (const d of ['db', 'logs', 'cache/images']) fs.mkdirSync('/config/' + d, { recursive: true });
fs.writeFileSync('/config/settings.json', '{"main":{"applicationTitle":"Seerr"}}');
for (const f of ['db/db.sqlite3', 'logs/seerr-2026-11-30.log', 'logs/.machinelogs-2026-11-30.json']) fs.writeFileSync('/config/' + f, '');
fs.symlinkSync('seerr-2026-11-30.log', '/config/logs/seerr.log');
fs.symlinkSync('.machinelogs-2026-11-30.json', '/config/logs/.machinelogs.json');
for (const p of fs.readdirSync('/config', { recursive: true })) fs.lchownSync('/config/' + p, 1000, 1000);
const top = Number(process.argv[1]);
fs.chownSync('/config', top, top);
fs.chmodSync('/config', 0o755);
`

// TestServeRefusals starts the image on a /config Seerr cannot use, and
// with a PORT that is not the image's, as a compose file copied from
// upstream's documentation sets it. Under --restart no, each start stops
// within refuseWithin, exit 1, with one line saying what is wrong and what
// to do, and is not started again: a /config volume mounted read-only;
// none mounted, which leaves the image's own, on its read-only root, and
// is told to mount one; one
// carried over from upstream's image, all uid 1000's; the same, of which
// only the top folder was given to uid 65532, which Seerr would start on,
// and stop at its first write; and PORT=5055.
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
