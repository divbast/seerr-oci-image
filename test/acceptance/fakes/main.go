// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command fakes is every server the acceptance suite's Seerr talks to,
// in one process, for a network with no route out: the services whose
// addresses Seerr has written in (TMDB's API and images, plex.tv, GitHub's
// API, and raw.githubusercontent.com, for the anime list), over HTTPS on
// 443, told apart by the name asked for; and the servers a user names in
// Seerr's settings (Jellyfin, Plex, Sonarr and Radarr), over plain HTTP,
// each on its own port, with Sonarr also over HTTPS on sonarrTLSPort.
//
// At its start it makes a certificate authority of its own, and with it a
// certificate for every name it answers to, and postgres, and writes them
// to the directory FAKES_DIR names: ca.pem, which Seerr trusts through
// NODE_EXTRA_CA_CERTS, and tls.crt and tls.key, which a test PostgreSQL
// serves with. Then it prints readyLine.
//
// It also takes every notification Seerr's agents send
// (server/lib/notifications/agents), as the services they send to:
// Discord, Slack, ntfy, Pushover, Pushbullet, Telegram and a browser's
// push service over HTTPS on 443, Gotify and a webhook receiver over HTTP
// on 80, and mail over SMTP with STARTTLS on 587. Each keeps what it got as a JSON file under
// FAKES_DIR/got, which a test reads (notify.go, smtp.go). The push
// service decrypts what it gets with a subscription whose keys it makes
// at its start and writes to FAKES_DIR as push.json (webpush.go).
//
// It prints a line for every request, `<service> "<method> <path>"
// <status>`, the query left out and the request quoted as Go quotes a
// string, or `<service> unanswered "<method> <path>"` for one it has no
// answer to, and a line for what a test checks was sent: the film or
// series a request adds to Radarr or Sonarr, and each notification, by
// its agent alone. It never prints a secret.
//
// Its secrets come from its environment: FAKES_JELLYFIN_USER and
// FAKES_JELLYFIN_PASSWORD, the Jellyfin administrator; FAKES_PLEX_TOKEN,
// the Plex account's token, which plex.tv and the Plex server take; and
// FAKES_ARR_KEY, Sonarr's and Radarr's API key.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"maps"
	"math/big"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// The ports of the servers a user names in Seerr's settings: each
// server's own default.
const (
	jellyfinPort  = 8096
	plexPort      = 32400
	sonarrPort    = 8989
	radarrPort    = 7878
	sonarrTLSPort = 9898
	httpsPort     = 443
)

// The names Seerr has written in, each served on httpsPort.
const (
	tmdbAPIHost   = "api.themoviedb.org"
	tmdbImageHost = "image.tmdb.org"
	plexTVHost    = "plex.tv"
	githubAPIHost = "api.github.com"
	rawGitHubHost = "raw.githubusercontent.com"
)

// readyLine is what the fakes print once the certificates are written and
// every server listens.
const readyLine = "fakes: serving"

// certNames are the names the certificate covers: those Seerr has written
// in, Sonarr's, for its HTTPS port, postgres, the name a test's
// PostgreSQL serves the same certificate under, the notification
// services', and the SMTP server's, for STARTTLS.
var certNames = []string{
	tmdbAPIHost, tmdbImageHost, plexTVHost, githubAPIHost, rawGitHubHost, "sonarr", "postgres",
	discordHost, slackHost, ntfyHost, pushoverHost, pushbulletHost, telegramHost, pushHost, smtpHost,
}

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatal("fakes: ", err)
	}
}

