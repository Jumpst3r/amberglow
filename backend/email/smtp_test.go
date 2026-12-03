package email

import (
	"bufio"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"
)

// fakeSMTP is a minimal SMTP server: it accepts one message, or answers
// RCPT TO with rcptReply when set, and offers STARTTLS only if told to.
type fakeSMTP struct {
	addr      string
	rcptReply string
	data      chan string
}

func newFakeSMTP(t *testing.T, rcptReply string) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeSMTP{addr: ln.Addr().String(), rcptReply: rcptReply, data: make(chan string, 1)}
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		say := func(s string) { _, _ = io.WriteString(conn, s+"\r\n") }
		say("220 fake ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
				say("250 fake")
			case strings.HasPrefix(cmd, "MAIL FROM"):
				say("250 ok")
			case strings.HasPrefix(cmd, "RCPT TO"):
				if f.rcptReply != "" {
					say(f.rcptReply)
				} else {
					say("250 ok")
				}
			case cmd == "DATA":
				say("354 go ahead")
				var b strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if l == ".\r\n" {
						break
					}
					b.WriteString(l)
				}
				f.data <- b.String()
				say("250 queued")
			case cmd == "QUIT":
				say("221 bye")
				return
			default:
				say("502 unknown")
			}
		}
	}()
	return f
}

func (f *fakeSMTP) sender(security string) *smtpSender {
	host, port, _ := net.SplitHostPort(f.addr)
	return &smtpSender{host: host, port: port, security: security, from: "Amberglow <noreply@lab.example>", timeout: 5 * time.Second}
}

func TestSMTPDelivers(t *testing.T) {
	f := newFakeSMTP(t, "")
	m := Message{To: "reader@lab.example", Subject: "Your account is approved ✓", Text: "Welcome.", HTML: "<p>Welcome.</p>",
		Headers: map[string]string{"List-Unsubscribe": "<https://app.example/u>"}}
	if err := f.sender("none").Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	raw := <-f.data
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	subj, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if subj != m.Subject || msg.Header.Get("To") != m.To || msg.Header.Get("List-Unsubscribe") != "<https://app.example/u>" {
		t.Errorf("headers = %v (subject %q)", msg.Header, subj)
	}
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var types []string
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		body, _ := io.ReadAll(p) // quoted-printable is decoded by NextPart
		types = append(types, p.Header.Get("Content-Type")+"="+string(body))
	}
	if len(types) != 2 || !strings.Contains(types[0], "text/plain") || !strings.HasSuffix(types[0], "Welcome.") ||
		!strings.Contains(types[1], "text/html") || !strings.HasSuffix(types[1], "<p>Welcome.</p>") {
		t.Errorf("parts = %q", types)
	}
}

func TestSMTPRejectionIsPermanent(t *testing.T) {
	f := newFakeSMTP(t, "550 no such user")
	err := f.sender("none").Send(context.Background(), Message{To: "nobody@lab.example", Text: "x"})
	var se *SendError
	if !errors.As(err, &se) || !se.Permanent || se.Status != 550 {
		t.Errorf("err = %#v; want a permanent 550", err)
	}
}

func TestSMTPRefusesPlaintextWhenStartTLSWanted(t *testing.T) {
	f := newFakeSMTP(t, "")
	err := f.sender("starttls").Send(context.Background(), Message{To: "reader@lab.example", Text: "x"})
	var se *SendError
	if !errors.As(err, &se) || !se.Permanent || !strings.Contains(se.Body, "STARTTLS") {
		t.Errorf("err = %v; want a refusal to send without STARTTLS", err)
	}
	select {
	case <-f.data:
		t.Error("the message was sent in the clear")
	default:
	}
}

func TestBuildMIMERefusesHeaderInjection(t *testing.T) {
	_, err := buildMIME("a@b.example", Message{To: "x@y.example\r\nBcc: evil@z.example", Text: "x"}, time.Now())
	if err == nil {
		t.Error("a line break in a header was accepted")
	}
}

func TestSMTPFromEnv(t *testing.T) {
	t.Setenv("SMTP_HOST", "")
	if s, err := smtpFromEnv("a@b"); s != nil || err != nil {
		t.Errorf("no SMTP_HOST = %v, %v", s, err)
	}
	t.Setenv("SMTP_HOST", "mail.lab.example")
	if _, err := smtpFromEnv(""); err == nil {
		t.Error("SMTP without a From address accepted")
	}
	t.Setenv("SMTP_TLS", "tls")
	s, err := smtpFromEnv("a@b")
	if err != nil || s.(*smtpSender).port != "465" {
		t.Errorf("implicit TLS = %+v, %v; want port 465", s, err)
	}
	t.Setenv("SMTP_TLS", "bogus")
	if _, err := smtpFromEnv("a@b"); err == nil {
		t.Error("unknown SMTP_TLS accepted")
	}
}

func TestBareAddress(t *testing.T) {
	if got := bareAddress("Amberglow <noreply@lab.example>"); got != "noreply@lab.example" {
		t.Errorf("bareAddress = %q", got)
	}
	if got := bareAddress(" a@b "); got != "a@b" {
		t.Errorf("bareAddress = %q", got)
	}
}
