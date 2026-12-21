// Package secevent records security-relevant account events: sign-ins and
// their failures, sign-outs, credential revocation, sign-in method changes,
// account closure, and the creation and revocation of links and keys that
// grant access to someone's data.
//
// Each event is logged at INFO (WARN for failures) with event="<type>" and
// component="security", and appended to the security_events table, because
// logs are usually kept for days while an incident or an access request can
// arrive months later.
//
// Neither copy holds an account key: accounts appear as logsafe.User
// references. To find one account's events, compute logsafe.User(key) and
// filter subject_ref or actor_ref on it. The visitor's full address is kept
// (middleware.ClientAddr), since blocking, reporting or matching an attacker
// needs the exact address.
//
// Recording is best effort. A failed insert is logged and never turns a
// successful action into an error, nor a refused one into a success.
package secevent

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// Event types: the fixed vocabulary queries and alerts filter on.
const (
	SignIn          = "auth.signin"
	SignOut         = "auth.signout"
	SessionsRevoked = "auth.sessions_revoked"
	MCPTokenIssued  = "auth.mcp_token_issued"
	// An MCP client the person approved in the browser (package mcpauth),
	// and a refresh token presented again after it was exchanged, which
	// ends that approval.
	MCPAppAuthorized = "auth.mcp_app_authorized"
	MCPRefreshReused = "auth.mcp_refresh_reused"
	IdentityLinked   = "auth.identity_linked"
	IdentityRemoved  = "auth.identity_unlinked"
	AccountEmailSet  = "auth.account_email_changed"
	AccountClosed    = "account.closed"

	ExtensionKeyCreated = "credential.extension_key_created"
	ExtensionKeyRevoked = "credential.extension_key_revoked"
	MCPAppRevoked       = "credential.mcp_app_revoked"
	BibFeedCreated      = "credential.bib_feed_created"
	BibFeedRevoked      = "credential.bib_feed_revoked"

	ShareLinkCreated     = "share.collection_link_created"
	ShareLinkRevoked     = "share.collection_link_revoked"
	ShareAccepted        = "share.collection_joined"
	ShareMemberRemoved   = "share.collection_member_removed"
	ShareLeft            = "share.collection_left"
	ConvLinkCreated      = "share.conversation_link_created"
	ConvLinkExpiryChange = "share.conversation_link_expiry_changed"
	ConvLinkRevoked      = "share.conversation_link_revoked"

	// AdminPrefix starts every admin console action ("admin.user.suspend").
	AdminPrefix = "admin."
)

// Outcomes.
const (
	Success = "success"
	Failure = "failure"
)

// Event describes one occurrence. Subject and Actor are account keys; they
// are reduced to references before anything is written.
type Event struct {
	Type    string
	Outcome string // Success when empty
	// Subject is the account the event is about.
	Subject string
	// Actor is the account that caused it, when that is someone else (an
	// admin). Empty means the subject acted.
	Actor    string
	Provider string
	// Target is the id of the link, key, collection or invite concerned.
	// Never a token, URL or anything else that grants access by itself.
	Target string
	// Reason is a short machine-readable cause, chiefly for failures.
	Reason string
	// Detail holds small extra facts. It must not carry tokens, addresses,
	// names or free text a person typed.
	Detail map[string]any
}

const maxUserAgent = 256

// insert stores an event; tests replace it. With no database (unit tests,
// tools that never connect) the log line is the only record.
var insert = func(e db.SecurityEvent) error {
	if db.DB == nil {
		return nil
	}
	return db.InsertSecurityEvent(e)
}

// Record logs e and appends it to the security event log. c may be nil for
// events with no request behind them.
func Record(c *gin.Context, e Event) {
	ctx := context.Background()
	var ip, ua string
	if c != nil {
		ctx = c.Request.Context()
		ip = middleware.ClientAddr(c)
		ua = truncate(c.Request.UserAgent(), maxUserAgent)
	}
	if e.Outcome == "" {
		e.Outcome = Success
	}
	subjectRef := ref(e.Subject)
	actorRef := ref(e.Actor)
	if actorRef == "" {
		actorRef = subjectRef
	}

	level := slog.LevelInfo
	if e.Outcome != Success {
		level = slog.LevelWarn
	}
	attrs := []slog.Attr{
		slog.String("event", e.Type),
		slog.String("component", "security"),
		slog.String("outcome", e.Outcome),
	}
	attrs = appendIf(attrs, "subject_ref", subjectRef)
	attrs = appendIf(attrs, "actor_ref", actorRef)
	attrs = appendIf(attrs, "provider", e.Provider)
	attrs = appendIf(attrs, "target", e.Target)
	attrs = appendIf(attrs, "reason", e.Reason)
	attrs = appendIf(attrs, "client_ip", ip)
	attrs = appendIf(attrs, "user_agent", ua)
	if len(e.Detail) > 0 {
		attrs = append(attrs, slog.Any("detail", e.Detail))
	}
	slog.LogAttrs(ctx, level, "security event "+e.Type, attrs...)

	var detail json.RawMessage
	if len(e.Detail) > 0 {
		if b, err := json.Marshal(e.Detail); err == nil {
			detail = b
		}
	}
	if err := insert(db.SecurityEvent{
		Event:      e.Type,
		Outcome:    e.Outcome,
		SubjectRef: subjectRef,
		ActorRef:   actorRef,
		Provider:   e.Provider,
		Target:     e.Target,
		Reason:     e.Reason,
		ClientIP:   ip,
		UserAgent:  ua,
		RequestID:  logging.RequestID(ctx),
		Detail:     detail,
	}); err != nil {
		logging.Ctx(ctx).Errorf("security event %s: storing: %v", e.Type, err)
	}
}

// RetentionDays is how long stored events are kept:
// SECURITY_EVENT_RETENTION_DAYS, default 365 (twelve months).
func RetentionDays() int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("SECURITY_EVENT_RETENTION_DAYS"))); err == nil && n > 0 {
		return n
	}
	return 365
}

func ref(key string) string {
	if strings.TrimSpace(key) == "" {
		return ""
	}
	return logsafe.User(key)
}

func appendIf(attrs []slog.Attr, key, value string) []slog.Attr {
	if value == "" {
		return attrs
	}
	return append(attrs, slog.String(key, value))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
