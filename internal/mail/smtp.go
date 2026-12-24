// Package mail delivers operator-configured identity email with verified TLS.
package mail

import (
	"context"
	"crypto/tls"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
)

type Sender struct{ Address, From, Username, Password, Mode string }

func FromEnvironment() (*Sender, error) {
	addr := os.Getenv("STRATA_SMTP_ADDR")
	if addr == "" {
		return nil, nil
	}
	s := &Sender{Address: addr, From: os.Getenv("STRATA_SMTP_FROM"), Username: os.Getenv("STRATA_SMTP_USER"), Mode: os.Getenv("STRATA_SMTP_TLS")}
	if s.Mode == "" {
		s.Mode = "starttls"
	}
	if p := os.Getenv("STRATA_SMTP_PASSWORD_FILE"); p != "" {
		info, e := os.Stat(p)
		if e != nil {
			return nil, fmt.Errorf("SMTP password file is unavailable")
		}
		if !info.Mode().IsRegular() || info.Size() > 8192 {
			return nil, fmt.Errorf("invalid SMTP password file")
		}
		raw, e := os.ReadFile(p)
		if e != nil {
			return nil, fmt.Errorf("cannot read SMTP password file")
		}
		s.Password = strings.TrimRight(string(raw), "\r\n")
	}
	if e := s.Validate(); e != nil {
		return nil, e
	}
	return s, nil
}
func (s *Sender) Validate() error {
	if s == nil {
		return nil
	}
	host, port, e := net.SplitHostPort(s.Address)
	if e != nil || host == "" || port == "" {
		return fmt.Errorf("STRATA_SMTP_ADDR must be host:port")
	}
	from, e := mail.ParseAddress(s.From)
	if e != nil || from.Address != s.From || strings.ContainsAny(s.From, "\r\n") {
		return fmt.Errorf("STRATA_SMTP_FROM must be one plain email address")
	}
	if s.Mode != "starttls" && s.Mode != "implicit" && s.Mode != "loopback" {
		return fmt.Errorf("SMTP TLS must be starttls, implicit or loopback")
	}
	if s.Mode == "loopback" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() || s.Username != "" || s.Password != "" {
			return fmt.Errorf("plaintext SMTP is restricted to a literal loopback IP without authentication")
		}
	}
	if (s.Username == "") != (s.Password == "") {
		return fmt.Errorf("SMTP credentials require both user and password file")
	}
	return nil
}
func (s *Sender) Send(ctx context.Context, to, subject, body string) error {
	if s == nil {
		return fmt.Errorf("SMTP not configured")
	}
	if e := s.Validate(); e != nil {
		return e
	}
	recipient, e := mail.ParseAddress(to)
	if e != nil || recipient.Address != to || strings.ContainsAny(to, "\r\n") {
		return fmt.Errorf("invalid email recipient")
	}
	if strings.ContainsAny(subject, "\r\n") || len(subject) > 180 || len(body) > 65536 {
		return fmt.Errorf("invalid email content")
	}
	host, _, _ := net.SplitHostPort(s.Address)
	bounded, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	conn, e := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(bounded, "tcp", s.Address)
	if e != nil {
		return fmt.Errorf("SMTP connection failed")
	}
	defer conn.Close()
	rawConn := conn
	stop := context.AfterFunc(bounded, func() { _ = rawConn.Close() })
	defer stop()
	if deadline, ok := bounded.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
	if s.Mode == "implicit" {
		secure := tls.Client(conn, tlsConfig)
		if e = secure.HandshakeContext(bounded); e != nil {
			return fmt.Errorf("SMTP TLS handshake failed")
		}
		conn = secure
	}
	client, e := smtp.NewClient(conn, host)
	if e != nil {
		return fmt.Errorf("SMTP greeting failed")
	}
	defer client.Close()
	if s.Mode == "starttls" {
		if e = client.StartTLS(tlsConfig); e != nil {
			return fmt.Errorf("SMTP requires verified STARTTLS")
		}
	}
	if s.Username != "" {
		if e = client.Auth(smtp.PlainAuth("", s.Username, s.Password, host)); e != nil {
			return fmt.Errorf("SMTP authentication failed")
		}
	}
	if e = client.Mail(s.From); e != nil {
		return fmt.Errorf("SMTP sender rejected")
	}
	if e = client.Rcpt(to); e != nil {
		return fmt.Errorf("SMTP recipient rejected")
	}
	writer, e := client.Data()
	if e != nil {
		return fmt.Errorf("SMTP DATA rejected")
	}
	text := strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n")
	_, e = fmt.Fprintf(writer, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s\r\n", s.From, to, mime.QEncoding.Encode("utf-8", subject), time.Now().UTC().Format(time.RFC1123Z), text)
	if e != nil {
		return fmt.Errorf("SMTP write failed")
	}
	if e = writer.Close(); e != nil {
		return fmt.Errorf("SMTP delivery not acknowledged")
	}
	// SMTP has acknowledged DATA; QUIT failure must not trigger a duplicate.
	_ = client.Quit()
	return nil
}
