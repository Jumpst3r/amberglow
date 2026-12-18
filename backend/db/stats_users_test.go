package db

import "testing"

// The overview's user count is the Users page's: accounts, not every id that
// owns a paper or a chat.
func TestDashboardStatsCountsAccounts(t *testing.T) {
	requireTestDB(t)
	const account, shelf = "stats-users-account", "stats-users-example-shelf"
	cleanup := func() {
		DB.Exec(`DELETE FROM documents WHERE user_id IN ($1, $2)`, account, shelf)
		DB.Exec(`DELETE FROM conversations WHERE user_email IN ($1, $2)`, account, shelf)
		DB.Exec(`DELETE FROM users WHERE user_id IN ($1, $2)`, account, shelf)
	}
	cleanup()
	defer cleanup()

	if _, err := DB.Exec(`INSERT INTO users (user_id, username, status) VALUES ($1, $1, 'approved')`, account); err != nil {
		t.Fatalf("seeding account: %v", err)
	}
	// Papers and a chat owned by an id with no account.
	if _, err := DB.Exec(`INSERT INTO documents (id, file_name, user_id, user_name) VALUES
		('d0c73333-0000-4000-8000-000000000001', 'a.pdf', $1, 'Examples')`, shelf); err != nil {
		t.Fatalf("seeding shelf paper: %v", err)
	}
	if _, err := DB.Exec(`INSERT INTO conversations (id, user_email, query, answer) VALUES ('c0c73333-0000-4000-8000-000000000001', $1, 'q', 'a')`, shelf); err != nil {
		t.Fatalf("seeding shelf chat: %v", err)
	}

	stats, err := GetDashboardStats()
	if err != nil {
		t.Fatalf("GetDashboardStats: %v", err)
	}
	var accounts int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&accounts); err != nil {
		t.Fatal(err)
	}
	if stats.TotalUsers != accounts {
		t.Errorf("total_users = %d, want the %d accounts", stats.TotalUsers, accounts)
	}
	page, err := ListUsersOverview(0, 0)
	if err != nil {
		t.Fatalf("ListUsersOverview: %v", err)
	}
	if stats.TotalUsers != page.Total {
		t.Errorf("overview says %d users, Users page %d", stats.TotalUsers, page.Total)
	}
}
