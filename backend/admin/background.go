package admin

import (
	"github.com/Jumpst3r/amberglow/backend/ext"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// SignupOverdueAfter is how long a request may wait before the admin is
// alerted. Matches the "usually within 30 minutes" the pending screen
// promises.
const SignupOverdueAfter = 30 * time.Minute

// StartBackground runs the console's periodic work until stop closes: alerting
// on overdue signups, taking the daily size snapshot and starting maintenance
// jobs whose schedule is due. All are safe to run on every replica: the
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
	// Only the operator dashboards read the snapshots (ext.RecordAnalytics).
	if ext.RecordAnalytics {
		if err := db.TakeSystemSnapshot(); err != nil {
			logging.Errorf("system snapshot: %v", err)
		}
	}
	runDueSchedules()
}

func alertOverdueSignups() {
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
