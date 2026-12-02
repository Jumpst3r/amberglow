package db

import (
	"errors"
	"sort"
	"testing"
)

// Nesting is a claim about three things at once: what a collection contains,
// who can see it, and what shape the tree is allowed to take. These pin all
// three against a real database, because every one of them is a recursive
// query rather than a rule that could be table-tested.

const (
	nestOwner  = "nest-owner@example.com"
	nestReader = "nest-reader@example.com"
	nestOther  = "nest-other@example.com"
)

// nestTree builds this library and returns the collection ids by name:
//
//	Thesis
//	  Related Work
//	    Seminal
//	  Drafts
//	Teaching
//	  Drafts            (same name, different parent — legal now)
func nestTree(t *testing.T) map[string]string {
	t.Helper()
	ids := map[string]string{}
	create := func(key, name, parentKey string) {
		t.Helper()
		var parent *string
		if parentKey != "" {
			id := ids[parentKey]
			parent = &id
		}
		col, err := CreateCollectionUnder(nestOwner, name, parent)
		if err != nil {
			t.Fatalf("creating %q: %v", key, err)
		}
		ids[key] = col.ID
	}
	create("thesis", "Thesis", "")
	create("related", "Related Work", "thesis")
	create("seminal", "Seminal", "related")
	create("drafts", "Drafts", "thesis")
	create("teaching", "Teaching", "")
	create("teachingDrafts", "Drafts", "teaching")

	t.Cleanup(func() {
		DB.Exec(`DELETE FROM documents WHERE user_id = ANY($1)`, []string{nestOwner, nestOther})
		DB.Exec(`DELETE FROM collection_members WHERE user_id = ANY($1)`, []string{nestReader, nestOther})
		DB.Exec(`DELETE FROM collections WHERE owner_id = ANY($1)`, []string{nestOwner, nestOther})
	})
	return ids
}

