package db

import (
	"database/sql"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"strings"

	"github.com/lib/pq"
)

// Creator roles. Anything else is rejected before it reaches the table, so a
// formatter never has to decide what an unknown role means.
const (
	RoleAuthor      = "author"
	RoleEditor      = "editor"
	RoleTranslator  = "translator"
	RoleContributor = "contributor"
)

// Creator sources, ordered by how much we trust them. A refetch may overwrite a
// name that came from a machine, never one a person typed.
const (
	CreatorSourceUser     = "user"
	CreatorSourceDblp     = "dblp"
	CreatorSourceCrossref = "crossref"
	CreatorSourceOpenAlex = "openalex"
	CreatorSourceParsed   = "parsed"
)

// Creator is one structured name attached to a document.
//
// A personal name fills Family and Given; an institutional or mononymous name
// fills Literal instead and leaves both empty, so nothing downstream tries to
// initialise "World Health Organization" into "W. H. Organization".
type Creator struct {
	ID         string `json:"id,omitempty"`
	DocumentID string `json:"-"`
	Position   int    `json:"position"`
	Role       string `json:"role"`
	Family     string `json:"family,omitempty"`
	Given      string `json:"given,omitempty"`
	Literal    string `json:"literal,omitempty"`
	Source     string `json:"source,omitempty"`
}

// ValidCreatorRole reports whether role is one the table accepts.
func ValidCreatorRole(role string) bool {
	switch role {
	case RoleAuthor, RoleEditor, RoleTranslator, RoleContributor:
		return true
	}
	return false
}

// Display renders the creator as a single readable name: the literal as stored,
// or "Given Family" for a personal name.
func (c Creator) Display() string {
	if l := strings.TrimSpace(c.Literal); l != "" {
		return l
	}
	return strings.TrimSpace(strings.TrimSpace(c.Given) + " " + strings.TrimSpace(c.Family))
}

// Empty reports whether the creator carries no name at all. Rows like this are
// dropped rather than stored: a blank row has no meaning and would still take a
// position in the list.
func (c Creator) Empty() bool { return c.Display() == "" }

// normalize cleans a creator for storage: a literal name wins over the personal
// fields (they are mutually exclusive by construction), the role defaults to
// author, and whitespace is collapsed the way the UI shows it.
func (c Creator) normalize() Creator {
	out := Creator{
		Role:    strings.ToLower(strings.TrimSpace(c.Role)),
		Family:  collapseSpace(c.Family),
		Given:   collapseSpace(c.Given),
		Literal: collapseSpace(c.Literal),
		Source:  strings.ToLower(strings.TrimSpace(c.Source)),
	}
	if out.Literal != "" {
		out.Family, out.Given = "", ""
	}
	if !ValidCreatorRole(out.Role) {
		out.Role = RoleAuthor
	}
	return out
}

func collapseSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

const creatorColumns = `id, document_id, position, role, family, given, literal, source`

