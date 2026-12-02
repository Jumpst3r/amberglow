package admin

import (
	"errors"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// TestManagedJobLifecycle runs a job the way a replica does: the run is
// recorded, a second start is refused, another replica (a fresh managedJob of
// the same kind) sees it live and can cancel it, and the finished run's
// progress is what every replica reports afterwards.
func TestManagedJobLifecycle(t *testing.T) {
	requireTestDB(t)
	const kind = "test-managed-job"
	if _, err := db.DB.Exec(`DELETE FROM admin_job_runs WHERE kind = $1`, kind); err != nil {
		t.Fatal(err)
	}
	progress := 0
	snap := func() gin.H { return gin.H{"processed": progress} }
	here := &managedJob{kind: kind, snapshot: snap}
	there := &managedJob{kind: kind, snapshot: func() gin.H { return gin.H{} }}

	if err := here.begin("manual", "admin@example.org", gin.H{"force": true}); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := there.begin("manual", "", nil); !errors.Is(err, db.ErrAdminJobRunning) {
		t.Fatalf("second begin = %v, want ErrAdminJobRunning", err)
	}

	progress = 7
	if _, err := db.HeartbeatAdminJobRun(here.runID, snap()); err != nil {
		t.Fatal(err)
	}
	st, err := there.status()
	if err != nil {
		t.Fatal(err)
	}
	if st["running"] != true || st["started_by"] != "admin@example.org" || st["processed"] != float64(7) {
		t.Fatalf("other replica's status = %+v", st)
	}

	if ok, err := there.requestCancel(); err != nil || !ok {
		t.Fatalf("cancel from other replica = %v, %v", ok, err)
	}
	if cancel, _ := db.HeartbeatAdminJobRun(here.runID, snap()); !cancel {
		t.Fatal("heartbeat did not pick up the cancel request")
	}
	here.cancel.Store(true) // what the heartbeat loop does on that answer
	progress = 9
	here.end()

	st, err = there.status()
	if err != nil {
		t.Fatal(err)
	}
	if st["running"] != false || st["status"] != "cancelled" || st["processed"] != float64(9) || st["finished_at"] == nil {
		t.Fatalf("status after cancel = %+v", st)
	}
	if err := there.begin("scheduled", "", nil); err != nil {
		t.Fatalf("begin after the run ended: %v", err)
	}
	there.end()
}

// TestStaleRunIsInterrupted shows a run whose replica died: its heartbeat goes
// stale, it reads as interrupted and no longer blocks a new run.
func TestStaleRunIsInterrupted(t *testing.T) {
	requireTestDB(t)
	const kind = "test-stale-job"
	if _, err := db.DB.Exec(`DELETE FROM admin_job_runs WHERE kind = $1`, kind); err != nil {
		t.Fatal(err)
	}
	id, err := db.StartAdminJobRun(kind, "manual", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE admin_job_runs SET heartbeat_at = NOW() - INTERVAL '10 minutes' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	r, err := db.LatestAdminJobRun(kind)
	if err != nil || r == nil || r.Status != "interrupted" {
		t.Fatalf("latest = %+v, %v; want interrupted", r, err)
	}
	if _, err := db.StartAdminJobRun(kind, "manual", "", nil); err != nil {
		t.Fatalf("start after a stale run: %v", err)
	}
}

// TestScheduleNextRun: an enabled schedule is due now when its job never ran,
// and interval_days after the last start otherwise; a disabled one never is.
func TestScheduleNextRun(t *testing.T) {
	requireTestDB(t)
	const kind = "refresh-metadata"
	if _, err := db.DB.Exec(`DELETE FROM admin_job_runs WHERE kind = $1`, kind); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.SetAdminJobSchedule(kind, true, 7, "") })

	if err := db.SetAdminJobSchedule(kind, true, 7, "admin@example.org"); err != nil {
		t.Fatal(err)
	}
	s, err := db.GetAdminJobSchedule(kind)
	if err != nil || s == nil || s.NextRunAt == nil || time.Until(*s.NextRunAt) > time.Minute {
		t.Fatalf("never-run schedule = %+v, %v; want due now", s, err)
	}

	id, err := db.StartAdminJobRun(kind, "scheduled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FinishAdminJobRun(id, "finished", gin.H{}); err != nil {
		t.Fatal(err)
	}
	s, _ = db.GetAdminJobSchedule(kind)
	if s.NextRunAt == nil || time.Until(*s.NextRunAt) < 6*24*time.Hour {
		t.Fatalf("after a run, next = %v; want about a week out", s.NextRunAt)
	}

	if err := db.SetAdminJobSchedule(kind, false, 7, ""); err != nil {
		t.Fatal(err)
	}
	if s, _ = db.GetAdminJobSchedule(kind); s.NextRunAt != nil {
		t.Fatalf("disabled schedule has next run %v", s.NextRunAt)
	}
}
