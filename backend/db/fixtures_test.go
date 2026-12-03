// Fixture conventions for the packages whose tests share one database.
//
// go test runs packages in parallel and CI points all of them at a single
// scratch database, so a document id hard-coded in two packages is two tests
// racing for one primary key. Every package therefore owns a slot in the
// second group of its fixture UUIDs — db is 0000, library 0001, user 0002,
// admin 0003 — and a new fixture takes the slot of the package it lives in.

package db

import "testing"

// fileFixtureDocument records a fixture paper's collection membership the way
// the application records it. document_collections is the authoritative set
// (documents.collection_id is a legacy pointer that membership reads ignore),
// so a fixture that sets only collection_id creates a paper nobody but its
// uploader can reach.
func fileFixtureDocument(t *testing.T, documentID, collectionID string) {
	t.Helper()
	if collectionID == "" {
		return
	}
	if _, err := DB.Exec(`
		INSERT INTO document_collections (document_id, collection_id)
		VALUES ($1, $2) ON CONFLICT DO NOTHING`, documentID, collectionID); err != nil {
		t.Fatalf("filing fixture document %s into collection %s: %v", documentID, collectionID, err)
	}
}
