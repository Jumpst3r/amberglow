package db

import "testing"

// countRows runs a COUNT(*) query and fails the test on error.
func countRows(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := DB.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// Deleting an account must leave nothing keyed to it, so that signing in again
// with the same identity is indistinguishable from a first sign-in.
func TestDeleteUserAccountLeavesNoResidue(t *testing.T) {
	requireTestDB(t)
	const user = "delete-residue-user@example.test"
	const owner = "delete-residue-owner@example.test"

	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM collections WHERE owner_id IN ($1, $2)`,
			`DELETE FROM documents WHERE user_id IN ($1, $2)`,
			`DELETE FROM collection_folders WHERE owner_id IN ($1, $2)`,
			`DELETE FROM discovery_feedback WHERE user_id IN ($1, $2)`,
			`DELETE FROM discovery_insights WHERE user_id IN ($1, $2)`,
			`DELETE FROM discovery_ranking_queue WHERE user_id IN ($1, $2)`,
			`DELETE FROM pending_uploads WHERE user_id IN ($1, $2)`,
			`DELETE FROM enrichment_queue WHERE user_id IN ($1, $2)`,
			`DELETE FROM conversations WHERE user_email IN ($1, $2)`,
			`DELETE FROM user_preferences WHERE user_id IN ($1, $2)`,
			`DELETE FROM users WHERE user_id IN ($1, $2)`,
			`DELETE FROM jobs WHERE user_id IN ($1, $2)`,
			`DELETE FROM ai_usage_events WHERE charged_user_id IN ($1, $2)`,
			`DELETE FROM rag_query_metrics WHERE user_id IN ($1, $2)`,
		} {
			_, _ = DB.Exec(q, user, owner)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := DB.Exec(q, args...); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
	}

	mustExec(`INSERT INTO users (user_id, username, status) VALUES ($1, $1, 'approved'), ($2, $2, 'approved')`, user, owner)
	mustExec(`INSERT INTO user_preferences (user_id, onboarding_completed) VALUES ($1, TRUE)`, user)

	// A collection owned by someone else, with a document in it, that the
	// deleted user participates in.
	var otherColl, otherDoc string
	if err := DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, 'shared') RETURNING id`, owner).Scan(&otherColl); err != nil {
		t.Fatal(err)
	}
	if err := DB.QueryRow(`INSERT INTO documents (user_id, file_name) VALUES ($1, 'x.pdf') RETURNING id`, owner).Scan(&otherDoc); err != nil {
		t.Fatal(err)
	}
	mustExec(`INSERT INTO collection_members (collection_id, user_id) VALUES ($1, $2)`, otherColl, user)
	mustExec(`INSERT INTO collection_activity (collection_id, user_id, action) VALUES ($1, $2, 'added')`, otherColl, user)
	mustExec(`INSERT INTO shared_read_later (user_id, document_id) VALUES ($1, $2)`, user, otherDoc)
	mustExec(`INSERT INTO collection_share_links (collection_id, token, created_by) VALUES ($1, 'residue-share-token', $2)`, otherColl, user)

	// Per-user state with no foreign key.
	mustExec(`INSERT INTO collection_folders (owner_id, name) VALUES ($1, 'folder')`, user)
	mustExec(`INSERT INTO discovery_feedback (user_id, collection, doi, state) VALUES ($1, 'c', '10.1/x', 'hidden')`, user)
	mustExec(`INSERT INTO discovery_insights (user_id, collection) VALUES ($1, 'c')`, user)
	mustExec(`INSERT INTO discovery_excluded_collections (user_id, collection_id) VALUES ($1, $2)`, user, otherColl)
	mustExec(`INSERT INTO discovery_ranking_queue (user_id, collection) VALUES ($1, 'c')`, user)
	mustExec(`INSERT INTO pending_uploads (user_id, file_name, token) VALUES ($1, 'f.pdf', 'residue-upload-token')`, user)
	mustExec(`INSERT INTO jobs (user_id, type) VALUES ($1, 'pdf')`, user)
	mustExec(`INSERT INTO enrichment_queue (user_id, doc_id, job_id) VALUES ($1, 'd', 'j')`, user)

	var convID string
	if err := DB.QueryRow(`INSERT INTO conversations (id, user_email, query) VALUES (gen_random_uuid(), $1, 'q') RETURNING id`, user).Scan(&convID); err != nil {
		t.Fatal(err)
	}
	mustExec(`INSERT INTO conversation_share_links (conversation_id, token, created_by) VALUES ($1, 'residue-conv-token', $2)`, convID, user)

	// Metrics outlive the account but must be detached from it.
	mustExec(`INSERT INTO ai_usage_events (charged_user_id, provider, total_tokens) VALUES ($1, 'p', 7)`, user)
	mustExec(`INSERT INTO rag_query_metrics (user_id, conversation_id) VALUES ($1, 'c')`, user)

	if err := DeleteUserAccount(user); err != nil {
		t.Fatalf("DeleteUserAccount: %v", err)
	}

	for name, q := range map[string]string{
		"users":                          `SELECT COUNT(*) FROM users WHERE user_id = $1`,
		"user_preferences":               `SELECT COUNT(*) FROM user_preferences WHERE user_id = $1`,
		"collection_members":             `SELECT COUNT(*) FROM collection_members WHERE user_id = $1`,
		"collection_activity":            `SELECT COUNT(*) FROM collection_activity WHERE user_id = $1`,
		"shared_read_later":              `SELECT COUNT(*) FROM shared_read_later WHERE user_id = $1`,
		"collection_share_links":         `SELECT COUNT(*) FROM collection_share_links WHERE created_by = $1`,
		"collection_folders":             `SELECT COUNT(*) FROM collection_folders WHERE owner_id = $1`,
		"discovery_feedback":             `SELECT COUNT(*) FROM discovery_feedback WHERE user_id = $1`,
		"discovery_insights":             `SELECT COUNT(*) FROM discovery_insights WHERE user_id = $1`,
		"discovery_ranking_queue":        `SELECT COUNT(*) FROM discovery_ranking_queue WHERE user_id = $1`,
		"discovery_excluded_collections": `SELECT COUNT(*) FROM discovery_excluded_collections WHERE user_id = $1`,
		"pending_uploads":                `SELECT COUNT(*) FROM pending_uploads WHERE user_id = $1`,
		"jobs":                           `SELECT COUNT(*) FROM jobs WHERE user_id = $1`,
		"enrichment_queue":               `SELECT COUNT(*) FROM enrichment_queue WHERE user_id = $1`,
		"conversations":                  `SELECT COUNT(*) FROM conversations WHERE user_email = $1`,
		"conversation_share_links":       `SELECT COUNT(*) FROM conversation_share_links WHERE created_by = $1`,
		"ai_usage_events":                `SELECT COUNT(*) FROM ai_usage_events WHERE charged_user_id = $1`,
		"rag_query_metrics":              `SELECT COUNT(*) FROM rag_query_metrics WHERE user_id = $1`,
	} {
		if n := countRows(t, q, user); n != 0 {
			t.Errorf("%s: %d row(s) still reference the deleted user", name, n)
		}
	}

	// What belongs to other people must survive.
	if n := countRows(t, `SELECT COUNT(*) FROM collections WHERE id = $1`, otherColl); n != 1 {
		t.Errorf("another user's collection was removed")
	}
	if n := countRows(t, `SELECT COUNT(*) FROM documents WHERE id = $1`, otherDoc); n != 1 {
		t.Errorf("another user's document was removed")
	}
	// Usage rows are kept, unattributed.
	if n := countRows(t, `SELECT COUNT(*) FROM ai_usage_events WHERE charged_user_id = '' AND total_tokens = 7`); n < 1 {
		t.Errorf("ai usage row was not kept as unattributed")
	}
}
