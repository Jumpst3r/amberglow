package db

import "testing"

const tagOwner = "tag-owner@example.com"

func cleanupTags(t *testing.T) {
	t.Cleanup(func() {
		DB.Exec(`DELETE FROM documents WHERE user_id = $1`, tagOwner)
		DB.Exec(`DELETE FROM tags WHERE user_id = $1`, tagOwner)
	})
}

func seedTagDoc(t *testing.T, id string) {
	t.Helper()
	if _, err := DB.Exec(`INSERT INTO documents (id, file_name, description, user_id, user_name)
		VALUES ($1, 'x.pdf', 'X', $2, 'Tag Owner')`, id, tagOwner); err != nil {
		t.Fatalf("seeding %s: %v", id, err)
	}
}

// Tag names match case-insensitively, so an agent tagging from memory reuses
// "TEE" rather than splitting the label across spellings.
func TestGetOrCreateTagIsCaseInsensitive(t *testing.T) {
	requireTestDB(t)
	cleanupTags(t)
	a, err := GetOrCreateTag(tagOwner, "TEE", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := GetOrCreateTag(tagOwner, "tee", "")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != b.ID || b.Name != "TEE" {
		t.Errorf("tee created %q (%s), want the existing TEE (%s)", b.Name, b.ID, a.ID)
	}
	if got, _ := GetTagByName(tagOwner, "tEe"); got == nil || got.ID != a.ID {
		t.Errorf("GetTagByName did not find TEE: %+v", got)
	}
}

func TestRenameTagMergesIntoAnExistingName(t *testing.T) {
	requireTestDB(t)
	cleanupTags(t)
	const d1, d2 = "dddddddd-0000-0000-0000-00000000a001", "dddddddd-0000-0000-0000-00000000a002"
	seedTagDoc(t, d1)
	seedTagDoc(t, d2)
	keep, _ := GetOrCreateTag(tagOwner, "Attacks", "")
	typo, _ := GetOrCreateTag(tagOwner, "Atacks", "")
	if err := SetDocumentTags(d1, []string{keep.ID}); err != nil {
		t.Fatal(err)
	}
	if err := SetDocumentTags(d2, []string{typo.ID}); err != nil {
		t.Fatal(err)
	}

	got, merged, err := RenameTag(tagOwner, typo.ID, "attacks")
	if err != nil {
		t.Fatalf("RenameTag: %v", err)
	}
	if !merged || got.ID != keep.ID {
		t.Errorf("RenameTag = %+v merged=%v; want a merge into %s", got, merged, keep.ID)
	}
	usage, err := ListTagUsage(tagOwner)
	if err != nil {
		t.Fatal(err)
	}
	if len(usage) != 1 || usage[0].ID != keep.ID || usage[0].DocumentCount != 2 {
		t.Errorf("usage after merge = %+v; want Attacks on 2 documents", usage)
	}

	// A plain rename.
	got, merged, err = RenameTag(tagOwner, keep.ID, "Side Channels")
	if err != nil || merged || got.Name != "Side Channels" {
		t.Errorf("RenameTag = %+v, %v, %v", got, merged, err)
	}
}
