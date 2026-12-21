package db

import "testing"

// An account created again under the same id does not take over the token
// generation of the one deleted before it.
func TestRecreatedAccountStartsOnANewTokenGeneration(t *testing.T) {
	requireTestDB(t)
	const id = "tv-recreate-test"
	ident := Identity{Provider: "github", Subject: "tv-recreate-1", Login: id}
	_ = DeleteUserAccount(id)
	t.Cleanup(func() { _ = DeleteUserAccount(id) })
	seen := map[int]bool{}
	for i := 0; i < 3; i++ {
		if ok, err := CreateUserWithIdentity(id, id, "", true, ident); err != nil || !ok {
			t.Fatalf("create %d: ok=%v err=%v", i, ok, err)
		}
		tv, err := GetTokenVersion(id)
		if err != nil {
			t.Fatal(err)
		}
		if tv <= 0 || seen[tv] {
			t.Fatalf("incarnation %d starts on token version %d (seen before: %v)", i, tv, seen[tv])
		}
		seen[tv] = true
		if err := DeleteUserAccount(id); err != nil {
			t.Fatal(err)
		}
	}
}
