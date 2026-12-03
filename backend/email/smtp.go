package email

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"time"
)

// SMTP configuration:
//
//	SMTP_HOST      the mail server; unset means no SMTP
//	SMTP_PORT      default 587 (starttls), 465 (tls) or 25 (none)
//	SMTP_USERNAME  with SMTP_PASSWORD, for servers that want a login
//	SMTP_PASSWORD
//	SMTP_TLS       starttls (default), tls (implicit, as on port 465), or
//	               none (a local relay such as Mailpit or Postfix)

type smtpSender struct {
	host, port string
	security   string
	user, pass string
	from       string
	timeout    time.Duration
	// tlsConfig is for tests; nil means the system's roots and host name.
	tlsConfig *tls.Config
}

// smtpFromEnv returns the configured SMTP sender, nil when SMTP_HOST is unset,
// or an error for a configuration that cannot work.
func smtpFromEnv(from string) (Sender, error) {
	host := strings.TrimSpace(os.Getenv("SMTP_HOST"))
	if host == "" {
		return nil, nil
	}
	if from == "" {
		return nil, errors.New("SMTP_HOST is set but EMAIL_SENDER_ADDRESS is not")
	}
	security := strings.ToLower(strings.TrimSpace(os.Getenv("SMTP_TLS")))
	if security == "" {
		security = "starttls"
	}
	port := strings.TrimSpace(os.Getenv("SMTP_PORT"))
	switch security {
	case "starttls":
		if port == "" {
			port = "587"
		}
	case "tls":
		if port == "" {
			port = "465"
		}
	case "none":
		if port == "" {
			port = "25"
		}
	default:
		return nil, fmt.Errorf("SMTP_TLS=%q: want starttls, tls or none", security)
	}
	return &smtpSender{
		host: host, port: port, security: security,
		user: os.Getenv("SMTP_USERNAME"), pass: os.Getenv("SMTP_PASSWORD"),
		from: from, timeout: 30 * time.Second,
	}, nil
}

func (s *smtpSender) tlsConf() *tls.Config {
	if s.tlsConfig != nil {
		return s.tlsConfig
	}
	return &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}
}

func (s *smtpSender) Send(ctx context.Context, m Message) error {
	msg, err := buildMIME(s.from, m, time.Now())
	if err != nil {
		return &SendError{Body: err.Error(), Permanent: true}
	}
	addr := net.JoinHostPort(s.host, s.port)
	deadline := time.Now().Add(s.timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	dialer := &net.Dialer{Deadline: deadline}
	var conn net.Conn
	if s.security == "tls" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, s.tlsConf())
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp: connecting to %s: %w", addr, err)
	}
	_ = conn.SetDeadline(deadline)
	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		conn.Close()
		return smtpError(err)
	}
	defer c.Close()
	if s.security == "starttls" {
		// Never fall back to plaintext: credentials and mail would cross the
		// network in the clear.
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return &SendError{Body: s.host + " does not offer STARTTLS (set SMTP_TLS=none for a local relay)", Permanent: true}
		}
		if err := c.StartTLS(s.tlsConf()); err != nil {
			return fmt.Errorf("smtp: STARTTLS: %w", err)
		}
	}
	if s.user != "" {
		if err := c.Auth(smtp.PlainAuth("", s.user, s.pass, s.host)); err != nil {
			return smtpError(err)
		}
	}
	if err := c.Mail(bareAddress(s.from)); err != nil {
		return smtpError(err)
	}
	if err := c.Rcpt(bareAddress(m.To)); err != nil {
		return smtpError(err)
	}
	w, err := c.Data()
	if err != nil {
		return smtpError(err)
	}
	if _, err := w.Write(msg); err != nil {
		return smtpError(err)
	}
	if err := w.Close(); err != nil {
		return smtpError(err)
	}
	return smtpError(c.Quit())
}

// smtpError turns a server reply into a SendError: 5xx cannot succeed by
// sending the same message again, 4xx can.
func smtpError(err error) error {
	if err == nil {
		return nil
	}
	var te *textproto.Error
	if errors.As(err, &te) {
		return &SendError{Status: te.Code, Body: te.Msg, Permanent: te.Code >= 500}
	}
	return err
}

// bareAddress is the address alone, for the envelope: "Name <a@b>" → "a@b".
func bareAddress(s string) string {
	if i := strings.LastIndexByte(s, '<'); i >= 0 {
		if j := strings.IndexByte(s[i:], '>'); j > 0 {
			return s[i+1 : i+j]
		}
	}
	return strings.TrimSpace(s)
}

// headerValue refuses a value that would start another header.
func headerValue(v string) (string, error) {
	if strings.ContainsAny(v, "\r\n") {
		return "", errors.New("header value contains a line break")
	}
	return v, nil
}

// buildMIME renders m as an RFC 5322 message: the plain text and, when there
// is one, the HTML as alternatives.
func buildMIME(from string, m Message, now time.Time) ([]byte, error) {
	var b bytes.Buffer
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	domain := bareAddress(from)
	if i := strings.LastIndexByte(domain, '@'); i >= 0 {
		domain = domain[i+1:]
	}
	headers := [][2]string{
		{"From", from},
		{"To", m.To},
		{"Subject", mime.QEncoding.Encode("utf-8", m.Subject)},
		{"Date", now.Format(time.RFC1123Z)},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
	}
	for k, v := range m.Headers {
		headers = append(headers, [2]string{k, v})
	}
	for _, h := range headers {
		k, err := headerValue(h[0])
		if err != nil {
			return nil, err
		}
		v, err := headerValue(h[1])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		b.WriteString(k + ": " + v + "\r\n")
	}

	if m.HTML == "" {
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
		if err := writeQP(&b, m.Text); err != nil {
			return nil, err
		}
		return b.Bytes(), nil
	}
	mw := multipart.NewWriter(&b)
	b.WriteString("Content-Type: multipart/alternative; boundary=" + strconv.Quote(mw.Boundary()) + "\r\n\r\n")
	for _, part := range []struct{ typ, body string }{{"text/plain", m.Text}, {"text/html", m.HTML}} {
		w, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.typ + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		qp := quotedprintable.NewWriter(w)
		if _, err := qp.Write([]byte(part.body)); err != nil {
			return nil, err
		}
		if err := qp.Close(); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func writeQP(b *bytes.Buffer, s string) error {
	qp := quotedprintable.NewWriter(b)
	if _, err := qp.Write([]byte(s)); err != nil {
		return err
	}
	return qp.Close()
}