func seedNestedDoc(t *testing.T, docID, title, collectionID string) {
	t.Helper()
	path, err := CollectionPath(collectionID)
	if err != nil {
		t.Fatalf("resolving the path of %s: %v", collectionID, err)
	}
	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name,
		                       collection, collection_id, page_count)
		VALUES ($1, $2, $3, 'A. Author', $4, 'Nest Owner', $5, $6, 4)`,
		docID, title+".pdf", title, nestOwner, path, collectionID); err != nil {
		t.Fatalf("seeding document %q: %v", title, err)
	}
	fileFixtureDocument(t, docID, collectionID)
}

func TestSiblingsMayShareANameAcrossParents(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	if ids["drafts"] == ids["teachingDrafts"] {
		t.Fatal("two collections named Drafts under different parents collapsed into one row")
	}
	for key, want := range map[string]string{
		"thesis":         "Thesis",
		"related":        "Thesis/Related Work",
		"seminal":        "Thesis/Related Work/Seminal",
		"drafts":         "Thesis/Drafts",
		"teachingDrafts": "Teaching/Drafts",
	} {
		got, err := CollectionPath(ids[key])
		if err != nil {
			t.Fatalf("CollectionPath(%s): %v", key, err)
		}
		if got != want {
			t.Errorf("CollectionPath(%s) = %q, want %q", key, got, want)
		}
	}
}

func TestCollectionSubtreeAndAncestorIDs(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	subtree, err := CollectionSubtreeIDs(ids["thesis"])
	if err != nil {
		t.Fatalf("CollectionSubtreeIDs: %v", err)
	}
	want := []string{ids["thesis"], ids["related"], ids["seminal"], ids["drafts"]}
	sort.Strings(subtree)
	sort.Strings(want)
	if len(subtree) != len(want) {
		t.Fatalf("subtree of Thesis = %v, want %v", subtree, want)
	}
	for i := range want {
		if subtree[i] != want[i] {
			t.Fatalf("subtree of Thesis = %v, want %v", subtree, want)
		}
	}

	ancestors, err := CollectionAncestorIDs(ids["seminal"])
	if err != nil {
		t.Fatalf("CollectionAncestorIDs: %v", err)
	}
	// Nearest parent first, and the collection itself is never its own
	// ancestor.
	if len(ancestors) != 2 || ancestors[0] != ids["related"] || ancestors[1] != ids["thesis"] {
		t.Errorf("ancestors of Seminal = %v, want [Related Work, Thesis]", ancestors)
	}
}

func TestMoveCollectionRejectsCycles(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	thesis, seminal := ids["thesis"], ids["seminal"]
	if err := MoveCollection(thesis, nestOwner, &seminal); !errors.Is(err, ErrCollectionCycle) {
		t.Errorf("moving Thesis under its own grandchild = %v, want ErrCollectionCycle", err)
	}
	if err := MoveCollection(thesis, nestOwner, &thesis); !errors.Is(err, ErrCollectionCycle) {
		t.Errorf("moving Thesis under itself = %v, want ErrCollectionCycle", err)
	}
	// The rejected moves must leave the tree exactly as it was.
	if path, _ := CollectionPath(seminal); path != "Thesis/Related Work/Seminal" {
		t.Errorf("after the rejected moves Seminal is at %q", path)
	}
}

func TestMoveCollectionRespectsTheDepthCap(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	// A chain exactly MaxCollectionDepth deep, built under Teaching.
	parent := ids["teaching"]
	deepest := parent
	for i := CollectionPathDepth("Teaching"); i < MaxCollectionDepth; i++ {
		col, err := CreateCollectionUnder(nestOwner, "Level", &parent)
		if err != nil {
			t.Fatalf("building the deep chain at level %d: %v", i, err)
		}
		parent, deepest = col.ID, col.ID
	}
	if _, err := CreateCollectionUnder(nestOwner, "One Too Far", &deepest); !errors.Is(err, ErrCollectionTooDeep) {
		t.Errorf("creating past the cap = %v, want ErrCollectionTooDeep", err)
	}
	// Moving a two-level subtree under the deepest node would put its leaf
	// past the cap even though the node itself would fit.
	related := ids["related"]
	if err := MoveCollection(related, nestOwner, &deepest); !errors.Is(err, ErrCollectionTooDeep) {
		t.Errorf("moving a subtree past the cap = %v, want ErrCollectionTooDeep", err)
	}
}

func TestMoveCollectionRewritesDescendantPaths(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000001", "A Seminal Paper", ids["seminal"])

	teaching := ids["teaching"]
	if err := MoveCollection(ids["related"], nestOwner, &teaching); err != nil {
		t.Fatalf("moving Related Work under Teaching: %v", err)
	}
	changed, err := SyncSubtreeDocumentPaths(ids["related"])
	if err != nil {
		t.Fatalf("SyncSubtreeDocumentPaths: %v", err)
	}
	if len(changed) != 1 || changed[0].Path != "Teaching/Related Work/Seminal" {
		t.Fatalf("rewritten document paths = %v, want one at Teaching/Related Work/Seminal", changed)
	}
	var stored string
	if err := DB.QueryRow(`SELECT collection FROM documents WHERE id = $1`,
		"cccccccc-0000-4000-8000-000000000001").Scan(&stored); err != nil {
		t.Fatalf("reading the document back: %v", err)
	}
	if stored != "Teaching/Related Work/Seminal" {
		t.Errorf("documents.collection = %q, want %q", stored, "Teaching/Related Work/Seminal")
	}
}

// The headline requirement: a share on a parent grants the same permission on
// every descendant, and revoking it takes the whole subtree away again.
func TestSharingAParentReachesItsWholeSubtree(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	if _, err := DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission)
		VALUES ($1, $2, 'read')`, ids["thesis"], nestReader); err != nil {
		t.Fatalf("sharing Thesis: %v", err)
	}

	shared, err := ListSharedCollectionsForUser(nestReader)
	if err != nil {
		t.Fatalf("listing shared collections: %v", err)
	}
	if len(shared) != 1 || shared[0].ID != ids["thesis"] {
		t.Fatalf("shared roots = %#v, want only Thesis", shared)
	}
	if len(shared[0].Children) != 2 {
		t.Fatalf("shared children = %#v, want Related Work and Drafts", shared[0].Children)
	}
	sharedChildren := map[string]SharedCollection{}
	for _, child := range shared[0].Children {
		sharedChildren[child.Name] = child
	}
	if sharedChildren["Related Work"].ID != ids["related"] || sharedChildren["Drafts"].ID != ids["drafts"] {
		t.Fatalf("shared children = %#v, want Related Work and Drafts", shared[0].Children)
	}
	if len(sharedChildren["Related Work"].Children) != 1 || sharedChildren["Related Work"].Children[0].Name != "Seminal" {
		t.Fatalf("shared grandchild tree = %#v, want Seminal under Related Work", sharedChildren["Related Work"].Children)
	}

	preview, err := CollectionPreviewTree(ids["thesis"])
	if err != nil {
		t.Fatalf("building public collection preview: %v", err)
	}
	if preview.Name != "Thesis" || len(preview.Children) != 2 {
		t.Fatalf("public collection preview = %#v, want Thesis with two children", preview)
	}

	for _, key := range []string{"thesis", "related", "seminal", "drafts"} {
		perm, err := EffectiveMemberPermission(nestReader, ids[key])
		if err != nil {
			t.Fatalf("EffectiveMemberPermission(%s): %v", key, err)
		}
		if perm != "read" {
			t.Errorf("permission on %s = %q, want %q", key, perm, "read")
		}
		ok, err := UserHasCollectionAccess(nestReader, ids[key], "read")
		if err != nil || !ok {
			t.Errorf("read access to %s = %v (err %v), want true", key, ok, err)
		}
		// A read share never becomes a write one on the way down.
		if ok, _ := UserHasCollectionAccess(nestReader, ids[key], "write"); ok {
			t.Errorf("%s granted write access from a read share", key)
		}
	}

	// And nothing outside that subtree.
	for _, key := range []string{"teaching", "teachingDrafts"} {
		if ok, _ := UserHasCollectionAccess(nestReader, ids[key], "read"); ok {
			t.Errorf("%s is visible to someone who was only shared Thesis", key)
		}
	}

	// A share deeper in the tree grants nothing above it.
	if _, err := DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission)
		VALUES ($1, $2, 'write')`, ids["teachingDrafts"], nestOther); err != nil {
		t.Fatalf("sharing Teaching/Drafts: %v", err)
	}
	if ok, _ := UserHasCollectionAccess(nestOther, ids["teaching"], "read"); ok {
		t.Error("a share on a child leaked read access to its parent")
	}

	// Revoking the parent share removes access to the whole subtree.
	if _, err := DB.Exec(`DELETE FROM collection_members WHERE collection_id = $1 AND user_id = $2`,
		ids["thesis"], nestReader); err != nil {
		t.Fatalf("revoking the share: %v", err)
	}
	for _, key := range []string{"thesis", "related", "seminal", "drafts"} {
		if ok, _ := UserHasCollectionAccess(nestReader, ids[key], "read"); ok {
			t.Errorf("%s is still readable after the parent share was revoked", key)
		}
	}
}

// A parent share may be read-only while a separately accepted child link is
// writable. The shared tree must expose that child once, with its effective
// permission, rather than as two overlapping roots or as a read-only child.
func TestSharedTreeUsesEffectiveChildPermission(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	if _, err := DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission)
		VALUES ($1, $2, 'read'), ($3, $2, 'write')`, ids["thesis"], nestReader, ids["related"]); err != nil {
		t.Fatalf("creating overlapping shares: %v", err)
	}

	shared, err := ListSharedCollectionsForUser(nestReader)
	if err != nil {
		t.Fatalf("listing shared collections: %v", err)
	}
	if len(shared) != 1 || shared[0].ID != ids["thesis"] {
		t.Fatalf("shared roots = %#v, want only Thesis", shared)
	}
	if len(shared[0].Children) != 2 {
		t.Fatalf("shared children = %#v, want Related Work and Drafts", shared[0].Children)
	}
	var related *SharedCollection
	for i := range shared[0].Children {
		if shared[0].Children[i].ID == ids["related"] {
			related = &shared[0].Children[i]
			break
		}
	}
	if related == nil || related.Permission != "write" {
		t.Fatalf("Related Work permission = %#v, want write", related)
	}
	if len(related.Children) != 1 || related.Children[0].Permission != "write" {
		t.Fatalf("Seminal permission = %#v, want inherited write", related.Children)
	}
}

