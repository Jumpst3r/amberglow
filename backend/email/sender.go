// Package email sends the app's notification emails.
//
// Emails are queued in the database by db.NotifyUser, in the same transaction
// as the in-app notification they mirror, and sent from there by the loop in
// outbox.go. Nothing in a request path waits on the provider.
//
// They are sent over SMTP (smtp.go) when SMTP_HOST is set, through a sender a
// deployment registers (ConfigureSender), or else written to the log, so
// development and installs without mail need no mail server.
//
//	EMAIL_SENDER_ADDRESS  the From address
package email

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Message is one rendered email.
type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
	// Headers are extra message headers (List-Unsubscribe for the digest).
	Headers map[string]string
}

// Sender delivers a message. An error wrapping a *SendError says whether the
// failure is worth retrying; any other error is treated as transient.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// SendError is a failure the provider reported: an HTTP status from an API,
// or an SMTP reply code.
type SendError struct {
	Status int
	Body   string
	// Permanent is set when sending the same message again cannot succeed
	// (a malformed request, a recipient the provider refuses).
	Permanent bool
	// RetryAfter is the provider's requested wait, if it gave one.
	RetryAfter time.Duration
}

func (e *SendError) Error() string {
	return fmt.Sprintf("email: status %d: %s", e.Status, e.Body)
}

// ConfigureSender, when a deployment sets it (from an init function),
// returns the sender to use, or nil to fall back to SMTP or the log.
var ConfigureSender func() Sender

// NewSenderFromEnv returns the deployment's sender, else the SMTP sender the
// environment configures, else a sender that only logs.
func NewSenderFromEnv() Sender {
	if ConfigureSender != nil {
		if s := ConfigureSender(); s != nil {
			return s
		}
	}
	from := strings.TrimSpace(os.Getenv("EMAIL_SENDER_ADDRESS"))
	if s, err := smtpFromEnv(from); err != nil {
		logging.Warnf("email: %v; emails will be logged, not sent", err)
	} else if s != nil {
		return s
	}
	logging.Infof("email: no mail server configured (SMTP_HOST, EMAIL_SENDER_ADDRESS); emails will be logged, not sent")
	return logSender{}
}

type logSender struct{}

func (logSender) Send(_ context.Context, m Message) error {
	logging.Infof("email (not sent, no mail server configured): to=%s subject=%q\n%s", m.To, m.Subject, m.Text)
	return nil
}
