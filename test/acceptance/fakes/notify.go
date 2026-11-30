// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
)

// The names of the services Seerr's notification agents post to: those
// Seerr has written in (Pushover, Pushbullet, Telegram), and those a user
// pastes a URL of (a Discord or Slack webhook, ntfy.sh, a browser's push
// service), each served on httpsPort; and the servers a user runs (Gotify,
// a webhook receiver), served on notifyPort, and SMTP on smtpPort.
const (
	discordHost    = "discord.com"
	slackHost      = "hooks.slack.com"
	ntfyHost       = "ntfy.sh"
	pushoverHost   = "api.pushover.net"
	pushbulletHost = "api.pushbullet.com"
	telegramHost   = "api.telegram.org"
	pushHost       = "updates.push.services.mozilla.com"
	notifyPort     = 80
)

// gotDir is the directory under FAKES_DIR where the receivers keep what
// they got, one JSON file a notification, which a test reads.
const gotDir = "got"

// inbox keeps what the receivers got, in gotDir.
type inbox struct {
	root *os.Root
	// mails counts the mails the SMTP server got, which it names by.
	mails atomic.Int64
}

// newInbox makes gotDir in dir.
func newInbox(dir string) (*inbox, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if err := root.MkdirAll(gotDir, 0o755); err != nil {
		return nil, err
	}
	return &inbox{root: root}, nil
}

// keep writes v as JSON to gotDir/<name>.json, whole: a reader never sees
// half of it.
func (in *inbox) keep(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path.Join(gotDir, "."+name+".tmp")
	if err := in.root.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return in.root.Rename(tmp, path.Join(gotDir, name+".json"))
}

// request is what a receiver keeps of a notification it got: the
// request as it came, its body as text.
type request struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   string            `json:"query"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

// receiver answers a notification for agent at want, POST <path>, by
// keeping it in in, as gotDir/<agent>.json, and answering status with
// answer, as the service does. It prints `<agent> got a notification`, and
// nothing of the request, whose path or query may hold a token; or
// `<agent> unanswered "<method>"` to anything else.
func receiver(in *inbox, agent string, want func(path string) bool, status int, answer any) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !want(r.URL.Path) {
			log.Printf("%s unanswered %s", agent, strconv.Quote(r.Method))
			writeJSON(w, http.StatusNotFound, nil)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		got := request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Headers: map[string]string{}, Body: string(body)}
		for k := range r.Header {
			got.Headers[strings.ToLower(k)] = r.Header.Get(k)
		}
		if err = in.keep(agent, got); err != nil {
			log.Printf("%s: keeping a notification: %v", agent, err)
			http.Error(w, "", http.StatusInternalServerError)
			return
		}
		log.Printf("%s got a notification", agent)
		if s, ok := answer.(string); ok {
			w.WriteHeader(status)
			_, _ = fmt.Fprint(w, s) // a failed write is Seerr's to see
			return
		}
		writeJSON(w, status, answer)
	})
}

// prefixed is a receiver's want for any path under prefix.
func prefixed(prefix string) func(string) bool {
	return func(p string) bool { return strings.HasPrefix(p, prefix) }
}

// exactly is a receiver's want for the one path p.
func exactly(p string) func(string) bool {
	return func(q string) bool { return q == p }
}

// notifyHTTPS are the receivers served on httpsPort, by name: each answers
// as its service does to a message it accepts.
func notifyHTTPS(in *inbox) map[string]http.Handler {
	return map[string]http.Handler{
		discordHost: receiver(in, "discord", prefixed("/api/webhooks/"), http.StatusNoContent, nil),
		slackHost:   receiver(in, "slack", prefixed("/services/"), http.StatusOK, "ok"),
		ntfyHost:    receiver(in, "ntfy", exactly("/"), http.StatusOK, map[string]any{"id": "divbast", "event": "message"}),
		pushoverHost: receiver(in, "pushover", exactly("/1/messages.json"), http.StatusOK,
			map[string]any{"status": 1, "request": "divbast"}),
		pushbulletHost: receiver(in, "pushbullet", exactly("/v2/pushes"), http.StatusOK, map[string]any{"active": true}),
		telegramHost: receiver(in, "telegram", func(p string) bool { return strings.HasPrefix(p, "/bot") && strings.HasSuffix(p, "/sendMessage") },
			http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 1}}),
	}
}

// notifyHTTP are the receivers served on notifyPort, by name: Gotify's
// message API, and a webhook receiver at /divbast.
func notifyHTTP(in *inbox) map[string]http.Handler {
	return map[string]http.Handler{
		"gotify":  receiver(in, "gotify", exactly("/message"), http.StatusOK, map[string]any{"id": 1}),
		"webhook": receiver(in, "webhook", exactly("/divbast"), http.StatusOK, "ok"),
	}
}
