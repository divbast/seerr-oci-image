// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// jellyfinServer is the media server type Seerr's setup API takes for
// Jellyfin (MediaServerType.JELLYFIN in server/constants/server.ts).
const jellyfinServer = 2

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

// localUser is a Seerr user who signs in with a password: Seerr's own
// account, whose password bcrypt hashes and checks.
type localUser struct {
	Email, Password string
}

// fakesOf returns the fakes on s's network, starting them there first
// if no one has.
func fakesOf(r *redactor, e harness.Engine, image string, s *seerr) *fakes {
	r.Helper()
	if s.fakes == nil {
		s.fakes = startFakes(r, e, image, s.Network)
	}
	return s.fakes
}

// jellyfinSignIn is the body of the setup wizard's Jellyfin sign-in, for
// f's administrator, at the fake Jellyfin.
func jellyfinSignIn(f *fakes) map[string]any {
	return map[string]any{
		"username": f.JellyfinUser, "password": f.JellyfinPassword, "hostname": "jellyfin", "port": jellyfinPort,
		"useSsl": false, "urlBase": "", "email": "admin@example.test", "serverType": jellyfinServer,
	}
}

// setUp sets s up as a user does on a fresh install, through Seerr's own
// API, against the fake Jellyfin on s's network: the setup wizard's
// sign-in with the Jellyfin administrator, which makes them Seerr's first
// user and schedules Seerr's jobs; the wizard's last step, which marks
// Seerr initialized; and a local user, whom the administrator adds with a
// password. It returns that user, who has not signed in yet.
func setUp(r *redactor, e harness.Engine, image string, s *seerr) localUser {
	r.Helper()
	f := fakesOf(r, e, image, s)
	a := send(r, s.C, http.MethodPost, "/api/v1/auth/jellyfin", nil, jellyfinSignIn(f), http.StatusOK, nil)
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
// does, and returns the session cookie it gets, which r hides.
func signIn(r *redactor, s *seerr, u localUser) string {
	r.Helper()
	var me struct {
		ID int `json:"id"`
	}
	a := send(r, s.C, http.MethodPost, "/api/v1/auth/local", nil, map[string]string{"email": u.Email, "password": u.Password}, http.StatusOK, &me)
	if me.ID < 2 {
		r.Fatalf("the sign-in answered user %d, not the local user", me.ID)
	}
	return sessionCookie(r, &a)
}

// library is one of a media server's libraries, as Seerr's settings
// list it.
type library struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// names are the libraries' names, in order.
func names(libs []library) string {
	out := make([]string, 0, len(libs))
	for _, l := range libs {
		out = append(out, l.Name)
	}
	return strings.Join(out, ", ")
}

// TestSetupJellyfin is the setup wizard with Jellyfin, through the calls
// its pages make, against the fake Jellyfin: the administrator's sign-in,
// which has Seerr sign in to Jellyfin (/Users/AuthenticateByName), make
// itself an API key (/Auth/Keys) and read the server's name
// (/System/Info/Public); the libraries' sync (/Library/MediaFolders) and a
// library turned on; the server's settings saved (/System/Info); and the
// wizard's last step, after which Seerr reports itself initialized. The
// Jellyfin user then signs in again, as on Seerr's sign-in page, with
// no server named, and a wrong password is refused.
func TestSetupJellyfin(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	f := startFakes(tb, e, image, isolated(tb, e))
	s := startTrusting(tb, e, image, f)
	checks := harness.NewChecks(tb)

	var me struct {
		ID               int    `json:"id"`
		JellyfinUsername string `json:"jellyfinUsername"`
		JellyfinUserID   string `json:"jellyfinUserId"`
	}
	a := send(tb, s.C, http.MethodPost, "/api/v1/auth/jellyfin", nil, jellyfinSignIn(f), http.StatusOK, &me)
	harness.Equal(checks, "the Jellyfin administrator becomes user 1", 1, me.ID)
	cookie := map[string]string{"Cookie": sessionCookie(tb, &a)}

	var libs []library
	send(tb, s.C, http.MethodPost, "/api/v1/settings/jellyfin/library/sync", cookie, nil, http.StatusOK, &libs)
	harness.Equal(checks, "the libraries' sync lists Jellyfin's libraries", "Films, Series", names(libs))
	var films library
	send(tb, s.C, http.MethodPut, "/api/v1/settings/jellyfin/library/"+filmsLibraryID, cookie, map[string]bool{"enabled": true},
		http.StatusOK, &films)
	checks.True("the films library is turned on", films.Enabled, films.Name)

	var saved struct {
		Name     string `json:"name"`
		ServerID string `json:"serverId"`
	}
	send(tb, s.C, http.MethodPost, "/api/v1/settings/jellyfin", cookie,
		map[string]any{"ip": "jellyfin", "port": jellyfinPort, "useSsl": false, "urlBase": ""}, http.StatusOK, &saved)
	harness.Equal(checks, "the saved settings name Jellyfin's server", jellyfinServerName, saved.Name)

	send(tb, s.C, http.MethodPost, "/api/v1/settings/initialize", cookie, nil, http.StatusOK, nil)
	var public struct {
		Initialized     bool `json:"initialized"`
		MediaServerType int  `json:"mediaServerType"`
	}
	send(tb, s.C, http.MethodGet, healthPath, nil, nil, http.StatusOK, &public)
	checks.True("Seerr is initialized, on Jellyfin", public.Initialized && public.MediaServerType == jellyfinServer,
		show(map[string]string{"initialized": boolString(public.Initialized)}))

	signedIn := jellyfinSignIn(f)
	for _, k := range []string{"hostname", "port", "useSsl", "urlBase", "email", "serverType"} {
		delete(signedIn, k)
	}
	a = send(tb, s.C, http.MethodPost, "/api/v1/auth/jellyfin", nil, signedIn, http.StatusOK, nil)
	send(tb, s.C, http.MethodGet, "/api/v1/auth/me", map[string]string{"Cookie": sessionCookie(tb, &a)}, nil, http.StatusOK, &me)
	checks.True("the Jellyfin user signs in as user 1", me.ID == 1 && me.JellyfinUserID == jellyfinUserID &&
		me.JellyfinUsername == f.JellyfinUser, me.JellyfinUserID)
	noErrors(tb, s)
	wrong, err := inHTTP(tb.Context(), s.C, http.MethodPost, loopbackOrigin+"/api/v1/auth/jellyfin",
		map[string]string{"Content-Type": "application/json"}, `{"username":"admin","password":"not-the-password"}`)
	checks.True("a wrong password is refused", err == nil && wrong.Status >= 400, errString(err)+" "+harness.Clip(wrong.Body))

	for _, call := range []string{
		`"POST /Users/AuthenticateByName" 200`, `"POST /Auth/Keys" 204`, `"GET /Auth/Keys" 200`, `"GET /System/Info/Public" 200`,
		`"GET /Library/MediaFolders" 200`, `"GET /System/Info" 200`,
	} {
		f.saw(tb, "jellyfin "+call)
	}
	harness.Equal(checks, "the fakes answered every call", "none", none(f.unanswered(tb)))
}

// boolString is b as JSON writes it.
func boolString(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// plexDevice is one of the servers Seerr lists from plex.tv, with each
// way to reach it and whether Seerr did.
type plexDevice struct {
	ClientIdentifier string `json:"clientIdentifier"`
	Connection       []struct {
		URI    string `json:"uri"`
		Status int    `json:"status"`
	} `json:"connection"`
}

// TestPlexSignIn is Seerr's setup with Plex, as far as a fake plex.tv
// carries it: from the Plex token on. A browser signs in to plex.tv
// itself, through plex.tv's own pages, and hands Seerr the token it gets;
// that part has no browser here, and only plex.tv's real pages could play
// it. With the token, Seerr asks plex.tv for the account, which becomes
// its first user; lists the account's
// servers from plex.tv, and reaches the one it finds; saves the Plex
// server's settings, which it tests by asking the server for its identity;
// and syncs the server's libraries. After the wizard's last step, the
// same account signs in again, Seerr has logged no error since the
// server was saved, and a wrong token is refused. The sign-in starts
// Seerr's jobs before the server is set, so a five-minute Plex scan in
// between fails for want of an address: Seerr's own order, not counted.
func TestPlexSignIn(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	f := startFakes(tb, e, image, isolated(tb, e))
	s := startTrusting(tb, e, image, f)
	checks := harness.NewChecks(tb)

	var me struct {
		ID    int    `json:"id"`
		Email string `json:"email"`
	}
	a := send(tb, s.C, http.MethodPost, "/api/v1/auth/plex", nil, map[string]string{"authToken": f.PlexToken}, http.StatusOK, nil)
	cookie := map[string]string{"Cookie": sessionCookie(tb, &a)}
	// The sign-in's answer leaves the email out; the session's user has it
	send(tb, s.C, http.MethodGet, "/api/v1/auth/me", cookie, nil, http.StatusOK, &me)
	checks.True("the Plex account becomes user 1", me.ID == 1 && me.Email == plexEmail, me.Email)

	var servers []plexDevice
	send(tb, s.C, http.MethodGet, "/api/v1/settings/plex/devices/servers", cookie, nil, http.StatusOK, &servers)
	reached := slices.ContainsFunc(servers, func(d plexDevice) bool {
		return d.ClientIdentifier == plexMachineID && len(d.Connection) == 1 &&
			d.Connection[0].URI == "http://plex:32400" && d.Connection[0].Status == http.StatusOK
	})
	checks.True("plex.tv lists the account's server, which Seerr reaches", reached, "")

	var plex struct {
		MachineID string `json:"machineId"`
	}
	send(tb, s.C, http.MethodPost, "/api/v1/settings/plex", cookie,
		map[string]any{"ip": "plex", "port": plexPort, "useSsl": false}, http.StatusOK, &plex)
	// Plex's sign-in started Seerr's jobs before the server was set, and a
	// five-minute scan in between fails for want of its address: errors
	// count from here
	saved := seerrNow(tb, s)
	harness.Equal(checks, "the Plex settings test saves the server's identity", plexMachineID, plex.MachineID)
	var libs []library
	send(tb, s.C, http.MethodPost, "/api/v1/settings/plex/library/sync", cookie, nil, http.StatusOK, &libs)
	harness.Equal(checks, "the libraries' sync lists the server's libraries", "Films", names(libs))
	send(tb, s.C, http.MethodPost, "/api/v1/settings/initialize", cookie, nil, http.StatusOK, nil)

	send(tb, s.C, http.MethodPost, "/api/v1/auth/plex", nil, map[string]string{"authToken": f.PlexToken}, http.StatusOK, &me)
	harness.Equal(checks, "the Plex account signs in again as user 1", 1, me.ID)
	noErrorsSince(tb, s, saved)
	wrong, err := inHTTP(tb.Context(), s.C, http.MethodPost, loopbackOrigin+"/api/v1/auth/plex",
		map[string]string{"Content-Type": "application/json"}, `{"authToken":"not-the-token"}`)
	checks.True("a wrong Plex token is refused", err == nil && wrong.Status == http.StatusInternalServerError,
		errString(err)+" "+harness.Clip(wrong.Body))

	for _, call := range []string{
		`plex.tv "GET /users/account.json" 200`, `plex.tv "GET /users/account.json" 401`, `plex.tv "GET /api/resources" 200`,
		`plex "GET /" 200`, `plex "GET /library/sections" 200`,
	} {
		f.saw(tb, call)
	}
	harness.Equal(checks, "the fakes answered every call", "none", none(f.unanswered(tb)))
}

// TestAvatarProxy is a Jellyfin user's picture through Seerr: the
// user's sign-in has Seerr check the picture at the fake Jellyfin, and
// /avatarproxy/<their Jellyfin id> then serves it, as Jellyfin gave it,
// from the copy Seerr keeps under /config/cache/images/avatar.
func TestAvatarProxy(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s, _ := startOnFakes(tb, e, image)
	f := s.fakes
	signedIn := map[string]any{"username": f.JellyfinUser, "password": f.JellyfinPassword}
	send(tb, s.C, http.MethodPost, "/api/v1/auth/jellyfin", nil, signedIn, http.StatusOK, nil)
	checks := harness.NewChecks(tb)

	pic, err := s.get(tb.Context(), "/avatarproxy/"+jellyfinUserID)
	checks.True("/avatarproxy serves the user's picture, a PNG", err == nil && pic.Status == http.StatusOK &&
		pic.Type == "image/png" && hasMagic(pic.Body, pngMagic), pic.Type+" "+errString(err))
	f.saw(tb, `jellyfin "GET /UserImage" 200`)
	cached := cachedFiles(tb, s, "avatar")
	checks.True("Seerr keeps the picture under /config/cache/images/avatar",
		slices.ContainsFunc(cached, func(p string) bool { return strings.HasSuffix(p, ".png") }), none(cached))
	noErrors(tb, s)
}

// The first bytes of a JPEG file and of a PNG one.
var (
	jpegMagic = []byte{0xff, 0xd8, 0xff}
	pngMagic  = []byte("\x89PNG\r\n\x1a\n")
)

// hasMagic reports whether body, an image's answer in base64 as inHTTP
// gives it, begins with magic.
func hasMagic(body string, magic []byte) bool {
	b, err := base64.StdEncoding.DecodeString(body)
	return err == nil && bytes.HasPrefix(b, magic)
}

// cachedFilesCode is Node that prints, one a line, every file under the
// directory process.argv[1] names, and nothing when it is not there.
const cachedFilesCode = `const fs = require('node:fs');
const dir = process.argv[1];
if (fs.existsSync(dir)) {
  for (const e of fs.readdirSync(dir, { recursive: true, withFileTypes: true })) {
    if (e.isFile()) console.log(require('node:path').join(e.parentPath, e.name));
  }
}
`

// cachedFiles are the files Seerr's image proxy kind keeps under
// /config/cache/images/<kind>.
func cachedFiles(tb testing.TB, s *seerr, kind string) []string {
	tb.Helper()
	out, err := inNode(tb.Context(), s.C, "", cachedFilesCode, configDir+"/cache/images/"+kind)
	if err != nil {
		tb.Fatal(err)
	}
	return lines(out)
}
