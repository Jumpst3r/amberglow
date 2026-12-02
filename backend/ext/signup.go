package ext

// SignupPolicy decides whether a new account may use the app straight away.
// With none set (the default) signups are open: every new account is
// approved as soon as it is created.
type SignupPolicy interface {
	// AutoApprove reports whether an account created by this sign-in starts
	// out approved. inviteToken is the invite or share token the sign-in
	// carried, if any.
	AutoApprove(userID, inviteToken string) bool
	// AfterSignIn runs once the account exists, on every sign-in, and
	// returns its status: promoting a waiting account that arrived with an
	// invite, counting invite uses, recording how the account arrived and
	// alerting whoever approves new accounts.
	AfterSignIn(userID, inviteToken string, created bool) (status string, err error)
	// InviteStatus tells the sign-in page what an invite token will do:
	// "live", "expired" or "none".
	InviteStatus(token string) string
}

// Signup is the deployment's signup policy; nil means open signups.
var Signup SignupPolicy
