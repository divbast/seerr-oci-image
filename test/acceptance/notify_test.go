// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// What Seerr's test notification says (server/routes/settings/notifications.ts,
// in English): its subject, and the words of its message that no agent
// escapes or breaks, Telegram's MarkdownV2 included.
const (
	testSubject = "Test Notification"
	testMessage = "Are we coming in clear"
)

// gotDir is where a Seerr that trusts the fakes sees what their
// receivers kept: their FAKES_DIR's got/, under certsDir.
const gotDir = certsDir + "/got"

// readFileCode is Node that prints the file process.argv[1] names.
const readFileCode = `process.stdout.write(require('node:fs').readFileSync(process.argv[1], 'utf8'))`

// kept reads the fakes' record name, gotDir/<name>.json, into v, from
// inside s.
func kept(tb testing.TB, s *seerr, name string, v any) {
	tb.Helper()
	out, err := inNode(tb.Context(), s.C, "", readFileCode, gotDir+"/"+name+".json")
	if err != nil {
		tb.Fatal(err)
	}
	if err = json.Unmarshal([]byte(out), v); err != nil {
		tb.Fatalf("the fakes' %s: %v: %s", name, err, harness.Clip(out))
	}
}

// received is what a fake service kept of a notification, as
// test/acceptance/fakes writes it.
type received struct {
	Path    string            `json:"path"`
	Query   string            `json:"query"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

// agentCase is one of Seerr's notification agents: the settings its test
// send takes, and what its fake must have got, each a part of the
// request it kept and what that part must say (a body must hold each of
// its wants; any other part must be exactly its want).
type agentCase struct {
	name     string
	settings map[string]any
	wants    func(got received) []want
}

// want is one thing a fake must have got.
type want struct {
	what, got, is string
	// holds is set when got must hold is, rather than be it
	holds bool
}

// in is a want that got, a body, holds each of parts.
func in(got string, parts ...string) []want {
	out := make([]want, 0, len(parts))
	for _, p := range parts {
		out = append(out, want{what: "the body holds " + p, got: got, is: p, holds: true})
	}
	return out
}

// agentCases are the agents that post over HTTP, with a token each,
// which tb's redactor hides.
func agentCases(r *redactor) []agentCase {
	tok := secret(r)
	subject, message := `"title":"`+testSubject+`"`, testMessage
	payload := `{"notification_type":"{{notification_type}}","subject":"{{subject}}","message":"{{message}}"}`
	return []agentCase{
		{"webhook", map[string]any{"enabled": true, "options": map[string]any{
			"webhookUrl": "http://webhook/divbast", "authHeader": "Bearer " + tok, "jsonPayload": payload,
		}}, func(g received) []want {
			return []want{
				{what: "Authorization", got: g.Headers["authorization"], is: "Bearer " + tok},
				{what: "the body", got: g.Body, is: `{"notification_type":"TEST_NOTIFICATION","subject":"` + testSubject +
					`","message":"Check check, 1, 2, 3. Are we coming in clear?"}`},
			}
		}},
		{"ntfy", map[string]any{"enabled": true, "options": map[string]any{
			"url": "https://ntfy.sh", "topic": "divbast", "authMethodToken": true, "token": tok,
		}}, func(g received) []want {
			return append([]want{{what: "Authorization", got: g.Headers["authorization"], is: "Bearer " + tok}},
				in(g.Body, `"topic":"divbast"`, subject, message)...)
		}},
		{
			"gotify",
			map[string]any{"enabled": true, "options": map[string]any{"url": "http://gotify", "token": tok, "priority": 5}},
			func(g received) []want {
				return append([]want{{what: "the query", got: g.Query, is: "token=" + tok}}, in(g.Body, subject, `"priority":5`, message)...)
			},
		},
		{"discord", map[string]any{"enabled": true, "options": map[string]any{
			"webhookUrl": "https://discord.com/api/webhooks/990/" + tok, "botUsername": "divbast",
		}}, func(g received) []want {
			return append([]want{{what: "the path", got: g.Path, is: "/api/webhooks/990/" + tok}},
				in(g.Body, `"username":"divbast"`, subject, message)...)
		}},
		{
			"slack",
			map[string]any{"enabled": true, "options": map[string]any{"webhookUrl": "https://hooks.slack.com/services/T0/B0/" + tok}},
			func(g received) []want {
				return append([]want{{what: "the path", got: g.Path, is: "/services/T0/B0/" + tok}},
					in(g.Body, `"text":"`+testSubject+`"`, message)...)
			},
		},
		{
			"pushover",
			map[string]any{"enabled": true, "options": map[string]any{"accessToken": tok, "userToken": "u" + tok}},
			func(g received) []want {
				return in(g.Body, `"token":"`+tok+`"`, `"user":"u`+tok+`"`, subject, message)
			},
		},
		{
			"pushbullet",
			map[string]any{"enabled": true, "options": map[string]any{"accessToken": tok}},
			func(g received) []want {
				return append([]want{{what: "Access-Token", got: g.Headers["access-token"], is: tok}}, in(g.Body, subject, message)...)
			},
		},
		{
			"telegram",
			map[string]any{"enabled": true, "options": map[string]any{"botAPI": tok, "chatId": "990"}},
			func(g received) []want {
				return append([]want{{what: "the path", got: g.Path, is: "/bot" + tok + "/sendMessage"}},
					in(g.Body, `"chat_id":"990"`, message)...)
			},
		},
	}
}

