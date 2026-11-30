// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// kept reads what the receivers kept in dir as name, into v.
func kept(t *testing.T, dir, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, gotDir, name+".json")) //nolint:gosec // G304: a file this test's own temporary directory holds
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

// TestReceivers: a receiver keeps a notification it takes, with its
// path, query, headers and body, and answers as its service does; it
// takes nothing at another path, nor a GET.
func TestReceivers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	in, err := newInbox(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := notifyHTTP(in)["gotify"]
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/message?token=abc", strings.NewReader(`{"title":"t"}`))
	req.Header.Set("Content-Type", "application/json")
	if code, _ := status(h, req); code != http.StatusOK {
		t.Fatalf("a Gotify message: %d, want 200", code)
	}
	var got request
	kept(t, dir, "gotify", &got)
	if got.Path != "/message" || got.Query != "token=abc" || got.Body != `{"title":"t"}` || got.Headers["content-type"] != "application/json" {
		t.Errorf("kept %+v", got)
	}
	for _, r := range []*http.Request{
		httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/other", http.NoBody),
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/message", http.NoBody),
	} {
		if code, _ := status(h, r); code != http.StatusNotFound {
			t.Errorf("%s %s: %d, want 404", r.Method, r.URL.Path, code)
		}
	}
	tg := notifyHTTPS(in)[telegramHost]
	if code, body := status(tg, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/botTOKEN/sendMessage", strings.NewReader("{}"))); code != http.StatusOK ||
		!strings.Contains(body, `"ok":true`) {
		t.Errorf("a Telegram message: %d %s", code, body)
	}
}

// TestSMTP: the SMTP server refuses mail before STARTTLS, and after it
// keeps the mail, its sender, recipients and message, as sent over TLS.
func TestSMTP(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cert, err := writeCertificates(dir)
	if err != nil {
		t.Fatal(err)
	}
	in, err := newInbox(dir)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		_ = serveSMTP(ln, in, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	}()

	dial := func() *smtp.Client {
		conn, derr := (&net.Dialer{}).DialContext(context.Background(), "tcp", ln.Addr().String())
		if derr != nil {
			t.Fatal(derr)
		}
		c, derr := smtp.NewClient(conn, smtpHost)
		if derr != nil {
			t.Fatal(derr)
		}
		return c
	}
	plain := dial()
	if err = plain.Mail("a@example.test"); err == nil || !strings.HasPrefix(err.Error(), "530") {
		t.Errorf("MAIL before STARTTLS: %v, want 530", err)
	}
	_ = plain.Close()

	roots := x509.NewCertPool()
	ca, err := os.ReadFile(filepath.Join(dir, "ca.pem")) //nolint:gosec // G304: a file this test's own temporary directory holds
	if err != nil {
		t.Fatal(err)
	}
	roots.AppendCertsFromPEM(ca)
	c := dial()
	if err = c.StartTLS(&tls.Config{RootCAs: roots, ServerName: smtpHost, MinVersion: tls.VersionTLS12}); err != nil {
		t.Fatal(err)
	}
	if err = c.Mail("a@example.test"); err != nil {
		t.Fatal(err)
	}
	if err = c.Rcpt("b@example.test"); err != nil {
		t.Fatal(err)
	}
	w, err := c.Data()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte("Subject: s\r\n\r\n.a dotted line\r\n")); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if err = c.Quit(); err != nil {
		t.Fatal(err)
	}
	var m mail
	kept(t, dir, "mail-1", &m)
	if m.From != "a@example.test" || strings.Join(m.To, ",") != "b@example.test" || !m.TLS ||
		m.Data != "Subject: s\n\n.a dotted line\n" {
		t.Errorf("kept %+v", m)
	}
}

// encryptPush is what a sender does to plain for sub, as RFC 8291 says,
// in one aes128gcm record, under a key of its own.
func encryptPush(t *testing.T, sub subscription, plain []byte) []byte {
	t.Helper()
	uaPub, err := base64.RawURLEncoding.DecodeString(sub.P256dh)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := base64.RawURLEncoding.DecodeString(sub.Auth)
	if err != nil {
		t.Fatal(err)
	}
	ua, err := ecdh.P256().NewPublicKey(uaPub)
	if err != nil {
		t.Fatal(err)
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		t.Fatal(err)
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	asPub := as.PublicKey().Bytes()
	key := func(secret, salt []byte, info string, n int) []byte {
		k, kerr := hkdf.Key(sha256.New, secret, salt, info, n)
		if kerr != nil {
			t.Fatal(kerr)
		}
		return k
	}
	ikm := key(shared, auth, "WebPush: info\x00"+string(uaPub)+string(asPub), 32)
	block, err := aes.NewCipher(key(ikm, salt, "Content-Encoding: aes128gcm\x00", 16))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	out := binary.BigEndian.AppendUint32(append([]byte{}, salt...), 4096)
	out = append(append(out, 65), asPub...) // the key id: the sender's public key, uncompressed
	return gcm.Seal(out, key(ikm, salt, "Content-Encoding: nonce\x00", 12), append(append([]byte{}, plain...), 2), nil)
}

// vapidHeader is an Authorization header for aud and sub, signed with
// key: RFC 8292's, as web-push writes it.
func vapidHeader(t *testing.T, key *ecdsa.PrivateKey, aud, sub string) string {
	t.Helper()
	b64 := base64.RawURLEncoding.EncodeToString
	claims, err := json.Marshal(map[string]any{"aud": aud, "sub": sub, "exp": 9999999999})
	if err != nil {
		t.Fatal(err)
	}
	signed := b64([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64(claims)
	digest := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	pub, err := key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return "vapid t=" + signed + "." + b64(sig) + ", k=" + b64(pub)
}

// TestWebPush: the push service decrypts a message encrypted to its
// subscription and checks its VAPID signature, keeping both; it answers
// 400 to a message it cannot decrypt, and reads a signature by another
// key as not verified.
func TestWebPush(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	in, err := newInbox(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := newPushService()
	if err != nil {
		t.Fatal(err)
	}
	vapidKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h := p.handler(in)
	send := func(body []byte, authorization string) (int, pushed) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, pushPath, bytes.NewReader(body))
		req.Header.Set("Content-Encoding", "aes128gcm")
		req.Header.Set("Authorization", authorization)
		code, _ := status(h, req)
		var got pushed
		kept(t, dir, "webpush", &got)
		return code, got
	}
	aud := "https://" + pushHost
	body := encryptPush(t, p.subscription(), []byte(`{"subject":"s"}`))
	code, got := send(body, vapidHeader(t, vapidKey, aud, "mailto:a@example.test"))
	if code != http.StatusCreated || got.Payload != `{"subject":"s"}` || !got.VAPIDVerified || got.Audience != aud ||
		got.Subject != "mailto:a@example.test" || got.Error != "" {
		t.Errorf("a message: %d, kept %+v", code, got)
	}

	tampered := bytes.Clone(body)
	tampered[len(tampered)-1] ^= 1
	if code, got = send(tampered, vapidHeader(t, vapidKey, aud, "")); code != http.StatusBadRequest || got.Error == "" {
		t.Errorf("a tampered message: %d, kept %+v", code, got)
	}

	forged := vapidHeader(t, vapidKey, aud, "")
	otherPub, err := other.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	forged = forged[:strings.LastIndex(forged, "k=")+2] + base64.RawURLEncoding.EncodeToString(otherPub)
	if _, got = send(body, forged); got.VAPIDVerified {
		t.Error("a signature checked against another key verifies")
	}
}
