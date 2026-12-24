package mail

import (
	"bufio"
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSMTPConfigurationFailsClosed(t *testing.T) {
	for _, s := range []Sender{
		{Address: "mail.example:25", From: "noreply@example.test", Mode: "loopback"},
		{Address: "localhost:25", From: "noreply@example.test", Mode: "loopback"},
		{Address: "127.0.0.1:25", From: "noreply@example.test", Mode: "insecure"},
		{Address: "127.0.0.1:25", From: "x@example.test\r\nBcc:evil@example.test", Mode: "starttls"},
		{Address: "127.0.0.1:25", From: "noreply@example.test", Mode: "loopback", Username: "x", Password: "y"},
		{Address: "mail.example:465", From: "noreply@example.test", Mode: "implicit", Username: "x"},
	} {
		if s.Validate() == nil {
			t.Fatal("unsafe SMTP config accepted", s.Mode)
		}
	}
}
func fixtureSMTP(t *testing.T, mode string) (*Sender, <-chan string) {
	t.Helper()
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { listener.Close() })
	got := make(chan string, 1)
	go func() {
		c, e := listener.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		reader := bufio.NewReader(c)
		_, _ = c.Write([]byte("220 fixture ESMTP\r\n"))
		text := ""
		for {
			line, e := reader.ReadString('\n')
			if e != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "EHLO"):
				_, _ = c.Write([]byte("250-fixture\r\n250 8BITMIME\r\n"))
			case strings.HasPrefix(line, "MAIL"), strings.HasPrefix(line, "RCPT"):
				_, _ = c.Write([]byte("250 OK\r\n"))
			case strings.HasPrefix(line, "DATA"):
				_, _ = c.Write([]byte("354 Continue\r\n"))
				for {
					line, e := reader.ReadString('\n')
					if e != nil {
						return
					}
					if line == ".\r\n" {
						break
					}
					text += line
				}
				got <- text
				_, _ = c.Write([]byte("250 Queued\r\n"))
			case strings.HasPrefix(line, "QUIT"):
				_, _ = c.Write([]byte("221 Bye\r\n"))
				return
			default:
				_, _ = c.Write([]byte("500 unsupported\r\n"))
			}
		}
	}()
	return &Sender{Address: listener.Addr().String(), From: "noreply@example.test", Mode: mode}, got
}
func TestSMTPRealProtocolAndNoHeaderInjection(t *testing.T) {
	s, got := fixtureSMTP(t, "loopback")
	if e := s.Send(context.Background(), "user@example.test", "Strata invitation", "Open https://strata.test/#invite/example\nOnly once."); e != nil {
		t.Fatal(e)
	}
	select {
	case text := <-got:
		if !strings.Contains(text, "To: user@example.test") || !strings.Contains(text, "Only once.") {
			t.Fatal("message incomplete")
		}
	case <-time.After(time.Second):
		t.Fatal("no email")
	}
	if e := s.Send(context.Background(), "user@example.test\r\nBcc:evil@example.test", "x", "body"); e == nil {
		t.Fatal("header injection")
	}
}
func TestSMTPRefusesTLSStripping(t *testing.T) {
	s, _ := fixtureSMTP(t, "starttls")
	if e := s.Send(context.Background(), "user@example.test", "Title", "body"); e == nil {
		t.Fatal("plaintext fallback")
	}
}
func TestSMTPContextCancellation(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	go func() {
		c, e := l.Accept()
		if e == nil {
			defer c.Close()
			buf := make([]byte, 1)
			_, _ = c.Read(buf)
		}
	}()
	s := &Sender{Address: l.Addr().String(), From: "noreply@example.test", Mode: "loopback"}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	if e = s.Send(ctx, "user@example.test", "Title", "Body"); e == nil || time.Since(start) > time.Second {
		t.Fatal("SMTP ignored cancellation")
	}
}
