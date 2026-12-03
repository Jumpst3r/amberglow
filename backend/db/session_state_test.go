package db

import "testing"

// A revocation made through this process must reach its own next request at
// once, not after the session-state cache expires.
func TestSessionStateCacheDropsOnLocalWrites(t *testing.T) {
	requireTestDB(t)
	const user = "session-cache-0000@example.test"
	if _, err := DB.Exec(`INSERT INTO users (user_id, status) VALUES ($1, 'pending') ON CONFLICT (user_id) DO UPDATE SET status = 'pending', token_version = 0`, user); err != nil {
		t.Fatalf("seeding user: %v", err)
	}
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM users WHERE user_id = $1`, user); forgetSessionState(user) })

	status, tv, err := GetStatusAndTokenVersionCached(user)
	if err != nil || status != UserStatusPending || tv != 0 {
		t.Fatalf("first read = %q, %d, %v", status, tv, err)
	}

	if err := ApproveUser(user); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if status, _, _ := GetStatusAndTokenVersionCached(user); status != UserStatusApproved {
		t.Fatalf("after approve, cached status = %q, want approved", status)
	}

	if err := BumpTokenVersion(user); err != nil {
		t.Fatalf("bump: %v", err)
	}
	if _, tv, _ := GetStatusAndTokenVersionCached(user); tv != 1 {
		t.Fatalf("after bump, cached token version = %d, want 1", tv)
	}

	if err := DeleteUserAccount(user); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, _, err := GetStatusAndTokenVersionCached(user); err != ErrUserNotFound {
		t.Fatalf("after delete, err = %v, want ErrUserNotFound", err)
	}
}
