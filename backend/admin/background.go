package admin

import (
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// SignupOverdueAfter is how long a signup may wait for approval before the
// admins are alerted.
const SignupOverdueAfter = 30 * time.Minute

// StartBackground runs the console's periodic work until stop closes: alerting
// on overdue signups, taking the daily size snapshot, starting maintenance
// jobs whose schedule is due and carrying on an interrupted figure backfill. All are safe to run in several processes: the
// overdue claim and the snapshot insert are each once-only in the database,
// and at most one run of a job is live at a time.
func StartBackground(stop <-chan struct{}) {
	logging.GoForever("admin.StartBackground", func() {
		tick := time.NewTicker(5 * time.Minute)
		defer tick.Stop()
		runBackgroundOnce()
		for {
			select {
			case <-tick.C:
				runBackgroundOnce()
			case <-stop:
				return
			}
		}
	})
}

func runBackgroundOnce() {
	alertOverdueSignups()
	if ext.RecordAnalytics {
		if err := db.TakeSystemSnapshot(); err != nil {
			logging.Errorf("system snapshot: %v", err)
		}
	}
	runDueSchedules()
	resumeBackfillFigures()
}

// reviewsSignups reports whether new accounts wait for an admin to review
// them (SIGNUP_MODE=approval). Under another policy, an account that waits
// is not waiting on an admin, so it is never overdue.
func reviewsSignups() bool {
	m, ok := ext.Signup.(interface{ SignupMode() string })
	return ok && m.SignupMode() == "approval"
}

func alertOverdueSignups() {
	if !reviewsSignups() {
		return
	}
	overdue, err := db.ClaimOverdueSignups(SignupOverdueAfter)
	if err != nil {
		logging.Errorf("overdue signups: %v", err)
		return
	}
	for _, o := range overdue {
		for _, admin := range middleware.AdminUsernames() {
			if err := db.NotifyUser(admin, db.NotifySignupOverdue, map[string]any{
				"user_id": o.UserID,
				"minutes": int(SignupOverdueAfter.Minutes()),
			}); err != nil {
				logging.Errorf("overdue signup notify: %v", err)
			}
		}
	}
}
