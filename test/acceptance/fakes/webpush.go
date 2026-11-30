// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"strconv"
	"strings"
)

// pushPath is the one subscription's path at pushHost.
const pushPath = "/wpush/v2/divbast"

// subscription is what a browser hands Seerr when it subscribes to push
// (PushSubscription.toJSON()): the push service's endpoint, and the
// browser's P-256 public key and authentication secret, base64url. The
// fakes write it to FAKES_DIR as push.json, for a test to register.
type subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

// pushService is a browser's push service, holding the one subscription:
// it decrypts each message, as only the browser could, and checks its
// VAPID signature.
type pushService struct {
	key  *ecdh.PrivateKey
	auth []byte
}

// newPushService makes a subscription's keys.
func newPushService() (*pushService, error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	auth := make([]byte, 16)
	if _, err = rand.Read(auth); err != nil {
		return nil, err
	}
	return &pushService{key: key, auth: auth}, nil
}

// subscription is p's, as a browser hands it over.
func (p *pushService) subscription() subscription {
	b64 := base64.RawURLEncoding.EncodeToString
	return subscription{Endpoint: "https://" + pushHost + pushPath, P256dh: b64(p.key.PublicKey().Bytes()), Auth: b64(p.auth)}
}

// pushed is what the push service keeps of a message: the VAPID public
// key, audience and subject the sender signed with, whether the signature
// verifies, and the message, decrypted; or why it could not be.
type pushed struct {
	VAPIDKey      string `json:"vapidKey"`
	Audience      string `json:"audience"`
	Subject       string `json:"subject"`
	VAPIDVerified bool   `json:"vapidVerified"`
	Payload       string `json:"payload"`
	Error         string `json:"error"`
}

// handler answers a message to the subscription with 201, as a push
// service does, keeping it in in as gotDir/webpush.json; one it cannot
// decrypt it keeps too, with the reason, and answers 400.
func (p *pushService) handler(in *inbox) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if route(r) != "POST "+pushPath {
			log.Printf("webpush unanswered %s", strconv.Quote(r.Method))
			writeJSON(w, http.StatusNotFound, nil)
			return
		}
		var got pushed
		body, err := io.ReadAll(io.LimitReader(r.Body, 8192))
		if err == nil {
			got.VAPIDKey, got.Audience, got.Subject, got.VAPIDVerified = vapid(r.Header.Get("Authorization"))
			if enc := r.Header.Get("Content-Encoding"); enc != "aes128gcm" {
				err = fmt.Errorf("Content-Encoding %q, not aes128gcm", enc)
			} else {
				var plain []byte
				plain, err = p.decrypt(body)
				got.Payload = string(plain)
			}
		}
		status := http.StatusCreated
		if err != nil {
			got.Error, status = err.Error(), http.StatusBadRequest
		}
		if kerr := in.keep("webpush", got); kerr != nil {
			log.Printf("webpush: keeping a message: %v", kerr)
		}
		log.Printf("webpush got a notification, answered %d", status)
		w.WriteHeader(status)
	})
}

// decrypt opens body, a message encrypted to the subscription as RFC 8291
// says, in the aes128gcm content coding of RFC 8188, in one record.
func (p *pushService) decrypt(body []byte) ([]byte, error) {
	const header = 16 + 4 + 1 // the salt, the record size and the key id's length
	if len(body) < header {
		return nil, errors.New("the message is shorter than its header")
	}
	salt, rs, idLen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if len(body) < header+idLen {
		return nil, errors.New("the message is shorter than its key id")
	}
	senderKey, records := body[header:header+idLen], body[header+idLen:]
	if uint64(len(records)) > uint64(rs) {
		return nil, fmt.Errorf("the message is %d bytes, more than its one record of %d", len(records), rs)
	}
	sender, err := ecdh.P256().NewPublicKey(senderKey)
	if err != nil {
		return nil, fmt.Errorf("the key id is not a P-256 public key: %w", err)
	}
	shared, err := p.key.ECDH(sender)
	if err != nil {
		return nil, err
	}
	info := append([]byte("WebPush: info\x00"), p.key.PublicKey().Bytes()...)
	ikm, err := hkdf.Key(sha256.New, shared, p.auth, string(append(info, senderKey...)), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, records, nil)
	if err != nil {
		return nil, fmt.Errorf("the record does not decrypt: %w", err)
	}
	// The last record ends with its delimiter, 2, then any zeros
	plain = []byte(strings.TrimRight(string(plain), "\x00"))
	if len(plain) == 0 || plain[len(plain)-1] != 2 {
		return nil, errors.New("the record does not end with the last record's delimiter")
	}
	return plain[:len(plain)-1], nil
}

// vapid reads an Authorization header of RFC 8292's scheme, `vapid
// t=<JWT>, k=<public key>`: the key, the JWT's audience and subject, and
// whether its ES256 signature verifies under the key.
func vapid(authorization string) (key, audience, subject string, verified bool) {
	rest, ok := strings.CutPrefix(authorization, "vapid ")
	if !ok {
		return "", "", "", false
	}
	var token string
	for part := range strings.SplitSeq(rest, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			token = v
		case "k":
			key = v
		}
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return key, "", "", false
	}
	var claims struct {
		Aud string `json:"aud"`
		Sub string `json:"sub"`
	}
	if b, err := base64.RawURLEncoding.DecodeString(parts[1]); err != nil || json.Unmarshal(b, &claims) != nil {
		return key, "", "", false
	}
	pubBytes, kerr := base64.RawURLEncoding.DecodeString(key)
	sig, serr := base64.RawURLEncoding.DecodeString(parts[2])
	if kerr != nil || serr != nil || len(sig) != 64 {
		return key, claims.Aud, claims.Sub, false
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pubBytes)
	if err != nil {
		return key, claims.Aud, claims.Sub, false
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
	return key, claims.Aud, claims.Sub, ecdsa.Verify(pub, digest[:], r, s)
}