// testSend sends agent's test notification with settings, and checks
// Seerr says it was sent, and the agent's fake got it.
func testSend(r *redactor, s *seerr, agent string, settings any) {
	r.Helper()
	s.api(r, http.MethodPost, "/api/v1/settings/notifications/"+agent+"/test", settings, http.StatusNoContent, nil)
	s.fakes.saw(r, agent+" got a notification")
}

// TestNotifyEachAgent sends each of Seerr's notification agents' test
// notification, as its settings page's Test button does, to its fake on
// Seerr's network: Discord, Slack, ntfy, Pushover, Pushbullet and
// Telegram over HTTPS, Gotify and a webhook over HTTP, email over SMTP
// with STARTTLS, first plain, then encrypted with PGP to the user's key,
// and web push to a subscription registered as a browser does. Each fake
// must have got the test notification, with the settings' token where
// the service takes it. LunaSea has no agent in this Seerr: it was taken
// out, and a settings migration (server/lib/settings/migrations/
// 0006_remove_lunasea.ts) drops its settings, so its test route is
// gone.
func TestNotifyEachAgent(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	tb := redacting(t)
	s, _ := startOnFakes(tb, e, image)
	checks := harness.NewChecks(tb)

	for _, a := range agentCases(tb) {
		testSend(tb, s, a.name, a.settings)
		var g received
		kept(tb, s, a.name, &g)
		for _, w := range a.wants(g) {
			ok := w.got == w.is
			if w.holds {
				ok = strings.Contains(w.got, w.is)
			}
			checks.True(a.name+": "+w.what, ok, harness.Clip(w.got))
		}
	}
	notifyEmail(tb, s)
	notifyWebPush(tb, s)

	lunasea, err := inHTTP(tb.Context(), s.C, http.MethodPost, loopbackOrigin+"/api/v1/settings/notifications/lunasea/test",
		map[string]string{"X-Api-Key": s.key, "Content-Type": "application/json"}, `{"enabled":true,"options":{"webhookUrl":"http://webhook/divbast"}}`)
	checks.True("LunaSea's test route is gone: 404", err == nil && lunasea.Status == http.StatusNotFound,
		errString(err)+" "+harness.Clip(lunasea.Body))
	noErrors(tb, s)
	harness.Equal(checks, "the fakes answered every call", "none", none(s.fakes.unanswered(tb)))
}

// emailSettings are the email agent's, for the fake SMTP server, with
// STARTTLS required, and verified against the fakes' CA, which Seerr
// trusts.
var emailSettings = map[string]any{"enabled": true, "options": map[string]any{
	"emailFrom": "seerr@example.test", "senderName": "Seerr", "smtpHost": "smtp", "smtpPort": 587,
	"secure": false, "ignoreTls": false, "requireTls": true, "allowSelfSigned": false,
}}

