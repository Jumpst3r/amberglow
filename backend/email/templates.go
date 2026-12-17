package email

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/Jumpst3r/amberglow/backend/db"
)

const appName = "Amberglow"

// content is an email before layout: a subject, a headline over paragraphs
// of plain text, the optional facts, steps and call to action, and a footer
// line saying why it was sent.
type content struct {
	frame
	Headline    string
	Paragraphs  []string
	Facts       []fact
	Steps       []step
	ActionLabel string
	ActionURL   string
}

// userLookup finds an account by id. nil, nil means none.
type userLookup func(userID string) (*db.UserRecord, error)

// errSkip means the email no longer applies (the signup was already handled,
// the account is gone) and should be dropped rather than sent.
var errSkip = fmt.Errorf("email no longer applies")

// render builds the email for a queued notification.
func render(e db.OutboxEmail, appURL string, lookup userLookup) (Message, error) {
	var detail map[string]any
	if len(e.Detail) > 0 {
		if err := json.Unmarshal(e.Detail, &detail); err != nil {
			return Message{}, fmt.Errorf("decode detail: %w", err)
		}
	}
	recipient, err := lookup(e.UserID)
	if err != nil {
		return Message{}, err
	}
	if recipient == nil {
		return Message{}, errSkip
	}

	var c content
	switch e.Kind {
	case db.NotifyAccountApproved:
		// An approval reversed before the email went out is not news.
		if recipient.Status != db.UserStatusApproved {
			return Message{}, errSkip
		}
		c = content{
			frame: frame{
				Subject:   "You're in: your " + appName + " account is ready",
				Preheader: "Add your first papers and start asking questions.",
				Footer:    "You received this email because you signed up for " + appName + ".",
				Links:     footerLinks(appURL),
			},
			Headline: "Your account is ready",
			Paragraphs: []string{
				"Hi " + nameOf(recipient) + ",",
				"Your " + appName + " account is ready. You can now upload papers and ask questions about them.",
			},
			Steps: []step{
				{"Add your papers", "Upload PDFs or import a reference list, and file them into collections."},
				{"Ask your library", "Ask questions across your papers and get answers that cite their sources."},
				{"Let Discover find more", "Discover suggests new papers for each collection as your library grows."},
			},
			ActionLabel: "Open your library",
			ActionURL:   link(appURL, "/library"),
		}

	case db.NotifySignupWaiting, db.NotifySignupOverdue:
		id, _ := detail["user_id"].(string)
		applicant, err := lookup(id)
		if err != nil {
			return Message{}, err
		}
		// Approved, denied or deleted since: the alert would only send the
		// admin to an empty queue.
		if applicant == nil || applicant.Status != db.UserStatusPending {
			return Message{}, errSkip
		}
		who := quotedName(applicant)
		lead := who + " signed up and is waiting for approval."
		subject := "New sign-up waiting for approval: " + who
		headline := who + " is waiting for approval"
		if e.Kind == db.NotifySignupOverdue {
			mins := "30"
			if m, ok := detail["minutes"].(float64); ok {
				mins = fmt.Sprintf("%.0f", m)
			}
			subject = "Sign-up waiting over " + mins + " minutes: " + who
			lead = who + " has been waiting more than " + mins + " minutes for approval."
			headline = who + " is still waiting for approval"
		}
		c = content{
			frame: frame{
				Subject:   subject,
				Preheader: lead,
				Footer:    "You received this email because you are a " + appName + " admin.",
				Links:     footerLinks(appURL),
			},
			Headline:    headline,
			Paragraphs:  []string{lead},
			Facts:       applicantFactList(applicant),
			ActionLabel: "Review sign-ups",
			ActionURL:   link(appURL, "/console/users"),
		}

	case db.NotifySignupJoined:
		id, _ := detail["user_id"].(string)
		account, err := lookup(id)
		if err != nil {
			return Message{}, err
		}
		if account == nil { // deleted since
			return Message{}, errSkip
		}
		who := quotedName(account)
		lead := who + " created an account" + arrivedThrough(account) + "."
		c = content{
			frame: frame{
				Subject:   "New account: " + who,
				Preheader: lead,
				Footer:    "You received this email because you are a " + appName + " admin.",
				Links:     footerLinks(appURL),
			},
			Headline:    who + " joined " + appName,
			Paragraphs:  []string{lead},
			Facts:       applicantFactList(account),
			ActionLabel: "View account",
			ActionURL:   link(appURL, "/console/users?user="+url.QueryEscape(id)),
		}

	case db.NotifyAICreditsWarning:
		// A warning queued before credits replaced tokens carries token
		// counts, and gets the general wording.
		p := "You have used most of this month's AI credits."
		headline := "You've used most of this month's AI credits"
		used, uok := detail["used_credits"].(float64)
		limit, lok := detail["limit_credits"].(float64)
		if uok && lok && limit > 0 {
			pct := 100 * used / limit
			p = fmt.Sprintf("You have used %.0f%% of this month's AI credits (%s of %s).",
				pct, thousands(used), thousands(limit))
			headline = fmt.Sprintf("You've used %.0f%% of this month's AI credits", pct)
		}
		if s, ok := detail["resets_at"].(string); ok {
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				p += " They renew on " + t.UTC().Format("2 January 2006") + "."
			}
		}
		c = content{
			frame: frame{
				Subject:   "You have used most of this month's " + appName + " AI credits",
				Preheader: p,
				Footer:    "You received this email because you turned on email notifications in " + appName + " settings.",
				Links:     footerLinks(appURL),
			},
			Headline:    headline,
			Paragraphs:  []string{"Hi " + nameOf(recipient) + ",", p},
			ActionLabel: "View your usage",
			ActionURL:   link(appURL, "/settings/usage"),
		}

	case db.NotifyDiscoveryDigest:
		return renderDigest(e, appURL, recipient)

	default:
		return Message{}, errSkip
	}
	c.Legal = legalLinks(appURL)
	c.Mark = markURL(appURL)
	return c.message(e.To)
}

