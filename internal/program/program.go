// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package program is how PID 1 runs Seerr's Node, unchanged, with
// divbast/ci's supervise.
//
// Seerr handles no signal itself. Node's default handler for SIGTERM and
// SIGINT exits at once, with 128 plus the signal's number, but not as
// PID 1, where the kernel drops a signal no handler takes: so Node runs
// as PID 1's child, and a stop is passed on to it. Seerr's Node starts no
// processes of its own, so the SIGTERM goes to Node alone.
package program

import (
	"context"
	"os"
	"syscall"
	"time"

	"github.com/divbast/ci/supervise"
)

// StopBound is how long Node has to end after the SIGTERM before PID 1
// kills it: under the engine's default stop timeout of 10 s. Node exits
// on SIGTERM at once, with no shutdown of its own: over the acceptance
// suite's 20 stops a run, on arm64, PID 1 exited at most 0.4 s after the
// stop under Docker, and 0.9 s under rootless Podman, with the suite's
// other containers busy beside it. 5 s leaves room for a host five times
// slower than that, and 5 s for the engine under its default.
const StopBound = 5 * time.Second

// Run runs Seerr's Node in dir until it ends, with supervise.Run's
// result. Node ends a stop on the signal itself, so 143 and 130 are clean.
// Seerr also exits on its own, as when it fails to start or finds its port
// taken, and with 0 after a failed settings migration.
func Run(ctx context.Context, dir string, argv, env []string) (int, error) {
	if err := os.Chdir(dir); err != nil {
		return 1, err
	}
	return supervise.Run(ctx, &supervise.Program{
		Name:       "seerr",
		Argv:       argv,
		Env:        env,
		StopSignal: syscall.SIGTERM,
		StopBound:  StopBound,
		StopCodes:  []int{143, 130},
	})
}