// mailed is what the fake SMTP server kept of a mail.
type mailed struct {
	From string   `json:"from"`
	To   []string `json:"to"`
	TLS  bool     `json:"tls"`
	Data string   `json:"data"`
}

// unfolded is text with quoted-printable's soft line breaks taken out,
// so that a phrase a mail's HTML part breaks across lines reads whole.
func unfolded(text string) string {
	return strings.NewReplacer("=\r\n", "", "=\n", "").Replace(text)
}

// pgpKeyCode is Node that makes an OpenPGP key pair for process.argv[1]'s
// address with the image's own openpgp, Seerr's, and prints it as JSON.
const pgpKeyCode = `const openpgp = require('/app/node_modules/openpgp');
openpgp.generateKey({ userIDs: [{ email: process.argv[1] }], format: 'armored' })
  .then(({ privateKey, publicKey }) => process.stdout.write(JSON.stringify({ privateKey, publicKey })));
`

// pgpDecryptCode is Node that decrypts the PGP message in a mail, on
// stdin as JSON with the private key, and prints what it holds.
const pgpDecryptCode = `const openpgp = require('/app/node_modules/openpgp');
const chunks = [];
process.stdin.on('data', (d) => chunks.push(d));
process.stdin.on('end', async () => {
  const { mail, privateKey } = JSON.parse(Buffer.concat(chunks).toString());
  const armored = mail.match(/-----BEGIN PGP MESSAGE-----[\s\S]*?-----END PGP MESSAGE-----/);
  if (!armored) { console.error('no PGP message in the mail'); process.exit(1); }
  const { data } = await openpgp.decrypt({
    message: await openpgp.readMessage({ armoredMessage: armored[0] }),
    decryptionKeys: await openpgp.readPrivateKey({ armoredKey: privateKey }),
  });
  process.stdout.write(data);
});
`

// notifyEmail sends the email agent's test notification, which goes to
// the user who asks, user 1, over SMTP after STARTTLS: first in the open,
// then, once the user's settings hold a PGP public key, encrypted to it,
// which only the matching private key opens. The key pair is made for
// this test, by the openpgp Seerr ships, which also decrypts: no OpenPGP
// is in Go's standard library, which the fakes keep to.
func notifyEmail(r *redactor, s *seerr) {
	r.Helper()
	checks := harness.NewChecks(r)
	const user = "admin@example.test"
	// test-email/subject.pug adds the application's title
	subject := regexp.MustCompile(`(?m)^Subject: ` + testSubject + ` \[Seerr\]\r?$`)

	s.api(r, http.MethodPost, "/api/v1/settings/notifications/email/test", emailSettings, http.StatusNoContent, nil)
	s.fakes.saw(r, "smtp got mail 1")
	var plain mailed
	kept(r, s, "mail-1", &plain)
	checks.True("email: sent over TLS, from the sender to user 1",
		plain.TLS && plain.From == "seerr@example.test" && strings.Join(plain.To, ",") == user, jsonOf(r, plain.To))
	checks.True("email: the subject is the test's", subject.MatchString(plain.Data), "")
	checks.True("email: the message is the test's", strings.Contains(unfolded(plain.Data), testMessage), harness.Clip(plain.Data))

	out, err := inNode(r.Context(), s.C, "", pgpKeyCode, user)
	if err != nil {
		r.Fatal(err)
	}
	var key struct{ PrivateKey, PublicKey string }
	if err = json.Unmarshal([]byte(out), &key); err != nil {
		r.Fatalf("the PGP key pair: %v", err)
	}
	r.hide(key.PrivateKey)
	s.api(r, http.MethodPost, "/api/v1/user/1/settings/notifications", map[string]any{"pgpKey": key.PublicKey}, http.StatusOK, nil)
	s.api(r, http.MethodPost, "/api/v1/settings/notifications/email/test", emailSettings, http.StatusNoContent, nil)
	s.fakes.saw(r, "smtp got mail 2")
	var sealed mailed
	kept(r, s, "mail-2", &sealed)
	checks.True("email with PGP: sent over TLS to user 1", sealed.TLS && strings.Join(sealed.To, ",") == user, "")
	checks.True("email with PGP: the message is PGP/MIME, and the test's words are not in the open",
		strings.Contains(sealed.Data, "multipart/encrypted") && strings.Contains(sealed.Data, "-----BEGIN PGP MESSAGE-----") &&
			!strings.Contains(unfolded(sealed.Data), testMessage), harness.Clip(sealed.Data))
	opened, err := inNode(r.Context(), s.C, jsonOf(r, map[string]string{"mail": sealed.Data, "privateKey": key.PrivateKey}), pgpDecryptCode)
	// The subject stays in the mail's own headers; what is sealed is the body
	checks.True("email with PGP: the subject is the test's", subject.MatchString(sealed.Data), "")
	checks.True("email with PGP: the user's private key opens it, to the test's message",
		err == nil && strings.Contains(unfolded(opened), testMessage), errString(err)+" "+harness.Clip(opened))
}

