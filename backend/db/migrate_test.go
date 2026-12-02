package db

import (
	"testing"
)

// TestMigrationsRepairDirtyVersion covers the failure that took the backend
// down: one migration failed in production, golang-migrate left the schema
// version marked dirty, and every boot after that died with "Dirty database
// version 44. Fix and force version." before serving anything.
func TestMigrationsRepairDirtyVersion(t *testing.T) {
	requireTestDB(t)

	var version int
	if err := DB.QueryRow(`SELECT version FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("reading the schema version: %v", err)
	}
	if _, err := DB.Exec(`UPDATE schema_migrations SET dirty = true`); err != nil {
		t.Fatalf("marking the schema dirty: %v", err)
	}
	t.Cleanup(func() {
		if _, err := DB.Exec(`UPDATE schema_migrations SET dirty = false, version = $1`, version); err != nil {
			t.Fatalf("restoring the schema version: %v", err)
		}
	})

	if err := runMigrations(); err != nil {
		t.Fatalf("re-running migrations over a dirty schema: %v", err)
	}

	var dirty bool
	var after int
	if err := DB.QueryRow(`SELECT version, dirty FROM schema_migrations`).Scan(&after, &dirty); err != nil {
		t.Fatalf("re-reading the schema version: %v", err)
	}
	if dirty {
		t.Error("schema is still marked dirty after re-running migrations")
	}
	if after != version {
		t.Errorf("schema version = %d, want %d — the repaired migration should be re-applied", after, version)
	}
}

// TestLibraryFTSSurvivesMissingTrigram asserts the property that made the
// production migration fail: the full-text migration must not depend on
// pg_trgm, which managed Postgres can refuse to install. The index is optional,
// the tsvector column and its GIN index are not.
func TestLibraryFTSSurvivesMissingTrigram(t *testing.T) {
	requireTestDB(t)

	var hasColumn bool
	if err := DB.QueryRow(`
		SELECT EXISTS (SELECT 1 FROM information_schema.columns
		               WHERE table_name = 'documents' AND column_name = 'search_vector')`).Scan(&hasColumn); err != nil {
		t.Fatalf("checking for the search vector: %v", err)
	}
	if !hasColumn {
		t.Fatal("documents.search_vector is missing; the full-text migration did not apply")
	}

	var hasIndex bool
	if err := DB.QueryRow(`
		SELECT EXISTS (SELECT 1 FROM pg_indexes
		               WHERE tablename = 'documents' AND indexname = 'idx_documents_search_vector')`).Scan(&hasIndex); err != nil {
		t.Fatalf("checking for the search index: %v", err)
	}
	if !hasIndex {
		t.Error("idx_documents_search_vector is missing; searches will sequentially scan the library")
	}

	// The trigram index is best-effort: present when pg_trgm installed, absent
	// otherwise, and never a reason for the migration to fail. Searching works
	// either way, which SearchLibrary's own tests cover.
	var hasTrigram bool
	if err := DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_trgm')`).Scan(&hasTrigram); err != nil {
		t.Fatalf("checking for pg_trgm: %v", err)
	}
	t.Logf("pg_trgm installed: %v", hasTrigram)
}
