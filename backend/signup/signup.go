// Package signup decides who may create an account on a multi-user install
// (SIGNUP_MODE):
//
//   - "approval" (the default): new accounts wait in an approval queue unless
//     they arrive with a live invite link, through a collection an admin
//     shared, or belong to an admin.
//   - "invite": only those let in by an invite, an admin's share or the admin
//     list get an account; anyone else is turned away.
//   - "open": every new account is approved at once.
//
// A single-user install has no signups (see auth/password.go).
package signup

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// Mode is a signup mode (see the package comment).
type Mode string

const (
	Approval Mode = "approval"
	Invite   Mode = "invite"
	Open     Mode = "open"
)

// FromEnv reads SIGNUP_MODE; unset means Approval.
func FromEnv() (Mode, error) {
	switch m := Mode(strings.ToLower(strings.TrimSpace(os.Getenv("SIGNUP_MODE")))); m {
	case "":
		return Approval, nil
	case Approval, Invite, Open:
		return m, nil
	default:
		return "", fmt.Errorf("SIGNUP_MODE=%q: want approval, invite or open", m)
	}
}

// inviteOnlyReason is shown to someone turned away in Invite mode.
const inviteOnlyReason = "This Amberglow is invite-only. Ask its administrator for an invite link."

// Policy implements ext.SignupPolicy.
type Policy struct {
	Mode Mode
}

// SignupMode names the mode, for the sign-in page's wording.
func (p Policy) SignupMode() string { return string(p.Mode) }

// AutoApprove implements ext.SignupPolicy.
func (p Policy) AutoApprove(userID, inviteToken string) bool {
	return p.Mode == Open || approvalFor(userID, inviteToken).auto
}

// AfterSignIn implements ext.SignupPolicy.
func (p Policy) AfterSignIn(userID, inviteToken string, created bool) (string, error) {
	appr := approvalFor(userID, inviteToken)
	if p.Mode == Open {
		appr.auto = true
	}
	status, promoted, err := applyApproval(userID, appr, inviteToken, created)
	if err != nil {
		return "", err
	}
	if status, err = claimInviteUse(userID, &appr, status, created && p.Mode != Open, promoted); err != nil {
		return "", err
	}
	if p.Mode == Invite && created && status == db.UserStatusPending {
		// No invite: turned away rather than queued. The account row keeps
		// the person from being asked again on every sign-in.
		if err := db.RejectUser(userID, inviteOnlyReason); err != nil {
			return "", err
		}
		return db.UserStatusRejected, nil
	}
	recordSignup(userID, appr, status, created, promoted)
	return status, nil
}

// InviteStatus implements ext.SignupPolicy: "live" skips the approval queue,
// "expired" was an invite link that no longer works, and "none" is anything
// else (no token, an unknown one, or a share link from a member, which joins
// the collection but still queues the account).
func (Policy) InviteStatus(token string) string {
	if a := inviteApproval(token); a.invite != nil || a.viaShare {
		return "live"
	}
	if db.InviteTokenExists(token) {
		return "expired"
	}
	return "none"
}

// approval is why a sign-in may skip the approval queue.
type approval struct {
	auto     bool
	admin    bool
	invite   *db.InviteLink
	viaShare bool
}

// approvalFor works out whether a sign-in skips the approval queue: the user
// is an admin (avoids a bootstrap deadlock on fresh deployments), or the
// login carried a live invite link, or a live collection share token created
// by an admin (only collections shared by an admin auto-approve their
// recipients — a link from an ordinary member still lands the new user in the
// pending queue).
func approvalFor(userID, inviteToken string) approval {
	a := inviteApproval(inviteToken)
	a.admin = middleware.ResolveRole(userID) == "admin"
	a.auto = a.admin || a.invite != nil || a.viaShare
	return a
}

// inviteApproval is the part of approvalFor that depends on the token alone.
func inviteApproval(inviteToken string) approval {
	var a approval
	if inviteToken != "" {
		a.invite = db.LiveInvite(inviteToken)
		if creator := db.LiveShareTokenCreator(inviteToken); creator != "" {
			a.viaShare = middleware.ResolveRole(creator) == "admin"
		}
	}
	return a
}