// pushed is what the fake push service kept of a message.
type pushed struct {
	VAPIDKey      string `json:"vapidKey"`
	Audience      string `json:"audience"`
	Subject       string `json:"subject"`
	VAPIDVerified bool   `json:"vapidVerified"`
	Payload       string `json:"payload"`
	Error         string `json:"error"`
}

// vapidKeyCode is Node that prints the VAPID public key in Seerr's
// settings.json, process.argv[1].
const vapidKeyCode = `process.stdout.write(JSON.parse(require('node:fs').readFileSync(process.argv[1], 'utf8')).vapidPublic ?? '')`

// notifyWebPush registers the fakes' push subscription for user 1, as
// the browser does when they turn web push on, and sends the web push
// agent's test notification: the fake push service must get it signed
// with the VAPID key Seerr made at its first start, for its origin, and
// decrypt it to the test notification.
func notifyWebPush(r *redactor, s *seerr) {
	r.Helper()
	checks := harness.NewChecks(r)
	out, err := inNode(r.Context(), s.C, "", readFileCode, certsDir+"/push.json")
	if err != nil {
		r.Fatal(err)
	}
	var sub struct{ Endpoint, P256dh, Auth string }
	if err = json.Unmarshal([]byte(out), &sub); err != nil {
		r.Fatalf("the fakes' push.json: %v", err)
	}
	s.api(r, http.MethodPost, "/api/v1/user/registerPushSubscription", map[string]string{
		"endpoint": sub.Endpoint, "p256dh": sub.P256dh, "auth": sub.Auth, "userAgent": "divbast acceptance",
	}, http.StatusNoContent, nil)
	testSend(r, s, "webpush", map[string]any{"enabled": true, "options": map[string]any{}})

	var public struct {
		VAPIDPublic string `json:"vapidPublic"`
	}
	s.api(r, http.MethodGet, "/api/v1/settings/public", nil, http.StatusOK, &public)
	saved, err := inNode(r.Context(), s.C, "", vapidKeyCode, settingsJSON)
	if err != nil {
		r.Fatal(err)
	}
	var got pushed
	kept(r, s, "webpush", &got)
	checks.True("web push: the VAPID key is the one Seerr saved at its first start, and publishes",
		got.VAPIDKey != "" && got.VAPIDKey == public.VAPIDPublic && got.VAPIDKey == saved, got.VAPIDKey)
	checks.True("web push: its signature verifies, for the push service's origin, from user 1",
		got.VAPIDVerified && got.Audience == "https://updates.push.services.mozilla.com" && got.Subject == "mailto:admin@example.test",
		got.Audience+" "+got.Subject)
	var msg struct {
		NotificationType string `json:"notificationType"`
		Subject          string `json:"subject"`
		Message          string `json:"message"`
	}
	err = json.Unmarshal([]byte(got.Payload), &msg)
	checks.True("web push: it decrypts to the test notification", err == nil && msg.NotificationType == "TEST_NOTIFICATION" &&
		msg.Subject == testSubject && strings.Contains(msg.Message, testMessage), got.Error+" "+harness.Clip(got.Payload))
}