// The library is not the only read that asks "can this user see this paper".
// Discovery, the citation graph and the DOI index each carry their own
// accessible-documents predicate, and a share on a parent has to mean the same
// thing to all of them — otherwise a collaborator sees a paper in the library
// that vanishes from every feature built on it.
func TestSharedSubtreeDocumentsAreAccessibleToTheOtherReads(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000041", "Seminal Paper", ids["seminal"])
	if _, err := DB.Exec(`UPDATE documents SET doi = '10.1000/seminal' WHERE id = $1`,
		"cccccccc-0000-4000-8000-000000000041"); err != nil {
		t.Fatalf("giving the paper a DOI: %v", err)
	}
	if _, err := DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission)
		VALUES ($1, $2, 'read')`, ids["thesis"], nestReader); err != nil {
		t.Fatalf("sharing Thesis: %v", err)
	}

	dois, err := ListDocumentDOIsByUserID(nestReader)
	if err != nil {
		t.Fatalf("ListDocumentDOIsByUserID: %v", err)
	}
	if _, ok := dois["10.1000/seminal"]; !ok {
		t.Error("a paper two levels below a shared collection is invisible to the DOI index")
	}

	cols, err := GetDiscoveryCollections(nestReader)
	if err != nil {
		t.Fatalf("GetDiscoveryCollections: %v", err)
	}
	var found bool
	for _, col := range cols {
		if col.Name == "Thesis/Related Work/Seminal" {
			found = true
		}
	}
	if !found {
		t.Errorf("discovery does not offer a collection inside a shared one; got %v", cols)
	}

	// Someone with no share sees neither.
	otherDOIs, err := ListDocumentDOIsByUserID(nestOther)
	if err != nil {
		t.Fatalf("ListDocumentDOIsByUserID for a stranger: %v", err)
	}
	if _, ok := otherDOIs["10.1000/seminal"]; ok {
		t.Error("a paper in an unshared collection reached someone with no membership")
	}
}

// The strongest membership on the path wins, so a write share on a parent is
// not weakened by a read share further down.
func TestEffectivePermissionTakesTheStrongestOnThePath(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	if _, err := DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission)
		VALUES ($1, $2, 'write'), ($3, $2, 'read')`,
		ids["thesis"], nestReader, ids["related"]); err != nil {
		t.Fatalf("sharing Thesis and Related Work: %v", err)
	}
	perm, err := EffectiveMemberPermission(nestReader, ids["seminal"])
	if err != nil {
		t.Fatalf("EffectiveMemberPermission: %v", err)
	}
	if perm != "write" {
		t.Errorf("permission on Seminal = %q, want %q", perm, "write")
	}
}