// applyApproval returns the account's status after this sign-in, promoting an
// already-pending account that signed in with an invite. A rejected or
// suspended account is not promoted: those are the admin's decisions.
func applyApproval(userID string, a approval, inviteToken string, created bool) (status string, promoted bool, err error) {
	status, err = db.GetUserStatus(userID)
	if err != nil {
		return "", false, err
	}
	if created || status != db.UserStatusPending {
		return status, false, nil
	}
	if !a.auto {
		if inviteToken != "" {
			logging.Warnf("auth: ignoring stale/invalid invite token for %q", logsafe.User(userID))
		}
		return status, false, nil
	}
	if err := db.ApproveUser(userID); err != nil {
		logging.Errorf("auth: invite auto-approve failed for %q: %v", logsafe.User(userID), err)
		return status, false, nil
	}
	return db.UserStatusApproved, true, nil
}

// claimInviteUse counts the use of the invite link that let userID in.
// AutoApprove found the link live before the account was created approved,
// so sign-ins racing for its last use can all get that far; the use is
// counted atomically here, and an account whose use could not be counted
// (or whose link died meanwhile) goes back to waiting, recorded as arriving
// without the invite. createdOnInvite is a new account that only an invite
// can have approved (not open sign-up). Returns the account's status.
func claimInviteUse(userID string, a *approval, status string, createdOnInvite, promoted bool) (string, error) {
	if a.admin || a.viaShare || !(createdOnInvite || promoted) || status != db.UserStatusApproved {
		return status, nil
	}
	if !promoted {
		// A deployment's policy may have let the new account in by other
		// means first (a sign-up cap records the arrival as it does).
		if u, err := db.GetUserByID(userID); err != nil {
			return "", err
		} else if u != nil && u.SignupSource != "" {
			return status, nil
		}
	}
	if a.invite != nil {
		counted, err := db.ConsumeInvite(a.invite.ID)
		if err != nil {
			// The link was live a moment ago; a ledger blip must not lock
			// the person out.
			logging.Errorf("auth: counting invite use for %q: %v", logsafe.User(userID), err)
			return status, nil
		}
		if counted {
			return status, nil
		}
	}
	logging.Warnf("auth: the invite that let %q in was used up meanwhile; it waits instead", logsafe.User(userID))
	if err := db.ReturnToWaiting(userID); err != nil {
		return "", err
	}
	a.invite, a.auto = nil, false
	return db.UserStatusPending, nil
}

// recordSignup does the bookkeeping for an account that was just created or
// let in: recording how it arrived, and telling the admins someone is
// waiting. All best effort.
func recordSignup(userID string, a approval, status string, created, promoted bool) {
	if created || promoted {
		source, label := signupSource(a)
		if err := db.SetSignupSource(userID, source, label); err != nil {
			logging.Errorf("auth: recording signup source for %q: %v", logsafe.User(userID), err)
		}
	}
	// Every new account tells the admins, once: waiting for them, or already
	// in. An admin's own account does not.
	switch {
	case created && status == db.UserStatusPending:
		notifyAdmins(db.NotifySignupWaiting, userID)
	case created && status == db.UserStatusApproved && !a.admin:
		notifyAdmins(db.NotifySignupJoined, userID)
	}
}

// signupSource names how a new account got in, as shown in the admin console.
func signupSource(a approval) (source, label string) {
	switch {
	case a.admin:
		return "admin", ""
	case a.invite != nil:
		return "invite", a.invite.Label
	case a.viaShare:
		return "share", ""
	default:
		return "queue", ""
	}
}

// signupNoticesPerHour bounds the sign-up notices one admin gets an hour.
const signupNoticesPerHour = 20

var signupNoticeKinds = []string{db.NotifySignupWaiting, db.NotifySignupJoined}

// notifyAdmins puts a sign-up notification (kind) about userID in every
// admin's inbox, which also emails it. Best effort.
func notifyAdmins(kind, userID string) {
	for _, admin := range middleware.AdminUsernames() {
		// Anyone can sign up: past signupNoticesPerHour an hour, a flood of
		// accounts stops reaching the admins' inbox and email one by one.
		// The console's Users page still lists every account.
		if n, err := db.CountRecentNotifications(admin, signupNoticeKinds, time.Hour); err == nil && n >= signupNoticesPerHour {
			logging.Warnf("auth: %d sign-up notices to %q in the last hour; not adding one for %q", n, logsafe.User(admin), logsafe.User(userID))
			continue
		}
		if err := db.NotifyUser(admin, kind, map[string]any{"user_id": userID}); err != nil {
			logging.Errorf("auth: notifying %q of signup %q: %v", admin, logsafe.User(userID), err)
		}
	}
}
