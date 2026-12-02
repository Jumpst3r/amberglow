package db

import (
	"os"
	"testing"
)

// TestMigrationsRepairDivergedHistory covers the staging outage after the
// branch reset: the database had been migrated by an abandoned history whose
// 080-085 were offline-sync migrations, recorded version 85, and so never ran
// this history's 080-085. It also checks that 000086 then removes what that
// history left behind, triggers on live tables included.
//
// The schema setup lives in SQL files (a fixture and a real down migration),
// keeping DDL out of Go source as CI requires.
func TestMigrationsRepairDivergedHistory(t *testing.T) {
	requireTestDB(t)

	var version int
	if err := DB.QueryRow(`SELECT version FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatal(err)
	}

	// Shape the database like staging: the old history's objects present, and
	// this history's 080 not applied, at the same recorded version.
	execSQLFile(t, "testdata/abandoned_offline_sync.sql")
	down, err := migrationsFS.ReadFile("migrations/000080_bib_feed_tags.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(string(down)); err != nil {
		t.Fatalf("un-applying 080: %v", err)
	}

	if err := runMigrations(); err != nil {
		t.Fatalf("migrating a diverged database: %v", err)
	}

	if !columnExists(t, "bib_feeds", "tag_id") {
		t.Fatal("bib_feeds.tag_id still missing: this history's 080 did not run")
	}
	var after int
	if err := DB.QueryRow(`SELECT version FROM schema_migrations`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != version {
		t.Errorf("version = %d after repair, want %d", after, version)
	}

	for _, table := range []string{"offline_sync_events", "offline_sync_batches", "idempotency_keys"} {
		var exists bool
		if err := DB.QueryRow(`SELECT to_regclass('public.' || $1) IS NOT NULL`, table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Errorf("%s still exists after 000086", table)
		}
	}
	var triggers int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM pg_trigger WHERE tgname LIKE 'offline_sync_%'`).Scan(&triggers); err != nil {
		t.Fatal(err)
	}
	if triggers != 0 {
		t.Errorf("%d offline_sync triggers left on live tables", triggers)
	}

	// The documents trigger is gone, so writes to documents work again
	// instead of failing on the dropped offline_sync_events.
	const id = "dddddddd-0000-0000-0000-00000000d1ff"
	if _, err := DB.Exec(`INSERT INTO documents (id, user_id, file_name) VALUES ($1, 'diverged-test', 'x.pdf')`, id); err != nil {
		t.Fatalf("writing a document after the cleanup: %v", err)
	}
	_, _ = DB.Exec(`DELETE FROM documents WHERE id = $1`, id)

	// Once repaired, the signature no longer matches: a further boot is a no-op.
	if err := runMigrations(); err != nil {
		t.Fatalf("second boot: %v", err)
	}
}

func execSQLFile(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(string(b)); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func columnExists(t *testing.T, table, column string) bool {
	t.Helper()
	var ok bool
	if err := DB.QueryRow(`
		SELECT EXISTS (SELECT 1 FROM information_schema.columns
		               WHERE table_name = $1 AND column_name = $2)`, table, column).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}
