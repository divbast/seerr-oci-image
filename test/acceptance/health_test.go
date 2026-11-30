// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// loopbackVerdict reports whether h, the engine's record of a
// container's health, is the verdict TestHostLoopbackUnhealthy waits for:
// unhealthy, with its newest check, the last of h.Log, which both engines
// append to, failing with the loopback line. An unhealthy status alone is
// not it: checks run before Seerr listens fail too, with another line,
// and can make the container unhealthy before any check has seen Seerr
// listen on loopback.
func loopbackVerdict(h *harness.Health) bool {
	if h == nil || h.Status != "unhealthy" || len(h.Log) == 0 {
		return false
	}
	return strings.TrimSpace(h.Log[len(h.Log)-1].Output) == notEveryAddress
}

// healthShown is h as a failed check shows it: the status, and each
// check's output, oldest first.
func healthShown(h *harness.Health) string {
	if h == nil {
		return "no health recorded"
	}
	outs := make([]string, 0, len(h.Log))
	for _, l := range h.Log {
		outs = append(outs, strings.TrimSpace(l.Output))
	}
	return h.Status + ": " + strings.Join(outs, " | ")
}

// notReady is what the shipped probe prints, as Docker recorded it,
// while Seerr is still starting and nothing listens on 8080.
const notReady = `settings: Get "http://127.0.0.1:8080/api/v1/settings/public": dial tcp 127.0.0.1:8080: connect: connection refused` + "\n"

// TestLoopbackVerdict: the frames are Docker's record of a Seerr started
// with HOST=127.0.0.1, at TestHostLoopbackUnhealthy's timings, and slowed
// to a quarter of a CPU, as a loaded runner slows it. Docker marked it
// unhealthy at 5 s on checks run before Seerr listened, and logged the
// loopback line first at 13.6 s. Only a frame whose newest check is the
// loopback line, and whose status is unhealthy, is the verdict: not an
// unhealthy status on start-up failures, nor an older loopback line
// under a newer check of another kind. It needs no image.
func TestLoopbackVerdict(t *testing.T) {
	t.Parallel()
	line := notEveryAddress + "\n"
	entry := func(out string) harness.HealthLog { return harness.HealthLog{ExitCode: 1, Output: out} }
	cases := map[string]struct {
		h    *harness.Health
		want bool
	}{
		"no health yet":       {nil, false},
		"starting, not ready": {&harness.Health{Status: "starting", Log: []harness.HealthLog{entry(notReady)}}, false},
		"unhealthy on start-up failures alone (5.0 s)": {
			&harness.Health{Status: "unhealthy", FailingStreak: 2, Log: []harness.HealthLog{entry(notReady), entry(notReady)}}, false,
		},
		"unhealthy, the newest check the loopback line (13.6 s)": {
			&harness.Health{Status: "unhealthy", FailingStreak: 5, Log: []harness.HealthLog{entry(notReady), entry(notReady), entry(line)}}, true,
		},
		"unhealthy, the line older than the newest check": {
			&harness.Health{Status: "unhealthy", Log: []harness.HealthLog{entry(line), entry(notReady)}}, false,
		},
		"starting, the newest check the line": {&harness.Health{Status: "starting", Log: []harness.HealthLog{entry(line)}}, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := loopbackVerdict(c.h); got != c.want {
				t.Errorf("got %t, want %t", got, c.want)
			}
		})
	}
}
