// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"slices"
	"testing"
	"time"

	"github.com/divbast/ci/contract"
	"github.com/divbast/ci/harness"
)

// What the image's contract says of every container here.
const (
	// tmpfsSize is the size of /tmp the image is run with. Seerr's
	// temporary files go to /config/tmp, which TMPDIR names, so /tmp
	// holds nothing of Seerr's. Every container gets exactly this, so no
	// check passes on more room than the contract grants.
	tmpfsSize = "16m"
	// appPort serves Seerr's web UI and API, and its public settings,
	// which the health probe asks for, with them.
	appPort = 8080
	// configDir is Seerr's directory, CONFIG_DIRECTORY, a volume.
	configDir = "/config"
	// startPeriod is the image's HEALTHCHECK start period: how long a
	// start may take before a failed check counts, and how long the suite
	// waits for one.
	startPeriod = 60 * time.Second
)

// binary is the image's command: PID 1, the health check, and the
// contract's Exec.
const binary = "/usr/local/bin/divbast-seerr"

// serverArgv is PID 1's argv: the image's command, which stays PID 1 and
// runs Seerr's Node under it.
var serverArgv = []string{binary, "serve"}

// healthCmd is the shipped health probe, as the image's HEALTHCHECK runs
// it and a Podman user passes it with --health-cmd.
var healthCmd = []string{binary, "health"}

// healthPath is Seerr's public settings, which need no sign-in: what the
// health probe asks for.
const healthPath = "/api/v1/settings/public"

// TestContract runs divbast's confinement contract against the image, on a
// network with no route out: no capability, no new privileges, a seccomp
// filter, a read-only root and no writable mount that can execute but
// /config, uid 65532, PID 1 the image's command, no shell and no package
// manager, 8080 the one TCP port and no UDP, no egress, and the
// HEALTHCHECK. It starts on an empty /config volume, so Seerr's first
// start runs under the contract too.
func TestContract(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	contract.Run(t, &contract.Config{
		Image:   image,
		AppPort: appPort,
		// Health is on the app port: Seerr's public settings
		HealthPort: 0,
		HealthPath: healthPath,
		TmpfsSize:  tmpfsSize,
		PID1:       serverArgv,
		Exec:       []string{binary, "version"},
		HealthCmd:  healthCmd,
		Healthcheck: contract.Healthcheck{
			Test:        slices.Concat([]string{"CMD"}, healthCmd),
			Interval:    30 * time.Second,
			Timeout:     10 * time.Second,
			StartPeriod: startPeriod,
			Retries:     3,
		},
		Mounts: func(tb testing.TB) []harness.Mount {
			tb.Helper()
			name, err := e.Volume(tb.Context(), tb, "")
			if err != nil {
				tb.Fatal(err)
			}
			return []harness.Mount{{Source: name, Target: configDir, Volume: true}}
		},
	})
}