func TestOpeningACollectionShowsItsDescendantsDocuments(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000011", "Thesis Paper", ids["thesis"])
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000012", "Related Paper", ids["related"])
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000013", "Seminal Paper", ids["seminal"])
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000014", "Teaching Paper", ids["teaching"])

	docs, err := ListDocumentsByCollectionIDForUser(ids["thesis"], nestOwner)
	if err != nil {
		t.Fatalf("ListDocumentsByCollectionIDForUser: %v", err)
	}
	if len(docs) != 3 {
		t.Errorf("opening Thesis shows %d documents, want 3 (its own plus its descendants')", len(docs))
	}
	count, err := CountDocumentsByCollectionID(ids["thesis"])
	if err != nil {
		t.Fatalf("CountDocumentsByCollectionID: %v", err)
	}
	if count != 3 {
		t.Errorf("Thesis counts %d documents, want 3", count)
	}

	// A leaf still shows only its own.
	leaf, err := ListDocumentsByCollectionIDForUser(ids["seminal"], nestOwner)
	if err != nil {
		t.Fatalf("ListDocumentsByCollectionIDForUser(Seminal): %v", err)
	}
	if len(leaf) != 1 {
		t.Errorf("opening Seminal shows %d documents, want 1", len(leaf))
	}

	// A trashed paper drops out of both, the same as in a flat library.
	if _, err := DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`,
		"cccccccc-0000-4000-8000-000000000013"); err != nil {
		t.Fatalf("trashing the seminal paper: %v", err)
	}
	if count, _ := CountDocumentsByCollectionID(ids["thesis"]); count != 2 {
		t.Errorf("Thesis counts %d documents after one was trashed, want 2", count)
	}
}

func TestSharePreviewIncludesCuratedDescendantDocuments(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000031", "Root Paper", ids["thesis"])
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000032", "Nested Paper", ids["seminal"])

	selected, err := PreviewDocumentsByIDs(ids["thesis"], []string{
		"cccccccc-0000-4000-8000-000000000032",
		"cccccccc-0000-4000-8000-000000000031",
	})
	if err != nil {
		t.Fatalf("PreviewDocumentsByIDs: %v", err)
	}
	if len(selected) != 2 {
		t.Fatalf("curated preview returned %d documents, want 2", len(selected))
	}
	if selected[0].ID != "cccccccc-0000-4000-8000-000000000032" || selected[1].ID != "cccccccc-0000-4000-8000-000000000031" {
		t.Errorf("curated preview order = [%s, %s], want nested paper first", selected[0].ID, selected[1].ID)
	}

	recent, err := PreviewDocumentsByCollectionID(ids["thesis"], 6)
	if err != nil {
		t.Fatalf("PreviewDocumentsByCollectionID: %v", err)
	}
	if len(recent) != 2 {
		t.Errorf("default preview returned %d documents, want 2 including descendants", len(recent))
	}
}

func TestBibliographyOfAParentIncludesDescendants(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000021", "Thesis Paper", ids["thesis"])
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000022", "Seminal Paper", ids["seminal"])
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000023", "Teaching Paper", ids["teaching"])

	docs, err := ListDocumentsForCitationBySubtree(nestOwner, ids["thesis"])
	if err != nil {
		t.Fatalf("ListDocumentsForCitationBySubtree: %v", err)
	}
	if len(docs) != 2 {
		t.Errorf("the bibliography of Thesis holds %d documents, want 2", len(docs))
	}
}

func TestDeletingACollectionLiftsItsChildren(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000031", "Seminal Paper", ids["seminal"])

	if err := DeleteCollection(ids["related"], nestOwner); err != nil {
		t.Fatalf("deleting Related Work: %v", err)
	}

	// Seminal survived the delete and now sits where its parent did.
	seminal, err := GetCollectionByID(ids["seminal"])
	if err != nil {
		t.Fatalf("re-reading Seminal: %v", err)
	}
	if seminal == nil {
		t.Fatal("deleting a collection took its child with it")
	}
	if seminal.ParentID == nil || *seminal.ParentID != ids["thesis"] {
		t.Errorf("Seminal's parent = %v, want Thesis", seminal.ParentID)
	}

	// Its document is untouched, and its path follows the promotion.
	changed, err := SyncSubtreeDocumentPaths(ids["seminal"])
	if err != nil {
		t.Fatalf("SyncSubtreeDocumentPaths: %v", err)
	}
	if len(changed) != 1 || changed[0].Path != "Thesis/Seminal" {
		t.Fatalf("rewritten paths = %v, want one at Thesis/Seminal", changed)
	}
	var live bool
	if err := DB.QueryRow(`SELECT deleted_at IS NULL FROM documents WHERE id = $1`,
		"cccccccc-0000-4000-8000-000000000031").Scan(&live); err != nil {
		t.Fatalf("re-reading the document: %v", err)
	}
	if !live {
		t.Error("deleting a collection trashed a document filed in its child")
	}
}

func TestDeletingACollectionClearsDirectDocumentCollectionID(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000061", "Direct Paper", ids["related"])

	if err := DeleteCollection(ids["related"], nestOwner); err != nil {
		t.Fatalf("deleting Related Work: %v", err)
	}

	var collectionID *string
	if err := DB.QueryRow(`SELECT collection_id FROM documents WHERE id = $1`,
		"cccccccc-0000-4000-8000-000000000061").Scan(&collectionID); err != nil {
		t.Fatalf("re-reading the document: %v", err)
	}
	if collectionID != nil {
		t.Fatalf("document.collection_id = %q after collection deletion, want NULL", *collectionID)
	}
}

// Deleting a collection whose child has the same name as one of its new
// siblings must not abort the delete — the handler has already trashed the
// collection's documents by then — and must not lose the child either.
func TestDeletingACollectionRenamesAPromotedChildOnCollision(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	// Thesis already holds a "Drafts"; give Related Work one too, then delete
	// Related Work so its child is promoted alongside the existing one.
	related := ids["related"]
	rival, err := CreateCollectionUnder(nestOwner, "Drafts", &related)
	if err != nil {
		t.Fatalf("creating the colliding child: %v", err)
	}
	if err := DeleteCollection(related, nestOwner); err != nil {
		t.Fatalf("deleting Related Work: %v", err)
	}

	promoted, err := GetCollectionByID(rival.ID)
	if err != nil {
		t.Fatalf("re-reading the promoted child: %v", err)
	}
	if promoted == nil {
		t.Fatal("the promoted child was lost to the delete")
	}
	if promoted.ParentID == nil || *promoted.ParentID != ids["thesis"] {
		t.Fatalf("the promoted child's parent = %v, want Thesis", promoted.ParentID)
	}
	if promoted.Name == "Drafts" {
		t.Error("the promoted child kept a name its new sibling already had")
	}
	// And the sibling it collided with is untouched.
	if original, _ := GetCollectionByID(ids["drafts"]); original == nil || original.Name != "Drafts" {
		t.Error("the existing sibling was renamed instead of the newcomer")
	}
}

func TestClearingACollectionDropsTheDocumentsCollectionID(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000051", "Filed Paper", ids["seminal"])

	if err := SyncDocumentCollectionID("cccccccc-0000-4000-8000-000000000051", ""); err != nil {
		t.Fatalf("clearing the collection: %v", err)
	}
	count, err := CountDocumentsByCollectionID(ids["thesis"])
	if err != nil {
		t.Fatalf("CountDocumentsByCollectionID: %v", err)
	}
	if count != 0 {
		t.Errorf("Thesis still counts %d documents after its only paper was uncategorized", count)
	}
}

// A paper whose collection never resolved to an id carries the path as text
// alone. A rename or a move has to take it along, or the old path lingers in
// the library as a collection holding papers that have already left.
func TestRelabelCollectionTextPathsMovesTheRowsTheTreeWalkCannotSee(t *testing.T) {
	requireTestDB(t)
	nestTree(t)

	orphan := "cccccccc-0000-4000-8000-000000000061"
	nested := "cccccccc-0000-4000-8000-000000000062"
	sibling := "cccccccc-0000-4000-8000-000000000063"
	for id, path := range map[string]string{
		orphan:  "Thesis",
		nested:  "Thesis/Related Work",
		sibling: "Thesis Notes",
	} {
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, user_id, collection)
			VALUES ($1, 'p.pdf', $2, $3)`, id, nestOwner, path); err != nil {
			t.Fatalf("seeding %q: %v", path, err)
		}
	}

	changed, err := RelabelCollectionTextPaths(nestOwner, "Thesis", "Dissertation")
	if err != nil {
		t.Fatalf("RelabelCollectionTextPaths: %v", err)
	}
	got := map[string]string{}
	for _, row := range changed {
		got[row.DocID] = row.Path
	}
	if got[orphan] != "Dissertation" {
		t.Errorf("the collection's own paper is at %q, want %q", got[orphan], "Dissertation")
	}
	if got[nested] != "Dissertation/Related Work" {
		t.Errorf("a paper below it is at %q, want %q", got[nested], "Dissertation/Related Work")
	}
	// A collection whose name merely starts with the same letters is a
	// different collection and must not be dragged along.
	if _, moved := got[sibling]; moved {
		t.Error("a similarly named sibling collection was renamed too")
	}
}

