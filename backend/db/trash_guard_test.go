package db

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A query that forgets `deleted_at IS NULL` does not fail; it quietly serves a
// paper the user believes they deleted, in a search result, a citation graph,
// an export, or as the source of a generated answer. So every function in
// package db (and in deployment code, see below) that reads from documents
// has to either carry the guard or say why it does not.
//
// To exempt a query, put its function name in allowedUnguarded below with the
// reason; each entry is a deliberate decision someone can disagree with in
// review.
func TestEveryDocumentsReadIsGuardedAgainstTrash(t *testing.T) {
	// Functions that legitimately reach trashed rows, and why.
	allowedUnguarded := map[string]string{
		// The trash's own queries: these exist to find deleted documents.
		"ListTrashedDocuments":               "lists the trash",
		"ListExpiredTrash":                   "the reaper's candidate set",
		"ListTrashForPurge":                  "empty-trash and account deletion",
		"SoftDeleteDocument":                 "puts a document in the trash",
		"ListTrashedDocumentIDsInCollection": "finds trashed papers a collection delete must re-file",
		"RefileTrashedDocument":              "re-files a trashed paper whose collection is being deleted",
		"DocumentsMissingPageCount":          "page-count backfill: a trashed paper still restores and needs its count",
		"SetDocumentPageCount":               "page-count backfill write, same candidate set",
		"MarkDOILookup":                      "stamps a title search on a paper just read through titleLookupWhere or at ingest; harmless on a trashed one",
		"RestoreDocument":                    "takes one out again",
		"PurgeDocument":                      "the hard delete",
		"recordDocumentRemoved":              "names a paper just moved to the trash in the activity it leaves behind",

		// Admin console aggregates where a trashed paper still counts.
		"TopStorageUsers": "trashed PDFs count against storage until purged",
		// Keeps a failed job's staged upload that a paper's PDF became; a
		// trashed paper still restores with it.
		"PurgeFailedJobs": "a trashed paper's PDF is still in use",

		// Single-row lookups by primary key. Every route that reaches these
		// goes through an access check that already rejects a trashed
		// document (documentAccess, canAccessDocument, ownedDocument), and
		// the restore and purge handlers have to see the row.
		"GetDocument":         "by id; callers gate on DeletedAt",
		"GetDocumentBlobName": "by id; the restore and purge paths need it",
		"GetDocumentSummary":  "by id; behind an access check",
		// Answers "whose paper is this?" for a tracing-consent decision, not
		// for anything a reader sees. Trashing a paper does not change who it
		// belongs to, and hiding the owner here would silently drop consent
		// for work already in flight when the paper was deleted.
		"GetDocumentOwner": "by id; resolves the owner for a consent check",
		// Feeds the access checks themselves, which reject a trashed
		// document on their own; hiding the collection from them would
		// only blank a fact they never get to use.
		"GetCollectionForDocument": "by id; feeds the access check",

		// Writes to one row by id. Updating a trashed document changes
		// nothing a reader can see, and blocking it would make a restore
		// race with an in-flight enrichment job.
		"UpdateDocumentFields":    "write by id",
		"SetDocumentBibtexMeta":   "write by id",
		"SetDocumentRawCSL":       "write by id",
		"FillEmptyDocumentFields": "write by id",
		"ClaimCitationKey":        "write by id",
		// A trashed paper keeps its cite key, so restoring it can never
		// collide with a key handed out in the meantime.
		"CitationKeysInUse":             "trashed papers' keys stay reserved",
		"SetDocumentDOI":                "write by id",
		"SetDocumentSummary":            "write by id",
		"SetDocumentAbstract":           "write by id",
		"SetDocumentSampleQuestions":    "write by id",
		"SetDocumentCitationCount":      "write by id",
		"MarkCitationsRefreshed":        "write by id",
		"UpdateDocumentChunkCount":      "write by id",
		"SetPossibleDuplicate":          "write by id",
		"DeleteUserAccount":             "account deletion takes the trash too",
		"ReplaceCreators":               "write by id",
		"replaceCreators":               "write by id",
		"ReplaceCreatorsFromSource":     "write by id",
		"ReplaceCreatorsKeepingDisplay": "write by id",
		"SyncDocumentCollectionID":      "write by id",
		"UpdateReadingProgress":         "write by id",
		"MarkDocumentOpened":            "write by id",
		"SetReadLater":                  "write by id",
		"SetDocumentDblpRec":            "write by id",
		"ClearPossibleDuplicate":        "write by id",
		// Storage accounting counts the trash: a deleted paper occupies its
		// bytes until the reaper purges it, so both the measurement and the
		// backfill that fills it in have to see trashed rows.
		"SetDocumentFileSize":      "write by id; the trash is charged for too",
		"DocumentsMissingFileSize": "the size backfill measures the trash as well",
		"countStoredDocuments":     "the document cap counts the trash, which still holds its rows",
		// Rewrites the denormalized collection path after a rename or a move.
		// A paper in the trash has to be rewritten too, or restoring it would
		// bring back a path that no longer names any collection.
		"SyncSubtreeDocumentPaths":   "write by collection; the trash is restored into the current tree",
		"RelabelCollectionTextPaths": "the same rewrite for rows with no collection_id",

		// Deployment packages (see the ../hosted glob below).
		"hasAnyDocuments":      "a declined sign-up is deleted only if it owns no paper at all, trashed ones included",
		"GetEngagementMetrics": "an account that uploaded and then trashed a paper still uploaded one",
	}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	// Deployment-specific packages, when a build adds them beside the core
	// under ../hosted, read the same tables and are held to the same rule.
	// The glob simply matches nothing when there are none.
	hosted, err := filepath.Glob("../hosted/*/*.go")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, hosted...)
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, fn := range splitFuncs(string(src)) {
			// FROM, JOIN and UPDATE alike: a document reached through a join
			// from document_citations or citing_papers is just as visible as
			// one selected directly.
			touchesDocuments := strings.Contains(fn.body, "FROM documents") ||
				strings.Contains(fn.body, "JOIN documents") ||
				strings.Contains(fn.body, "UPDATE documents")
			if !touchesDocuments {
				continue
			}
			if strings.Contains(fn.body, "deleted_at") || strings.Contains(fn.body, "accessibleDocsPredicate") {
				continue
			}
			// The shared WHERE fragments carry the guard; a function that
			// splices one in is covered by it.
			if strings.Contains(fn.body, "missingMetadataWhere") ||
				strings.Contains(fn.body, "sparseReferencesWhere") ||
				strings.Contains(fn.body, "missingCitedByWhere") ||
				strings.Contains(fn.body, "missingCreatorsWhere") ||
				strings.Contains(fn.body, "staleDblpCreatorsWhere") ||
				strings.Contains(fn.body, "titleLookupWhere") ||
				strings.Contains(fn.body, "noRecordWhere") {
				continue
			}
			if _, ok := allowedUnguarded[fn.name]; ok {
				continue
			}
			t.Errorf("%s: %s queries documents without `deleted_at IS NULL` — "+
				"add the guard, or add the function to allowedUnguarded with a reason",
				file, fn.name)
		}
	}
}

type goFunc struct {
	name string
	body string
}

// splitFuncs is a deliberately crude reader: it slices the file at top-level
// `func ` declarations, which is enough to attribute a SQL string to the
// function it sits in. It never has to parse Go, only to find boundaries.
func splitFuncs(src string) []goFunc {
	var out []goFunc
	lines := strings.Split(src, "\n")
	cur := goFunc{name: "<file>"}
	var body strings.Builder
	flush := func() {
		cur.body = body.String()
		out = append(out, cur)
		body.Reset()
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "func ") {
			flush()
			cur = goFunc{name: funcName(line)}
		}
		body.WriteString(line)
		body.WriteString("\n")
	}
	flush()
	return out
}

// funcName pulls the identifier out of a `func Name(...)` or
// `func (r Recv) Name(...)` declaration line.
func funcName(line string) string {
	rest := strings.TrimPrefix(line, "func ")
	if strings.HasPrefix(rest, "(") {
		if i := strings.Index(rest, ")"); i >= 0 {
			rest = strings.TrimSpace(rest[i+1:])
		}
	}
	if i := strings.IndexAny(rest, "([ "); i >= 0 {
		rest = rest[:i]
	}
	return strings.TrimSpace(rest)
}