// run writes the certificates, starts every server, prints readyLine, and
// serves until one of them fails.
func run() error {
	dir := os.Getenv("FAKES_DIR")
	if dir == "" {
		return errors.New("FAKES_DIR names no directory to write the certificates to")
	}
	cert, err := writeCertificates(dir)
	if err != nil {
		return err
	}
	env := func(name string) string {
		v := os.Getenv(name)
		if v == "" {
			err = errors.Join(err, fmt.Errorf("%s is unset", name))
		}
		return v
	}
	jf := newJellyfin(env("FAKES_JELLYFIN_USER"), env("FAKES_JELLYFIN_PASSWORD"))
	token := env("FAKES_PLEX_TOKEN")
	key := env("FAKES_ARR_KEY")
	if err != nil {
		return err
	}
	in, err := newInbox(dir)
	if err != nil {
		return err
	}
	push, err := newPushService()
	if err != nil {
		return err
	}
	if werr := writeSubscription(dir, push.subscription()); werr != nil {
		return werr
	}
	sonarr := newArr("sonarr", key)
	byHost := map[string]http.Handler{
		tmdbAPIHost:   logged("tmdb", tmdbAPI()),
		tmdbImageHost: logged("tmdb-image", tmdbImages()),
		plexTVHost:    logged("plex.tv", plexTV(token)),
		githubAPIHost: logged("github", githubAPI()),
		rawGitHubHost: logged("raw.githubusercontent", rawGitHub()),
		"sonarr":      logged("sonarr-tls", sonarr),
		pushHost:      push.handler(in),
	}
	maps.Copy(byHost, notifyHTTPS(in))
	servers := map[int]http.Handler{
		jellyfinPort: logged("jellyfin", jf),
		plexPort:     logged("plex", plexServer(token)),
		sonarrPort:   logged("sonarr", sonarr),
		radarrPort:   logged("radarr", newArr("radarr", key)),
	}
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	errs := make(chan error, len(servers)+4)
	for port, h := range servers {
		go func() { errs <- serve(port, h, nil) }()
	}
	go func() { errs <- serve(httpsPort, hosts("https", byHost), tlsConfig) }()
	go func() { errs <- serve(notifyPort, hosts("http", notifyHTTP(in)), nil) }()
	go func() {
		ln, lerr := listen(smtpPort)
		if lerr == nil {
			lerr = serveSMTP(ln, in, tlsConfig)
		}
		errs <- lerr
	}()
	go func() { errs <- serve(sonarrTLSPort, logged("sonarr-tls", sonarr), tlsConfig) }()
	// A listener that failed to open says so at once
	select {
	case err = <-errs:
		return err
	case <-time.After(time.Second):
	}
	log.Print(readyLine)
	return <-errs
}

// listen listens on port, on every address.
func listen(port int) (net.Listener, error) {
	return (&net.ListenConfig{}).Listen(context.Background(), "tcp", fmt.Sprintf(":%d", port))
}

// serve serves h on port, over TLS with config when it is not nil.
func serve(port int, h http.Handler, config *tls.Config) error {
	ln, err := listen(port)
	if err != nil {
		return err
	}
	if config != nil {
		ln = tls.NewListener(ln, config)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(ln)
}

// hosts sends each request to the handler for the name it asks for, and
// answers 421 to a name it has none for, printing it under scheme.
func hosts(scheme string, byHost map[string]http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		h, ok := byHost[host]
		if !ok {
			log.Printf("%s unanswered %s", scheme, strconv.Quote(r.Method+" "+host+r.URL.Path))
			http.Error(w, "no such host here", http.StatusMisdirectedRequest)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// recorder is the status a handler wrote.
type recorder struct {
	http.ResponseWriter

	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// logged prints a line for each request h answers, as service, or an
// "unanswered" one for each it answers 404, the request quoted, so that
// nothing in it can break the line.
func logged(service string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		h.ServeHTTP(rec, r)
		if rec.status == http.StatusNotFound {
			log.Printf("%s unanswered %s", service, strconv.Quote(r.Method+" "+r.URL.Path))
			return
		}
		log.Printf("%s %s %d", service, strconv.Quote(r.Method+" "+r.URL.Path), rec.status)
	})
}

// writeCertificates makes a certificate authority and a certificate it
// signs for certNames, writes ca.pem, tls.crt and tls.key to dir, and
// returns the certificate.
func writeCertificates(dir string) (tls.Certificate, error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	ca := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "divbast acceptance test CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(48 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: certNames[0]},
		DNSNames:     certNames,
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(48 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	root, err := os.OpenRoot(dir)
	if err != nil {
		return tls.Certificate{}, err
	}
	defer func() { _ = root.Close() }() // every write was checked
	// The key last: a reader waits for it, and finds the rest there
	for _, f := range []struct {
		name string
		data []byte
		mode os.FileMode
	}{{"ca.pem", caPEM, 0o644}, {"tls.crt", certPEM, 0o644}, {"tls.key", keyPEM, 0o600}} {
		if werr := root.WriteFile(f.name, f.data, f.mode); werr != nil {
			return tls.Certificate{}, werr
		}
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}

// writeSubscription writes sub to dir as push.json, for a test to
// register with Seerr as a browser does.
func writeSubscription(dir string, sub subscription) error {
	b, err := json.Marshal(sub)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }() // the write was checked
	return root.WriteFile("push.json", b, 0o644)
}

// writeJSON answers status with v as JSON.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("writing an answer: %v", err)
	}
}

// route is a request's method and path, lower-cased, as a handler's
// switch matches it: the *arr APIs take any case.
func route(r *http.Request) string {
	return r.Method + " " + strings.ToLower(r.URL.Path)
}
