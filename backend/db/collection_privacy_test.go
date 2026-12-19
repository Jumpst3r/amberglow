package db

import (
	"slices"
	"testing"
)

// A paper in a shared collection is also filed in its uploader's private
// collections, and tagged with their private tags. A collaborator sees only
// the collections they can reach themselves, and no tags; so does the
// collection's owner for a paper a member added. The uploader sees all.
func TestSharedPapersKeepTheirUploadersCollectionsAndTagsPrivate(t *testing.T) {
	requireTestDB(t)
	const (
		owner  = "colpriv-owner@example.com"
		member = "colpriv-member@example.com"
	)
	cleanup := func() {
		for _, u := range []string{owner, member} {
			DB.Exec(`DELETE FROM documents WHERE user_id = $1`, u)
			DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, u)
			DB.Exec(`DELETE FROM tags WHERE user_id = $1`, u)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	shared, err := CreateCollection(owner, "Group reading")
	if err != nil {
		t.Fatal(err)
	}
	ownerPrivate, err := CreateCollection(owner, "Job applications")
	if err != nil {
		t.Fatal(err)
	}
	memberPrivate, err := CreateCollection(member, "Medical")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'write')`, shared.ID, member); err != nil {
		t.Fatal(err)
	}
	var ownerDoc, memberDoc string
	if err := DB.QueryRow(`INSERT INTO documents (user_id, file_name, collection, collection_id) VALUES ($1, 'o.pdf', 'Job applications', $2) RETURNING id`, owner, ownerPrivate.ID).Scan(&ownerDoc); err != nil {
		t.Fatal(err)
	}
	if err := DB.QueryRow(`INSERT INTO documents (user_id, file_name, collection, collection_id) VALUES ($1, 'm.pdf', 'Medical', $2) RETURNING id`, member, memberPrivate.ID).Scan(&memberDoc); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2), ($1, $3), ($4, $2), ($4, $5)`,
		ownerDoc, shared.ID, ownerPrivate.ID, memberDoc, memberPrivate.ID); err != nil {
		t.Fatal(err)
	}
	tag, err := GetOrCreateTag(owner, "interview prep", "#ff0000")
	if err != nil {
		t.Fatal(err)
	}
	if err := SetDocumentTags(ownerDoc, []string{tag.ID}); err != nil {
		t.Fatal(err)
	}

	byID := func(docs []Document) map[string]Document {
		out := map[string]Document{}
		for _, d := range docs {
			out[d.ID] = d
		}
		return out
	}
	hidden := func(who string, d Document, private string) {
		t.Helper()
		if slices.Contains(d.Collections, private) || d.Collection == private || (d.CollectionID != nil && *d.CollectionID != shared.ID) || slices.ContainsFunc(d.CollectionIDs, func(id string) bool { return id != shared.ID }) {
			t.Errorf("%s sees %q: collection %q (%v), collections %v %v", who, private, d.Collection, d.CollectionID, d.Collections, d.CollectionIDs)
		}
		if !slices.Contains(d.Collections, "Group reading") {
			t.Errorf("%s does not see the shared collection: %v", who, d.Collections)
		}
	}

	// The member, reading the shared collection.
	docs, err := ListDocumentsByCollectionIDForUser(shared.ID, member)
	if err != nil {
		t.Fatal(err)
	}
	got := byID(docs)
	hidden("the member", got[ownerDoc], "Job applications")
	if d := got[memberDoc]; !slices.Contains(d.Collections, "Medical") {
		t.Errorf("the member's own paper lost its collections: %v", d.Collections)
	}
	// The owner, in their library and in the shared collection.
	lib, _, err := ListDocumentsWithVersion(owner)
	if err != nil {
		t.Fatal(err)
	}
	hidden("the owner's library", byID(lib)[memberDoc], "Medical")
	if d := byID(lib)[ownerDoc]; !slices.Contains(d.Collections, "Job applications") {
		t.Errorf("the owner's own paper lost its collections: %v", d.Collections)
	}
	docs, err = ListDocumentsByCollectionIDForUser(shared.ID, owner)
	if err != nil {
		t.Fatal(err)
	}
	hidden("the owner's shared view", byID(docs)[memberDoc], "Medical")

	// Tags: the owner's own, the member none.
	if tags, err := ListTagsForDocument(member, ownerDoc); err != nil || len(tags) != 0 {
		t.Errorf("the member sees tags %v (%v)", tags, err)
	}
	if m, err := ListTagsForDocuments(member, []string{ownerDoc}); err != nil || len(m[ownerDoc]) != 0 {
		t.Errorf("the member sees tags %v (%v)", m, err)
	}
	if tags, err := ListTagsForDocument(owner, ownerDoc); err != nil || len(tags) != 1 {
		t.Errorf("the owner sees tags %v (%v)", tags, err)
	}
}
