package autofile

import (
	"os"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestLoadCandidatesIncludesWritableShares(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
	me, other := "autofile-me@example.com", "autofile-other@example.com"
	cleanup := func() {
		db.DB.Exec(`DELETE FROM collections WHERE owner_id IN ($1, $2)`, me, other)
	}
	cleanup()
	t.Cleanup(cleanup)

	mine, _ := db.CreateCollection(me, "Thesis")
	parent := mine.ID
	child, _ := db.CreateCollectionUnder(me, "Retrieval", &parent)
	archived, _ := db.CreateCollection(me, "Old")
	if err := db.ArchiveCollection(archived.ID, me, true); err != nil {
		t.Fatal(err)
	}
	writable, _ := db.CreateCollection(other, "Lab reading")
	readonly, _ := db.CreateCollection(other, "Read only")
	for id, perm := range map[string]string{writable.ID: "write", readonly.ID: "read"} {
		if _, err := db.DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, $3)`,
			id, me, perm); err != nil {
			t.Fatal(err)
		}
	}

	cands, err := loadCandidatesFromDB(me)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]candidate{}
	for _, c := range cands {
		got[c.ID] = c
	}
	if c, ok := got[child.ID]; !ok || c.Path != "Thesis/Retrieval" || c.Shared {
		t.Errorf("nested owned collection: %+v", c)
	}
	if _, ok := got[archived.ID]; ok {
		t.Error("archived collection offered")
	}
	if c, ok := got[writable.ID]; !ok || !c.Shared {
		t.Errorf("writable share: %+v", c)
	}
	if _, ok := got[readonly.ID]; ok {
		t.Error("read-only share offered")
	}
}
