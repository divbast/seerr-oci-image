// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/divbast/ci/harness"
)

// jellyfinPort is where the fake Jellyfin listens, Jellyfin's own port.
const jellyfinPort = 8096

// jellyfinServer is the media server type Seerr's setup API takes for
// Jellyfin (MediaServerType.JELLYFIN in server/constants/server.ts).
const jellyfinServer = 2

// fakeJellyfinCode is Node that answers, on jellyfinPort, the Jellyfin
// calls Seerr's setup makes, and nothing else: the sign-in of the one
// administrator whose name and password are in its environment, as
// FAKE_JELLYFIN_USER and FAKE_JELLYFIN_PASSWORD, never on its command
// line (POST /Users/AuthenticateByName, 401 for any other), the server's name
// (GET /System/Info/Public), and the API key Seerr makes for itself (POST,
// then GET, /Auth/Keys). Everything else is a 404, which Seerr's later
// calls, its avatar check and its scans, take as a server with nothing to
// say. It writes nothing anywhere.
const fakeJellyfinCode = `const http = require('node:http');
const user = process.env.FAKE_JELLYFIN_USER, password = process.env.FAKE_JELLYFIN_PASSWORD;
const account = {
  Id: 'f0000000000000000000000000000001', Name: user,
  ServerId: 'f0000000000000000000000000000002', Policy: { IsAdministrator: true },
};
const keys = [];
http.createServer((req, res) => {
  let body = '';
  req.on('data', (d) => { body += d; });
  req.on('end', () => {
    const url = new URL(req.url, 'http://jellyfin');
    const send = (status, value) => {
      res.writeHead(status, { 'Content-Type': 'application/json' });
      res.end(value === undefined ? '' : JSON.stringify(value));
    };
    switch (req.method + ' ' + url.pathname) {
    case 'POST /Users/AuthenticateByName': {
      let creds = {};
      try { creds = JSON.parse(body); } catch {}
      return creds.Username === user && creds.Pw === password
        ? send(200, { User: account, AccessToken: 'f0000000000000000000000000000003' }) : send(401);
    }
    case 'GET /System/Info/Public':
      return send(200, { ServerName: 'divbast test', Id: account.ServerId, Version: '10.10.7' });
    case 'POST /Auth/Keys':
      keys.push({ AppName: url.searchParams.get('App'), AccessToken: 'f000000000000000000000000000000' + keys.length });
      return send(204);
    case 'GET /Auth/Keys':
      return send(200, { Items: keys, TotalRecordCount: keys.length });
    }
    send(404, {});
  });
}).listen(8096);
`

// secret returns a new random secret, which r hides from then on.
func secret(r *redactor) string {
	r.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		r.Fatal(err)
	}
	s := hex.EncodeToString(b)
	r.hide(s)
	return s
}

// fakeWithin bounds the fake Jellyfin's start, to its first answer.
const fakeWithin = 30 * time.Second

// fakeJellyfin starts the fake Jellyfin on s's network, as the image's own
// Node under the contract, for the administrator user with password, and
// returns its address there once it answers Seerr's container: GET
// /System/Info/Public, from inside s, answers 200.
func fakeJellyfin(r *redactor, e harness.Engine, image string, s *seerr, user, password string) string {
	r.Helper()
	c, err := e.Start(r.Context(), r, &harness.RunSpec{
		Image: image, Network: s.Network, Confine: harness.Contract(tmpfsSize),
		Env:        map[string]string{"FAKE_JELLYFIN_USER": user, "FAKE_JELLYFIN_PASSWORD": password},
		Entrypoint: []string{nodeBin}, Args: []string{"-e", fakeJellyfinCode},
		Extra: engineLogs(e),
	})
	if err != nil {
		r.Fatal(err)
	}
	in, err := c.Inspect(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	if in.IP == "" {
		r.Fatalf("the fake Jellyfin %s has no address on %s", c, s.Network)
	}
	url := "http://" + net.JoinHostPort(in.IP, strconv.Itoa(jellyfinPort)) + "/System/Info/Public"
	err = harness.Poll(r.Context(), fakeWithin, healthEvery, func(ctx context.Context) error {
		a, herr := inHTTP(ctx, s.C, http.MethodGet, url, nil, "")
		switch {
		case herr != nil:
			return harness.NotYet(herr)
		case a.Status != http.StatusOK:
			return harness.NotYet(fmt.Errorf("it answered %d", a.Status))
		}
		return nil
	})
	if err != nil {
		r.Fatalf("the fake Jellyfin %s never answered GET %s from Seerr's container within %s: %v", c, url, fakeWithin, err)
	}
	return in.IP
}

// localUser is a Seerr user who signs in with a password: Seerr's own
// account, whose password bcrypt hashes and checks.
type localUser struct {
	Email, Password string
}

// setUp sets s up as a user does on a fresh install, through Seerr's own
// API, against a fake Jellyfin on s's network: the setup wizard's sign-in
// with the Jellyfin administrator, which makes them Seerr's first user and
// schedules Seerr's jobs; the wizard's last step, which marks Seerr
// initialized; and a local user, whom the administrator adds with a
// password. It returns that user, who has not signed in yet.
func setUp(r *redactor, e harness.Engine, image string, s *seerr) localUser {
	r.Helper()
	admin, password := "admin", secret(r)
	ip := fakeJellyfin(r, e, image, s, admin, password)
	a := send(r, s.C, http.MethodPost, "/api/v1/auth/jellyfin", nil, map[string]any{
		"username": admin, "password": password, "hostname": ip, "port": jellyfinPort,
		"useSsl": false, "urlBase": "", "email": "admin@example.test", "serverType": jellyfinServer,
	}, http.StatusOK, nil)
	cookie := sessionCookie(r, &a)
	send(r, s.C, http.MethodPost, "/api/v1/settings/initialize", map[string]string{"Cookie": cookie}, nil, http.StatusOK, nil)
	u := localUser{Email: "local@example.test", Password: secret(r)}
	s.api(r, http.MethodPost, "/api/v1/user", map[string]string{"email": u.Email, "username": "local", "password": u.Password},
		http.StatusCreated, nil)
	return u
}

// sessionCookie returns the session cookie a sign-in's answer set, as a
// Cookie header carries it, which r hides from then on.
func sessionCookie(r *redactor, a *answer) string {
	r.Helper()
	for _, c := range a.Cookies {
		if pair, _, _ := strings.Cut(c, ";"); strings.HasPrefix(pair, "connect.sid=") {
			r.hide(pair, strings.TrimPrefix(pair, "connect.sid="))
			return pair
		}
	}
	r.Fatalf("the sign-in set no connect.sid cookie: %d cookies", len(a.Cookies))
	return ""
}

// signIn signs u in to s with their password, as Seerr's sign-in page
// does, and hides the session cookie it gets.
func signIn(r *redactor, s *seerr, u localUser) {
	r.Helper()
	var me struct {
		ID int `json:"id"`
	}
	a := send(r, s.C, http.MethodPost, "/api/v1/auth/local", nil, map[string]string{"email": u.Email, "password": u.Password}, http.StatusOK, &me)
	if me.ID < 2 {
		r.Fatalf("the sign-in answered user %d, not the local user", me.ID)
	}
	sessionCookie(r, &a)
}
