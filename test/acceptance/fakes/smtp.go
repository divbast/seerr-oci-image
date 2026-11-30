// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/textproto"
	"strconv"
	"strings"
)

// smtpPort is the SMTP server's: submission's, which Seerr's email
// settings default to.
const smtpPort = 587

// smtpHost is the name the SMTP server greets as, and the certificate
// it offers on STARTTLS covers.
const smtpHost = "smtp"

// mail is what the SMTP server keeps of a mail: who sent it to whom,
// whether the session had turned to TLS first, and the message as it
// came, its dots unstuffed and each line ending LF alone.
type mail struct {
	From string   `json:"from"`
	To   []string `json:"to"`
	TLS  bool     `json:"tls"`
	Data string   `json:"data"`
}

// serveSMTP serves SMTP on ln with STARTTLS, by config, keeping each
// mail in in as gotDir/mail-<n>.json, n counting from 1. It takes no mail
// before STARTTLS, so a mail it keeps came over TLS.
func serveSMTP(ln net.Listener, in *inbox, config *tls.Config) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go func() {
			if err := smtpSession(conn, in, config); err != nil && !errors.Is(err, io.EOF) {
				log.Printf("smtp: %v", err)
			}
		}()
	}
}

// smtpSession is one client's session on conn: EHLO, STARTTLS, then any
// number of MAIL, RCPT and DATA, until QUIT.
func smtpSession(conn net.Conn, in *inbox, config *tls.Config) error {
	defer func() { _ = conn.Close() }() // the session is over either way
	text := textproto.NewConn(conn)
	secure := false
	var m mail
	reply := func(code int, msg string) error { return text.PrintfLine("%d %s", code, msg) }
	if err := reply(220, smtpHost+" ESMTP divbast fake"); err != nil {
		return err
	}
	for {
		line, err := text.ReadLine()
		if err != nil {
			return err
		}
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			ext := "STARTTLS"
			if secure {
				ext = "8BITMIME"
			}
			err = text.PrintfLine("250-%s\r\n250 %s", smtpHost, ext)
		case "STARTTLS":
			if secure {
				err = reply(503, "already in TLS")
				break
			}
			if rerr := reply(220, "ready to start TLS"); rerr != nil {
				return rerr
			}
			tlsConn := tls.Server(conn, config)
			if herr := tlsConn.HandshakeContext(context.Background()); herr != nil {
				return fmt.Errorf("STARTTLS: %w", herr)
			}
			conn, text, secure, m = tlsConn, textproto.NewConn(tlsConn), true, mail{}
		case "MAIL":
			if !secure {
				err = reply(530, "issue STARTTLS first")
				break
			}
			m = mail{From: addr(arg), TLS: true}
			err = reply(250, "ok")
		case "RCPT":
			m.To = append(m.To, addr(arg))
			err = reply(250, "ok")
		case "DATA":
			if m.From == "" || len(m.To) == 0 {
				err = reply(503, "MAIL and RCPT first")
				break
			}
			if rerr := reply(354, "end with a dot"); rerr != nil {
				return rerr
			}
			var data []byte
			if data, err = text.ReadDotBytes(); err != nil {
				return err
			}
			m.Data = string(data)
			n := in.mails.Add(1)
			if kerr := in.keep(fmt.Sprintf("mail-%d", n), m); kerr != nil {
				return kerr
			}
			log.Print("smtp got mail " + strconv.FormatInt(n, 10))
			m = mail{}
			err = reply(250, "queued")
		case "RSET":
			m = mail{}
			err = reply(250, "ok")
		case "NOOP":
			err = reply(250, "ok")
		case "QUIT":
			_ = reply(221, "bye") // the client is leaving either way
			return nil
		default:
			err = reply(502, "not implemented")
		}
		if err != nil {
			return err
		}
	}
}

// addr is the address in a MAIL or RCPT argument, `FROM:<a@b> …`.
func addr(arg string) string {
	_, rest, _ := strings.Cut(arg, "<")
	a, _, _ := strings.Cut(rest, ">")
	return a
}