func nameOf(u *db.UserRecord) string {
	for _, s := range []string{u.DisplayName, u.Username, u.UserID} {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return "there"
}

// maxNameRunes bounds a name shown to the admins.
const maxNameRunes = 60

// inertName is a name the person chose, made safe to show the admins: no
// control or invisible formatting characters (which can reorder or hide
// text), no dots or at signs a mail client would turn into a link or an
// address, and no longer than maxNameRunes. Anyone can sign up, and these
// emails come from the deployment's own address.
func inertName(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r):
			continue
		case r == '.':
			r = '\u2024' // one dot leader: reads as a dot, links nowhere
		case r == '@':
			r = '\uFE6B' // small commercial at
		case r == ':':
			r = '\uA789' // modifier letter colon: no "https:"
		}
		if n == maxNameRunes {
			b.WriteRune('\u2026')
			break
		}
		b.WriteRune(r)
		n++
	}
	if out := strings.TrimSpace(b.String()); out != "" {
		return out
	}
	return "someone"
}

// quotedName is inertName in quotation marks, so a name written to read as
// a sentence ("Security alert: ...") still reads as a name.
func quotedName(u *db.UserRecord) string {
	return "\u201c" + inertName(nameOf(u)) + "\u201d"
}

// applicantFactList is what an admin needs to recognise a sign-up.
// arrivedThrough says how an account got in, for the admins' email: " through
// the invite link "Reading group"", or nothing when it signed up on its own.
func arrivedThrough(u *db.UserRecord) string {
	switch u.SignupSource {
	case "invite":
		if u.SignupInviteLabel != "" {
			return " through the invite link \u201c" + u.SignupInviteLabel + "\u201d"
		}
		return " through an invite link"
	case "share":
		return " through a collection an admin shared"
	}
	return ""
}

func applicantFactList(u *db.UserRecord) []fact {
	out := []fact{{"Name", inertName(nameOf(u))}}
	if u.Username != "" && u.Username != nameOf(u) {
		out = append(out, fact{"Username", inertName(u.Username)})
	}
	if u.Email != "" {
		out = append(out, fact{"Email", u.Email})
	}
	if len(u.Providers) > 0 {
		out = append(out, fact{"Signed in with", strings.Join(u.Providers, ", ")})
	}
	return out
}

func thousands(f float64) string {
	s := fmt.Sprintf("%.0f", f)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// appURLFromEnv returns FRONTEND_URL when it is an absolute http(s) URL, else
// "", in which case emails carry no links rather than broken ones.
func appURLFromEnv() string {
	raw := strings.TrimRight(strings.TrimSpace(os.Getenv("FRONTEND_URL")), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return raw
}

func link(appURL, path string) string {
	if appURL == "" {
		return ""
	}
	return appURL + path
}

// message lays the content out as both parts of an email.
func (c content) message(to string) (Message, error) {
	var text strings.Builder
	text.WriteString(c.Headline + "\n\n")
	text.WriteString(strings.Join(c.Paragraphs, "\n\n"))
	if len(c.Facts) > 0 {
		text.WriteString("\n")
		for _, f := range c.Facts {
			text.WriteString("\n" + f.Label + ": " + f.Value)
		}
	}
	for i, st := range c.Steps {
		if i == 0 {
			text.WriteString("\n")
		}
		text.WriteString(fmt.Sprintf("\n%d. %s. %s", i+1, st.Title, st.Body))
	}
	if c.ActionURL != "" {
		text.WriteString("\n\n" + c.ActionLabel + ": " + c.ActionURL)
	}
	text.WriteString("\n" + textFooter(c.frame))
	var html bytes.Buffer
	if err := noticeLayout.ExecuteTemplate(&html, "notice", c); err != nil {
		return Message{}, err
	}
	return Message{To: to, Subject: c.Subject, Text: text.String(), HTML: html.String()}, nil
}
