// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/divbast/ci/harness"
)

// fakesPackage is the fakes' main package, which the harness builds,
// static, for the image's architecture, and mounts beside its probe, so
// that a container of the image under test runs it: CI's test jobs pull
// nothing they are not given. The path is from the test module's root.
const fakesPackage = "./acceptance/fakes"

// fakesReady is what the fakes print once their certificates are written
// and every server listens.
const fakesReady = "fakes: serving"

// The names the fakes answer to on a test's network: those Seerr has
// written in, and the notification services a user pastes a URL of,
// which they serve over HTTPS on 443; and those a user types into Seerr's
// settings, each served on its own port. postgres is not theirs: it is
// the name a test's PostgreSQL serves their certificate under.
var fakeNames = []string{
	"api.themoviedb.org", "image.tmdb.org", "plex.tv", "api.github.com", "raw.githubusercontent.com",
	"jellyfin", "plex", "sonarr", "radarr",
	"discord.com", "hooks.slack.com", "ntfy.sh", "api.pushover.net", "api.pushbullet.com", "api.telegram.org",
	"updates.push.services.mozilla.com", "smtp", "gotify", "webhook",
}

// The ports of the fakes a user names in Seerr's settings: each server's
// own default, and the fake Sonarr's HTTPS one.
const (
	jellyfinPort  = 8096
	plexPort      = 32400
	sonarrPort    = 8989
	radarrPort    = 7878
	sonarrTLSPort = 9898
)

// What the fakes' TMDB, Jellyfin and Plex hold, as test/acceptance/fakes
// gives it.
const (
	filmID             = 990001
	filmTitle          = "Divbast Fixture Film"
	seriesID           = 990002
	seriesTitle        = "Divbast Fixture Series"
	seriesTVDBID       = 990003
	jellyfinUserID     = "f0000000000000000000000000000001"
	jellyfinServerName = "divbast test Jellyfin"
	plexMachineID      = "f0000000000000000000000000000c01"
	plexEmail          = "plex-admin@example.test"
	newerRelease       = "v99.0.0"
	filmsLibraryID     = "f00000000000000000000000000000a1"
	seriesLibraryID    = "f00000000000000000000000000000a2"
)

// certsDir is where a container that trusts the fakes sees their
// certificates, and caFile their certificate authority's.
const (
	certsDir = "/certs"
	caFile   = certsDir + "/ca.pem"
)

// fakes are the fakes running on a test's network, and their secrets,
// which the test's redactor hides.
type fakes struct {
	C       *harness.Container
	Network string
	// Certs is the volume holding ca.pem, tls.crt and tls.key, which
	// certsMount mounts read-only at certsDir.
	Certs string
	// JellyfinUser and JellyfinPassword are the fake Jellyfin's
	// administrator, PlexToken the fake Plex account's token, and ArrKey
	// the fake Sonarr's and Radarr's API key.
	JellyfinUser, JellyfinPassword, PlexToken, ArrKey string
}

// fakesWithin bounds the fakes' start, to their ready line.
const fakesWithin = 30 * time.Second

// startFakes starts the fakes on network, as the image's own container
// under the contract, with each of fakeNames as a name on it, and returns
// them once they print fakesReady: their certificates written. They bind
// 443, which a container with no capability may only once the engine
// lets an unprivileged process bind any port.
func startFakes(r *redactor, e harness.Engine, image, network string) *fakes {
	r.Helper()
	certs, err := e.Volume(r.Context(), r, "")
	if err != nil {
		r.Fatal(err)
	}
	f := &fakes{
		Network: network, Certs: certs,
		JellyfinUser: "admin", JellyfinPassword: secret(r), PlexToken: secret(r), ArrKey: secret(r),
	}
	extra := slices.Concat(engineLogs(e), []string{"--no-healthcheck", "--sysctl", "net.ipv4.ip_unprivileged_port_start=0"})
	for _, n := range fakeNames {
		extra = append(extra, "--network-alias", n)
	}
	f.C, err = e.Start(r.Context(), r, &harness.RunSpec{
		Image: image, Network: network, Confine: harness.Contract(tmpfsSize),
		Env: map[string]string{
			"FAKES_DIR": configDir, "FAKES_JELLYFIN_USER": f.JellyfinUser, "FAKES_JELLYFIN_PASSWORD": f.JellyfinPassword,
			"FAKES_PLEX_TOKEN": f.PlexToken, "FAKES_ARR_KEY": f.ArrKey,
		},
		// The image's /config is uid 65532's, so the new volume is too
		Mounts:     []harness.Mount{{Source: certs, Target: configDir, Volume: true}},
		Entrypoint: []string{harness.AppProbePath},
		Probe:      &harness.ProbeSpec{AppPackage: fakesPackage},
		Extra:      extra,
	})
	if err != nil {
		r.Fatal(err)
	}
	if err = untilLogged(r.Context(), f.C, fakesWithin, fakesReady); err != nil {
		r.Fatalf("the fakes never printed %q within %s: %v", fakesReady, fakesWithin, err)
	}
	return f
}

// certsMount is the fakes' certificates, read-only at certsDir.
func (f *fakes) certsMount() harness.Mount {
	return harness.Mount{Source: f.Certs, Target: certsDir, Volume: true, ReadOnly: true}
}

// untilLogged waits up to within for c's log to hold a line that begins
// with prefix.
func untilLogged(ctx context.Context, c *harness.Container, within time.Duration, prefix string) error {
	return harness.Poll(ctx, within, healthEvery, func(ctx context.Context) error {
		logs, err := c.Logs(ctx)
		if err != nil {
			return harness.NotYet(err)
		}
		if !slices.ContainsFunc(lines(logs), func(l string) bool { return strings.HasPrefix(l, prefix) }) {
			return harness.NotYet(errors.New("not yet in the log"))
		}
		return nil
	})
}

// saw checks the fakes printed a line beginning with prefix within
// logWithin, as they do for each call they answer,
// `<service> "<method> <path>" <status>`.
func (f *fakes) saw(r *redactor, prefix string) {
	r.Helper()
	err := untilLogged(r.Context(), f.C, logWithin, prefix)
	harness.NewChecks(r).True("the fakes saw "+prefix, err == nil, errString(err))
}

// unanswered returns each call the fakes had no answer to, which a test
// that expects every call answered checks is none.
func (f *fakes) unanswered(r *redactor) []string {
	r.Helper()
	logs, err := f.C.Logs(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	return slices.DeleteFunc(lines(logs), func(l string) bool { return !strings.Contains(l, " unanswered ") })
}

// startTrusting starts Seerr from image under the contract on f's
// network with a new /config volume, trusting f's certificate authority
// through NODE_EXTRA_CA_CERTS, as a user trusts a private one, and waits
// until it is healthy.
func startTrusting(r *redactor, e harness.Engine, image string, f *fakes) *seerr {
	r.Helper()
	s := startSeerrOn(r, e, image, f.Network, map[string]string{"NODE_EXTRA_CA_CERTS": caFile}, harness.Contract(tmpfsSize),
		configVolume(r, e), f.certsMount())
	s.fakes = f
	return s
}
