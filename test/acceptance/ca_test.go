// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/divbast/ci/harness"
)

// TestPrivateCA is a Sonarr served over HTTPS with a certificate from a
// private certificate authority, the fakes', as a user's own may be: on
// the same network, a Seerr started without NODE_EXTRA_CA_CERTS refuses
// it, and its settings test fails, logging the certificate error; one
// started with NODE_EXTRA_CA_CERTS naming that authority's certificate,
// as upstream's documentation says to, passes the test.
func TestPrivateCA(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	f := startFakes(tb, e, image, isolated(tb, e))
	server := arrServer("sonarr", "sonarr", sonarrTLSPort, true, f.ArrKey)
	checks := harness.NewChecks(tb)

	plain := startSeerrOn(tb, e, image, f.Network, nil, harness.Contract(tmpfsSize), configVolume(tb, e))
	plain.fakes = f
	setUp(tb, e, image, plain)
	a, err := inHTTP(tb.Context(), plain.C, http.MethodPost, loopbackOrigin+"/api/v1/settings/sonarr/test",
		map[string]string{"X-Api-Key": plain.key, "Content-Type": "application/json"}, jsonOf(tb, server))
	checks.True("without NODE_EXTRA_CA_CERTS, the settings test fails", err == nil && a.Status == http.StatusInternalServerError,
		errString(err)+" "+strconv.Itoa(a.Status))
	logHasLine(tb, plain.C, untrustedLine)

	trusting := startTrusting(tb, e, image, f)
	setUp(tb, e, image, trusting)
	var test arrTest
	trusting.api(tb, http.MethodPost, "/api/v1/settings/sonarr/test", server, http.StatusOK, &test)
	checks.True("with NODE_EXTRA_CA_CERTS, the settings test lists Sonarr's profiles",
		len(test.Profiles) == 1 && test.Profiles[0].Name == "Any", "")
	f.saw(tb, `sonarr-tls "GET /api/v3/system/status" 200`)
	noErrors(tb, trusting)
}

// untrustedLine is what Seerr logs when its Sonarr settings test meets a
// certificate from an authority it does not trust, which sent its own
// certificate alone.
const untrustedLine = "[Sonarr] Failed to retrieve system status: unable to verify the first certificate"
