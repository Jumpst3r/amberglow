package db

import "testing"

// The research opt-out is its own switch: it keeps answers from searching
// OpenAlex without touching OpenAlex metadata lookups, a profile save leaves
// it alone, and an account that never set it researches as before.
func TestResearchOpenAlexOptOut(t *testing.T) {
	requireTestDB(t)
	const user = "research-prefs@example.com"
	if _, err := DB.Exec(`INSERT INTO users (user_id, username, status) VALUES ($1, $1, 'approved') ON CONFLICT DO NOTHING`, user); err != nil {
		t.Fatalf("seeding user: %v", err)
	}
	t.Cleanup(func() {
		DB.Exec(`DELETE FROM user_preferences WHERE user_id = $1`, user)
		DB.Exec(`DELETE FROM users WHERE user_id = $1`, user)
	})

	if ok, err := ResearchMaySearchOpenAlex(user); err != nil || !ok {
		t.Fatalf("no preferences row: allowed %v, err %v; want allowed", ok, err)
	}

	if err := SetIntegrationPrefs(user, &IntegrationPrefs{DisableResearchOpenAlex: true}); err != nil {
		t.Fatal(err)
	}
	p, err := GetIntegrationPrefsStruct(user)
	if err != nil || !p.DisableResearchOpenAlex || p.DisableOpenAlex {
		t.Fatalf("prefs = %+v, %v; want only research turned off", p, err)
	}
	if ok, _ := ResearchMaySearchOpenAlex(user); ok {
		t.Error("research must not search OpenAlex once turned off")
	}

	// A profile save does not write the switch back.
	if err := SetUserProfile(user, &UserProfile{DisplayName: "R"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := GetIntegrationPrefsStruct(user); !p.DisableResearchOpenAlex {
		t.Error("a profile save turned research's OpenAlex searches back on")
	}
	if prof, _ := GetUserProfile(user); !prof.DisableResearchOpenAlex {
		t.Error("the profile (and so the account export) must show the switch")
	}

	// OpenAlex off altogether also keeps research inside the library.
	if err := SetIntegrationPrefs(user, &IntegrationPrefs{DisableOpenAlex: true}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := ResearchMaySearchOpenAlex(user); ok {
		t.Error("with OpenAlex off, research must not search it")
	}
}