func scanCreators(rows *sql.Rows) ([]Creator, error) {
	defer rows.Close()
	var out []Creator
	for rows.Next() {
		var c Creator
		if err := rows.Scan(&c.ID, &c.DocumentID, &c.Position, &c.Role, &c.Family, &c.Given, &c.Literal, &c.Source); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListCreators returns one document's creators, authors first and then each
// other role, in the order they were stored.
func ListCreators(docID string) ([]Creator, error) {
	rows, err := DB.Query(`SELECT `+creatorColumns+`
		FROM document_creators WHERE document_id = $1
		ORDER BY (role <> 'author'), role, position`, docID)
	if err != nil {
		return nil, err
	}
	return scanCreators(rows)
}

// ListCreatorsForDocuments batches ListCreators over a set of documents, so the
// library list costs one query rather than one per row. Documents with no
// creators are absent from the map.
func ListCreatorsForDocuments(docIDs []string) (map[string][]Creator, error) {
	out := map[string][]Creator{}
	if len(docIDs) == 0 {
		return out, nil
	}
	rows, err := DB.Query(`SELECT `+creatorColumns+`
		FROM document_creators WHERE document_id = ANY($1)
		ORDER BY document_id, (role <> 'author'), role, position`, pq.Array(docIDs))
	if err != nil {
		return nil, err
	}
	all, err := scanCreators(rows)
	if err != nil {
		return nil, err
	}
	for _, c := range all {
		out[c.DocumentID] = append(out[c.DocumentID], c)
	}
	return out, nil
}

// CountCreators reports how many creator rows a document has. Used by the
// backfill to tell a document that has never been given creators from one whose
// creator list is genuinely empty.
func CountCreators(docID string) (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM document_creators WHERE document_id = $1`, docID).Scan(&n)
	return n, err
}

// ReplaceCreators makes creators the document's complete creator list, and
// rewrites documents.authors from it so the display column, the generated
// search vector and the Qdrant payload all keep agreeing with the rows.
//
// Delete and insert happen in one transaction: a half-written list would show
// up as a paper that had lost half its authors.
func ReplaceCreators(docID string, creators []Creator) error {
	return replaceCreators(docID, creators, true)
}

// ReplaceCreatorsKeepingDisplay writes the rows but leaves documents.authors as
// it stands. It is for the one case where the rows were derived from that very
// string — a person editing the authors field by hand — where rewriting it from
// the parse would show them a reworded version of what they just typed.
func ReplaceCreatorsKeepingDisplay(docID string, creators []Creator) error {
	return replaceCreators(docID, creators, false)
}

func replaceCreators(docID string, creators []Creator, refreshDisplay bool) error {
	clean := make([]Creator, 0, len(creators))
	seen := map[string]int{}
	for _, c := range creators {
		n := c.normalize()
		if n.Empty() {
			continue
		}
		n.Position = seen[n.Role]
		seen[n.Role]++
		clean = append(clean, n)
	}

	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM document_creators WHERE document_id = $1`, docID); err != nil {
		return err
	}
	for _, c := range clean {
		if _, err := tx.Exec(`
			INSERT INTO document_creators (document_id, position, role, family, given, literal, source)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			docID, c.Position, c.Role, c.Family, c.Given, c.Literal, c.Source); err != nil {
			return err
		}
	}
	display := AuthorsDisplay(clean)
	if refreshDisplay {
		if _, err := tx.Exec(`UPDATE documents SET authors = $1, updated_at = NOW() WHERE id = $2`,
			display, docID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	// The Qdrant point payload carries the same display string, and it is
	// written once when the chunks are indexed — before enrichment has matched
	// the paper against DBLP. Every rewrite of the column therefore has to be
	// handed to the payload queue too, or search goes on filtering and showing
	// the names the extractor guessed at. Queued rather than applied here: the
	// worker drains it, and a Qdrant that is cold or down must not fail a write
	// that Postgres has already committed.
	if refreshDisplay {
		if err := EnqueuePayloadUpdate(docID, "authors", display); err != nil {
			logging.Errorf("db: EnqueuePayloadUpdate(authors) for doc %s: %v", docID, err)
		}
	}
	return nil
}

// ReplaceCreatorsFromSource is ReplaceCreators for a machine source, and is the
// call every upstream refetch goes through.
//
// It is a no-op when the document's existing creators were entered by a person:
// a correction made in the detail pane has to survive the next DBLP or Crossref
// pass, the same way a hand-edited bibliographic field does. It also declines to
// replace a list with nothing, so an upstream record that happens to carry no
// names does not silently empty a paper's author list.
//
// Returns whether the rows were written.
func ReplaceCreatorsFromSource(docID string, creators []Creator, source string) (bool, error) {
	if source == CreatorSourceUser {
		return false, fmt.Errorf("db: ReplaceCreatorsFromSource is for machine sources; use ReplaceCreators")
	}
	usable := false
	for i := range creators {
		creators[i].Source = source
		if !creators[i].normalize().Empty() {
			usable = true
		}
	}
	if !usable {
		return false, nil
	}

	var userEdited bool
	err := DB.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM document_creators WHERE document_id = $1 AND source = $2
	)`, docID, CreatorSourceUser).Scan(&userEdited)
	if err != nil {
		return false, err
	}
	if userEdited {
		return false, nil
	}
	if err := ReplaceCreators(docID, creators); err != nil {
		return false, err
	}
	return true, nil
}

// AuthorsDisplay renders a creator list into the comma-separated form
// documents.authors has always held — the shape the library list, the search
// vector and the Qdrant payload read.
//
// Editors appear only for a work that has no authors at all (an edited volume),
// where they are the only names there are to show.
func AuthorsDisplay(creators []Creator) string {
	var authors, editors []string
	for _, c := range creators {
		name := c.Display()
		if name == "" {
			continue
		}
		switch c.Role {
		case RoleAuthor:
			authors = append(authors, name)
		case RoleEditor:
			editors = append(editors, name)
		}
	}
	if len(authors) == 0 {
		authors = editors
	}
	return strings.Join(authors, ", ")
}

// SplitPersonalName splits a "Given Family" name — the shape DBLP stores — into
// its parts, on the last space. A single word is a mononym and becomes the
// family name, which is what every formatter renders whole.
func SplitPersonalName(name string) (given, family string) {
	words := strings.Fields(name)
	switch len(words) {
	case 0:
		return "", ""
	case 1:
		return "", words[0]
	}
	return strings.Join(words[:len(words)-1], " "), words[len(words)-1]
}

// DeleteCreators removes every creator row for a document without touching the
// display column. Used when a document's creator list is being rebuilt from
// scratch by an importer that writes documents.authors itself.
func DeleteCreators(docID string) error {
	_, err := DB.Exec(`DELETE FROM document_creators WHERE document_id = $1`, docID)
	return err
}

// AttachCreators fills in each document's Creators from one batched query. A
// failure is not fatal: the callers all have a fallback that re-parses
// documents.authors, so a creator lookup that fails degrades the citation
// rather than the request.
func AttachCreators(docs []Document) {
	if len(docs) == 0 {
		return
	}
	ids := make([]string, 0, len(docs))
	for _, d := range docs {
		ids = append(ids, d.ID)
	}
	byDoc, err := ListCreatorsForDocuments(ids)
	if err != nil {
		return
	}
	for i := range docs {
		docs[i].Creators = byDoc[docs[i].ID]
	}
}

// missingCreatorsWhere selects the documents the creator backfill still has
// work for: they carry an author string and no creator rows. A document leaves
// the set the moment its rows land, which is what makes the stage idempotent —
// and a document with no author string never enters it, because there is
// nothing to parse.
const missingCreatorsWhere = `deleted_at IS NULL
	AND COALESCE(authors, '') <> ''
	AND NOT EXISTS (SELECT 1 FROM document_creators c WHERE c.document_id = documents.id)`

// DocumentAuthors is the narrow projection the creator backfill reads: the
// parse needs nothing but the id and the string.
type DocumentAuthors struct {
	ID      string
	Authors string
}

// ListDocumentsMissingCreators returns the documents that have an author string
// but no structured creators.
func ListDocumentsMissingCreators() ([]DocumentAuthors, error) {
	rows, err := DB.Query(`SELECT id, authors FROM documents
		WHERE ` + missingCreatorsWhere + `
		ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DocumentAuthors
	for rows.Next() {
		var d DocumentAuthors
		if err := rows.Scan(&d.ID, &d.Authors); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// CountDocumentsMissingCreators counts what ListDocumentsMissingCreators would
// return, for the dashboard's candidate figure.
func CountDocumentsMissingCreators() (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM documents WHERE ` + missingCreatorsWhere).Scan(&n)
	return n, err
}

// staleDblpCreatorsWhere selects the documents whose names the DBLP record they
// are already matched to can state exactly, and currently does not.
//
// A paper matched against DBLP has an exact author list sitting in the index
// under its key. What is in document_creators can be something much weaker: a
// parse of the author string the first-page extractor produced, which for a
// research paper routinely reads an affiliation line as one more author —
// "Lillian Tsai, Eugene Bagdasarian, Google". Every paper matched before the
// creators table existed is in exactly that state, and neither of the other two
// candidate sets can reach it: it has a real entry, so the DBLP stage passes
// over it, and it has creator rows, so the parse pass does too.
//
// Rows from the record itself are already the best available and are left
// alone, as are rows a person typed — the same rule ReplaceCreatorsFromSource
// applies, stated here so those papers never even get looked up. Everything
// else (parsed, and the openalex/crossref display names that go through the
// same heuristic split) is re-taken from the record.
const staleDblpCreatorsWhere = `deleted_at IS NULL
	AND COALESCE(dblp_rec, '') <> ''
	AND NOT EXISTS (
		SELECT 1 FROM document_creators c
		WHERE c.document_id = documents.id
		  AND c.source IN ('` + CreatorSourceDblp + `', '` + CreatorSourceUser + `')
	)`

// DocumentDblpCreators is the projection the creator refresh reads: the record
// key it looks the exact names up by, and the owner whose DBLP opt-out it
// honours.
type DocumentDblpCreators struct {
	ID      string
	UserID  string
	DblpRec string
}

// ListDocumentsWithStaleDblpCreators returns the documents whose creator rows a
// re-read of their DBLP record would improve on, newest first.
func ListDocumentsWithStaleDblpCreators() ([]DocumentDblpCreators, error) {
	rows, err := DB.Query(`SELECT id, user_id, dblp_rec FROM documents
		WHERE ` + staleDblpCreatorsWhere + `
		ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DocumentDblpCreators
	for rows.Next() {
		var d DocumentDblpCreators
		if err := rows.Scan(&d.ID, &d.UserID, &d.DblpRec); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// CountDocumentsWithStaleDblpCreators counts what
// ListDocumentsWithStaleDblpCreators would return, for the dashboard's
// candidate figure.
func CountDocumentsWithStaleDblpCreators() (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM documents WHERE ` + staleDblpCreatorsWhere).Scan(&n)
	return n, err
}
