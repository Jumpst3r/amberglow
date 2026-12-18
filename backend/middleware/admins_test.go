package middleware

import "testing"

func TestAdminEntries(t *testing.T) {
	t.Setenv(AdminUsersEnv, " OctoCat , GitHub:583231,u_abc,,bad:, :x")
	got := AdminEntries()
	want := []AdminEntry{{UserID: "OctoCat"}, {Provider: "github", Subject: "583231"}, {UserID: "u_abc"}}
	if len(got) != len(want) {
		t.Fatalf("AdminEntries() = %+v; want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %+v; want %+v", i, got[i], want[i])
		}
	}
	if !NamedInAdminUsers("octocat") || !NamedInAdminUsers("u_abc") || NamedInAdminUsers("583231") || NamedInAdminUsers("") {
		t.Error("NamedInAdminUsers matches the wrong keys")
	}
	if !IsAdminIdentity("github", "583231") || IsAdminIdentity("google", "583231") || IsAdminIdentity("github", "1") {
		t.Error("IsAdminIdentity matches the wrong identities")
	}
}

func TestResolveRoleByKey(t *testing.T) {
	forgetAdminIdentities()
	t.Setenv(AdminUsersEnv, "boss,github:1")
	if ResolveRole("boss") != "admin" {
		t.Error("listed key is not an admin")
	}
	// Keys are exact: the case-insensitive match only keeps them from being
	// handed out.
	if ResolveRole("Boss") != "user" || ResolveRole("") != "user" || ResolveRole("github:1") != "user" {
		t.Error("an unlisted key is an admin")
	}
}