func TestEnsureCollectionPathCreatesTheLevelsItNeeds(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	id, err := EnsureCollectionPath(nestOwner, "Thesis/Related Work/Seminal")
	if err != nil {
		t.Fatalf("EnsureCollectionPath on an existing path: %v", err)
	}
	if id != ids["seminal"] {
		t.Errorf("an existing path resolved to %s, want the existing Seminal %s", id, ids["seminal"])
	}

	id, err = EnsureCollectionPath(nestOwner, "Thesis/Experiments/Ablations")
	if err != nil {
		t.Fatalf("EnsureCollectionPath on a new path: %v", err)
	}
	path, err := CollectionPath(id)
	if err != nil {
		t.Fatalf("CollectionPath: %v", err)
	}
	if path != "Thesis/Experiments/Ablations" {
		t.Errorf("created collection sits at %q, want %q", path, "Thesis/Experiments/Ablations")
	}
	// It was created under the existing Thesis, not beside it.
	if same, _ := ResolveCollectionPath(nestOwner, "Thesis"); same == nil || same.ID != ids["thesis"] {
		t.Error("EnsureCollectionPath created a second Thesis instead of reusing the existing one")
	}
}

// A collection created before nesting whose name happens to contain a slash
// must keep resolving to itself rather than being read as a path.
func TestALegacyNameWithASeparatorResolvesToItself(t *testing.T) {
	requireTestDB(t)
	nestTree(t)

	var legacyID string
	if err := DB.QueryRow(`
		INSERT INTO collections (owner_id, name) VALUES ($1, $2) RETURNING id`,
		nestOwner, "OS/Kernel").Scan(&legacyID); err != nil {
		t.Fatalf("seeding the legacy collection: %v", err)
	}

	got, err := ResolveCollectionPath(nestOwner, "OS/Kernel")
	if err != nil {
		t.Fatalf("ResolveCollectionPath: %v", err)
	}
	if got == nil || got.ID != legacyID {
		t.Fatalf("ResolveCollectionPath(%q) = %v, want the legacy collection", "OS/Kernel", got)
	}
	if id, err := EnsureCollectionPath(nestOwner, "OS/Kernel"); err != nil || id != legacyID {
		t.Errorf("EnsureCollectionPath(%q) = %q (err %v), want the legacy collection", "OS/Kernel", id, err)
	}
}

// Migrating a flat library must change nothing about it.
func TestAFlatLibraryIsUntouched(t *testing.T) {
	requireTestDB(t)

	col, err := CreateCollection(nestOwner, "Flat")
	if err != nil {
		t.Fatalf("creating a top-level collection: %v", err)
	}
	t.Cleanup(func() { DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, nestOwner) })

	if col.ParentID != nil {
		t.Errorf("a collection created without a parent has parent_id %v, want nil", col.ParentID)
	}
	// Creating it again is still idempotent.
	again, err := CreateCollection(nestOwner, "Flat")
	if err != nil {
		t.Fatalf("re-creating the collection: %v", err)
	}
	if again.ID != col.ID {
		t.Errorf("re-creating a collection made a second row (%s then %s)", col.ID, again.ID)
	}
	if path, _ := CollectionPath(col.ID); path != "Flat" {
		t.Errorf("path of a top-level collection = %q, want %q", path, "Flat")
	}
	subtree, _ := CollectionSubtreeIDs(col.ID)
	if len(subtree) != 1 || subtree[0] != col.ID {
		t.Errorf("subtree of a leaf = %v, want just itself", subtree)
	}
}
