package db

import (
	"context"
	"testing"
)

// Deleting an account and signing up again with the same identity keeps
// this month's AI spend; another identity starts afresh.
func TestDeletedAccountSpendCarriesToTheSameIdentity(t *testing.T) {
	requireTestDB(t)
	t.Setenv("JWT_SECRET", "test-secret-for-marks")
	ident := Identity{Provider: "github", Subject: "carry-test-4242", Login: "carry-test"}
	other := Identity{Provider: "github", Subject: "carry-test-4343", Login: "carry-other"}
	ids := []string{"carry-test-a", "carry-test-b", "carry-test-c"}
	cleanup := func() {
		for _, id := range ids {
			_, _ = DB.Exec(`DELETE FROM user_identities WHERE user_id = $1`, id)
			_, _ = DB.Exec(`DELETE FROM users WHERE user_id = $1`, id)
			_, _ = DB.Exec(`DELETE FROM ai_usage_events WHERE charged_user_id = $1`, id)
		}
		key := markKey()
		_, _ = DB.Exec(`DELETE FROM deleted_account_marks WHERE identity_hashes && $1::text[]`,
			"{"+identityHashFor(key, ident.Provider, ident.Subject)+"}")
	}
	cleanup()
	t.Cleanup(cleanup)

	committed := func(id string) int64 {
		t.Helper()
		n, err := AICreditsCommittedMicros(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	if ok, err := CreateUserWithIdentity(ids[0], "Carry", "", true, ident); err != nil || !ok {
		t.Fatalf("create: ok=%v err=%v", ok, err)
	}
	if _, err := DB.Exec(`UPDATE users SET signup_source = 'open' WHERE user_id = $1`, ids[0]); err != nil {
		t.Fatal(err)
	}
	if err := InsertAIUsageEvent(AIUsageEvent{ChargedUserID: ids[0], Operation: "answer", EstimatedCostMicros: 700_000}); err != nil {
		t.Fatal(err)
	}
	if got := committed(ids[0]); got != 700_000 {
		t.Fatalf("before deletion: committed %d, want 700000", got)
	}
	if err := DeleteUserAccount(ids[0]); err != nil {
		t.Fatal(err)
	}

	// The deleted admission is still on record for a sign-up cap.
	if n := countRows(t, `SELECT COUNT(*) FROM deleted_account_marks
		WHERE identity_hashes && $1::text[] AND signup_source = 'open' AND approved_at IS NOT NULL`,
		"{"+identityHashFor(markKey(), ident.Provider, ident.Subject)+"}"); n != 1 {
		t.Fatalf("marks for the deleted admission: %d, want 1", n)
	}

	// Same identity, new account: the spend comes back.
	if ok, err := CreateUserWithIdentity(ids[1], "Carry", "", true, ident); err != nil || !ok {
		t.Fatalf("recreate: ok=%v err=%v", ok, err)
	}
	if got := committed(ids[1]); got != 700_000 {
		t.Errorf("recreated account: committed %d, want 700000", got)
	}
	forgetUserLimits(ids[1])
	if c, err := GetAICredits(ids[1]); err != nil || c.UsedCredits != 700 {
		t.Errorf("recreated account: used %d credits (err %v), want 700", c.UsedCredits, err)
	}

	// Deleted again: the carried spend goes into the new mark, not lost.
	if err := InsertAIUsageEvent(AIUsageEvent{ChargedUserID: ids[1], Operation: "answer", EstimatedCostMicros: 100_000}); err != nil {
		t.Fatal(err)
	}
	if err := DeleteUserAccount(ids[1]); err != nil {
		t.Fatal(err)
	}
	if ok, err := CreateUserWithIdentity(ids[2], "Carry", "", true, ident); err != nil || !ok {
		t.Fatalf("recreate again: ok=%v err=%v", ok, err)
	}
	if got := committed(ids[2]); got != 800_000 {
		t.Errorf("second recreation: committed %d, want 800000", got)
	}

	// Someone else starts at zero.
	_, _ = DB.Exec(`DELETE FROM users WHERE user_id = $1`, ids[0])
	if ok, err := CreateUserWithIdentity(ids[0], "Other", "", true, other); err != nil || !ok {
		t.Fatalf("other: ok=%v err=%v", ok, err)
	}
	if got := committed(ids[0]); got != 0 {
		t.Errorf("unrelated account: committed %d, want 0", got)
	}
}
