package db

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// captureDBLogs routes slog to a buffer for the test and returns a function
// that decodes every db record written so far.
func captureDBLogs(t *testing.T, cfg queryLogConfig) func() []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	prevLogger := slog.Default()
	prevCfg := dbLogConfig.Load()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	dbLogConfig.Store(&cfg)
	t.Cleanup(func() {
		slog.SetDefault(prevLogger)
		dbLogConfig.Store(prevCfg)
	})
	return func() []map[string]any {
		var out []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			if line == "" {
				continue
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("decode log line %q: %v", line, err)
			}
			if rec["component"] == "db" {
				out = append(out, rec)
			}
		}
		return out
	}
}

func TestFailedStatementIsLogged(t *testing.T) {
	requireTestDB(t)
	records := captureDBLogs(t, queryLogConfig{})

	_, err := DB.Exec(`
		UPDATE jobs -- a comment that must not swallow the rest
		SET no_such_column = $1
		WHERE id = $2`, "secret-value", "job-1")
	if err == nil {
		t.Fatal("expected an error")
	}

	recs := records()
	if len(recs) != 1 {
		t.Fatalf("got %d db records, want 1: %v", len(recs), recs)
	}
	r := recs[0]
	for key, want := range map[string]any{
		"level":        "ERROR",
		"event":        "db.error",
		"db_op":        "exec",
		"sql_verb":     "UPDATE",
		"sql":          "UPDATE jobs SET no_such_column = $1 WHERE id = $2",
		"sql_args":     float64(2),
		"pg_code":      "42703",
		"pg_code_name": "undefined_column",
	} {
		if r[key] != want {
			t.Errorf("%s = %v, want %v", key, r[key], want)
		}
	}
	if src, _ := r["source"].(string); !strings.HasPrefix(src, "db/dblog_test.go:") {
		t.Errorf("source = %v, want the test's own line", r["source"])
	}
	line, _ := json.Marshal(r)
	if strings.Contains(string(line), "secret-value") {
		t.Errorf("bind argument leaked into the log: %s", line)
	}
}

func TestConstraintViolationIsWarnWithConstraint(t *testing.T) {
	requireTestDB(t)
	records := captureDBLogs(t, queryLogConfig{})

	tx, err := DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TEMP TABLE dblog_t (k text PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO dblog_t VALUES ('a')`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO dblog_t VALUES ('a')`); err == nil {
		t.Fatal("expected a unique violation")
	}

	recs := records()
	if len(recs) != 1 {
		t.Fatalf("got %d db records, want 1: %v", len(recs), recs)
	}
	r := recs[0]
	if r["level"] != "WARN" || r["pg_code"] != "23505" || r["pg_constraint"] != "dblog_t_pkey" || r["pg_table"] != "dblog_t" {
		t.Errorf("unexpected record: %v", r)
	}
}

func TestSlowStatementIsLogged(t *testing.T) {
	requireTestDB(t)
	records := captureDBLogs(t, queryLogConfig{slow: 50 * time.Millisecond})

	if _, err := DB.Exec(`SELECT pg_sleep(0.1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`SELECT 1`); err != nil {
		t.Fatal(err)
	}

	recs := records()
	if len(recs) != 1 || recs[0]["event"] != "db.slow" || recs[0]["level"] != "WARN" {
		t.Fatalf("want one db.slow record, got %v", recs)
	}
	if ms, _ := recs[0]["duration_ms"].(float64); ms < 50 {
		t.Errorf("duration_ms = %v, want >= 50", recs[0]["duration_ms"])
	}
}

func TestCancelledStatementIsDebug(t *testing.T) {
	requireTestDB(t)
	records := captureDBLogs(t, queryLogConfig{})

	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	_, _ = DB.ExecContext(ctx, `SELECT pg_sleep(2)`)

	for _, r := range records() {
		if r["level"] != "DEBUG" {
			t.Errorf("cancelled statement logged at %v: %v", r["level"], r)
		}
	}
}

func TestQueryAndRowsStillWork(t *testing.T) {
	requireTestDB(t)
	captureDBLogs(t, queryLogConfig{logAll: true})

	rows, err := DB.Query(`SELECT 1::int AS a, 'x'::text AS b`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	types, err := rows.ColumnTypes()
	if err != nil || len(types) != 2 || types[1].DatabaseTypeName() != "TEXT" {
		t.Fatalf("column types not forwarded: %v %v", types, err)
	}
	for rows.Next() {
		var a int
		var b string
		if err := rows.Scan(&a, &b); err != nil || a != 1 || b != "x" {
			t.Fatalf("scan: %d %q %v", a, b, err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeSQL(t *testing.T) {
	for in, want := range map[string]string{
		"SELECT  1\n\tFROM x":                        "SELECT 1 FROM x",
		"SELECT 1 -- note\nFROM x":                   "SELECT 1 FROM x",
		"SELECT '--not a comment'  FROM x":           "SELECT '--not a comment' FROM x",
		"\n  UPDATE t SET a = '  two  spaces' WHERE": "UPDATE t SET a = '  two  spaces' WHERE",
	} {
		if got := normalizeSQL(in); got != want {
			t.Errorf("normalizeSQL(%q) = %q, want %q", in, got, want)
		}
	}
	long := normalizeSQL("SELECT " + strings.Repeat("a, ", 2000))
	if len(long) > maxLoggedSQL+32 || !strings.HasSuffix(long, "[truncated]") {
		t.Errorf("long statement not capped: %d bytes", len(long))
	}
}

// The stalled-job sweep logs each job it times out, so it has to report which
// ones those were and what they were last doing.
func TestFailStalledJobsReturnsTheJobs(t *testing.T) {
	requireTestDB(t)
	const id = "00000000-0000-0000-0000-00000000d106"
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM jobs WHERE id = $1`, id) })
	old := time.Now().Add(-time.Hour)
	if _, err := InsertJob(JobRow{
		ID: id, UserID: "stalled-user", Type: "refimport", Status: "running",
		Message: "importing", Extra: map[string]any{"stage": "importing"},
		StartedAt: old, UpdatedAt: old,
	}); err != nil {
		t.Fatalf("insert job: %v", err)
	}

	stalled, err := FailStalledJobs(10 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var got *StalledJob
	for i := range stalled {
		if stalled[i].ID == id {
			got = &stalled[i]
		}
	}
	if got == nil {
		t.Fatalf("stalled job not returned: %+v", stalled)
	}
	if got.Type != "refimport" || got.Stage != "importing" || got.UserID != "stalled-user" || got.LastMessage != "importing" {
		t.Errorf("unexpected stalled job: %+v", got)
	}
}
