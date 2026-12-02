package admin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/rag/dblpidx"
)

// firstLine is used to keep a failure message about an entry header short.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// requireTestDB connects to a scratch database and skips when one is not
// configured, so `go test ./...` stays runnable without infrastructure. CI sets
// TEST_POSTGRES_URL against a service container.
func requireTestDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatalf("connecting to the test database: %v", err)
		}
	}
}

// withTestDblpIndex builds an index from the rag package's sample dump,
// publishes it into a temporary directory and points DBLP lookups at it. It
// goes through DBLP_INDEX_DIR and InitDblpIndex because that is the only path
// the backfill has to the index — the same one production uses.
func withTestDblpIndex(t *testing.T) {
	t.Helper()

	f, err := os.Open(filepath.Join("..", "rag", "testdata", "dblp-sample.xml"))
	if err != nil {
		t.Fatalf("open sample: %v", err)
	}
	defer f.Close()

	dir := t.TempDir()
	const version = "test"
	file := "dblp-" + version + ".sqlite"
	stats, err := dblpidx.Build(context.Background(), f, filepath.Join(dir, file), version, nil)
	if err != nil {
		t.Fatalf("build index: %v", err)
	}
	if err := dblpidx.WriteManifest(dir, &dblpidx.Manifest{
		SchemaVersion: dblpidx.SchemaVersion,
		Version:       version,
		File:          file,
		Records:       stats.Records,
	}); err != nil {
		t.Fatalf("publish manifest: %v", err)
	}

	t.Setenv("DBLP_INDEX_DIR", dir)
	rag.InitDblpIndex()
	if idx := rag.DblpIndexInfo(); !idx.Available {
		t.Fatal("test index did not load")
	}
}

// TestRunBackfillDblp drives the pass's DBLP stage over a seeded library: a
// paper the offline index knows is filled in, a paper it does not is left alone
// but recorded as checked, and a paper whose owner opted out of DBLP is not
// looked up at all.
func TestRunBackfillDblp(t *testing.T) {
	requireTestDB(t)
	withTestDblpIndex(t)

	const (
		userID    = "backfill-run-test@example.com"
		optOutID  = "backfill-optout-test@example.com"
		hitDoc    = "cccccccc-0003-0000-0000-000000000001"
		missDoc   = "cccccccc-0003-0000-0000-000000000002"
		optOutDoc = "cccccccc-0003-0000-0000-000000000003"
		miscDoc   = "cccccccc-0003-0000-0000-000000000004"

		// The cite key a user's LaTeX already refers to the paper by. It has
		// to survive the entry being replaced.
		miscKey   = "varnholm2017outlier"
		miscEntry = "@misc{" + miscKey + ",\n  title = {Outlier Screening in Sensors}\n}"
	)

	seed := func(id, title, authors, owner, rawBibtex string) {
		t.Helper()
		if _, err := db.DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, raw_bibtex, is_research_paper, user_id, user_name)
			VALUES ($1, $2, $3, $4, $5, TRUE, $6, 'Test User')`,
			id, id+".pdf", title, authors, rawBibtex, owner); err != nil {
			t.Fatalf("seeding %q: %v", title, err)
		}
	}
	seed(hitDoc, "Outlier Screening in Sensors with Maximal Range Models", "Ilse Varnholm, Jean-Marc Delorme", userID, "")
	seed(missDoc, "A Paper The Offline Index Has Never Heard Of", "Nobody Atall", userID, "")
	seed(optOutDoc, "Outlier Screening in Sensors with Maximal Range Models", "Ilse Varnholm", optOutID, "")
	seed(miscDoc, "Outlier Screening in Sensors with Maximal Range Models", "Ilse Varnholm", userID, miscEntry)
	t.Cleanup(func() {
		db.DB.Exec(`DELETE FROM documents WHERE user_id = ANY($1)`, "{"+userID+","+optOutID+"}")
		db.DB.Exec(`DELETE FROM user_preferences WHERE user_id = $1`, optOutID)
	})

	if _, err := db.DB.Exec(`
		INSERT INTO user_preferences (user_id, disable_dblp) VALUES ($1, TRUE)
		ON CONFLICT (user_id) DO UPDATE SET disable_dblp = TRUE`, optOutID); err != nil {
		t.Fatalf("seeding the DBLP opt-out: %v", err)
	}

	docs, err := db.ListResearchPapersMissingMetadata()
	if err != nil {
		t.Fatalf("ListResearchPapersMissingMetadata: %v", err)
	}
	var mine []db.Document
	for _, d := range docs {
		if d.UserID == userID || d.UserID == optOutID {
			mine = append(mine, d)
		}
	}
	if len(mine) != 4 {
		t.Fatalf("selected %d seeded papers, want 4", len(mine))
	}

	backfillMetadataState.Lock()
	backfillMetadataState.dblp = dblpCounters{Ran: true, Total: len(mine)}
	backfillMetadataState.Unlock()

	// The DBLP stage alone: the two citation stages that follow it in a real
	// run pick their own candidates from the whole library and talk to the
	// upstream APIs, which a unit test has no business doing.
	runBackfillDblp(mine)

	type counters struct{ processed, matched, upgraded, unmatched, skipped, errors int }
	backfillMetadataState.Lock()
	got := counters{
		backfillMetadataState.dblp.Processed, backfillMetadataState.dblp.Matched,
		backfillMetadataState.dblp.Upgraded, backfillMetadataState.dblp.Unmatched,
		backfillMetadataState.dblp.Skipped, backfillMetadataState.dblp.Errors,
	}
	backfillMetadataState.Unlock()

	want := counters{processed: 4, matched: 1, upgraded: 1, unmatched: 1, skipped: 1}
	if got != want {
		t.Errorf("counters = %+v, want %+v", got, want)
	}

	// The matched paper now carries the record's metadata.
	hit, err := db.GetDocument(hitDoc)
	if err != nil {
		t.Fatalf("GetDocument(hit): %v", err)
	}
	if hit.DblpRec != "conf/fds/VarnholmDV17" {
		t.Errorf("dblp_rec = %q, want conf/fds/VarnholmDV17", hit.DblpRec)
	}
	if hit.RawBibtex == "" {
		t.Error("raw_bibtex is still empty; the paper would be picked up again on the next run")
	}
	if hit.PubYear != "2017" {
		t.Errorf("pub_year = %q, want 2017", hit.PubYear)
	}
	if hit.Venue == "" {
		t.Error("venue was not backfilled")
	}

	// The unmatched paper is unchanged, but the attempt is on the record.
	miss, err := db.GetDocument(missDoc)
	if err != nil {
		t.Fatalf("GetDocument(miss): %v", err)
	}
	if miss.DblpRec != "" || miss.RawBibtex != "" {
		t.Errorf("unmatched paper was modified: dblp_rec=%q raw_bibtex=%q", miss.DblpRec, miss.RawBibtex)
	}
	if miss.DblpCheckedAt == nil {
		t.Error("unmatched paper was not marked as checked")
	}

	// The @misc placeholder was replaced by the real record — but under the
	// cite key the user's LaTeX already names, so existing \cite commands keep
	// resolving.
	upgraded, err := db.GetDocument(miscDoc)
	if err != nil {
		t.Fatalf("GetDocument(misc): %v", err)
	}
	if upgraded.DblpRec != "conf/fds/VarnholmDV17" {
		t.Errorf("dblp_rec = %q, want conf/fds/VarnholmDV17", upgraded.DblpRec)
	}
	if upgraded.PubYear != "2017" || upgraded.Venue == "" {
		t.Errorf("placeholder was not upgraded: pub_year=%q venue=%q", upgraded.PubYear, upgraded.Venue)
	}
	if rag.IsPlaceholderBibtex(upgraded.RawBibtex) {
		t.Errorf("entry is still a @misc placeholder:\n%s", upgraded.RawBibtex)
	}
	if !strings.HasPrefix(upgraded.RawBibtex, "@inproceedings{"+miscKey+",") {
		t.Errorf("cite key %q was not carried over; entry starts:\n%s",
			miscKey, firstLine(upgraded.RawBibtex))
	}
	// The row is the source of truth for a citation, and bibgen takes the cite
	// key off the stored entry — so the rendered bibliography must still name
	// the paper the same way.
	if key := bibgen.FromDocument(*upgraded).Key; key != miscKey {
		t.Errorf("rendered cite key = %q, want %q — existing \\cite commands would break", key, miscKey)
	}

	// The opted-out owner's paper was never looked up.
	skipped, err := db.GetDocument(optOutDoc)
	if err != nil {
		t.Fatalf("GetDocument(optOut): %v", err)
	}
	if skipped.DblpRec != "" || skipped.DblpCheckedAt != nil {
		t.Errorf("opted-out paper was looked up: dblp_rec=%q checked_at=%v",
			skipped.DblpRec, skipped.DblpCheckedAt)
	}
}

// TestRefreshDblpCreators drives the creator stage's first pass over papers
// that already carry a real DBLP entry — the state no other candidate set
// reaches. The names of one were parsed out of a first-page author string that
// carried an affiliation along as an extra author; they are re-taken from the
// record, and the display string and rendered citation follow. A paper whose
// names a person typed is left exactly as they typed it.
func TestRefreshDblpCreators(t *testing.T) {
	requireTestDB(t)
	withTestDblpIndex(t)

	const (
		userID   = "backfill-creators-test@example.com"
		staleDoc = "cccccccc-0003-0000-0000-000000000011"
		userDoc  = "cccccccc-0003-0000-0000-000000000012"
		rec      = "conf/fds/VarnholmDV17"
		// A real entry, so neither the DBLP stage nor anything else would
		// revisit this paper: the creator rows are all that is wrong with it.
		entry = "@inproceedings{DBLP:conf/fds/VarnholmDV17,\n  title = {Outlier Screening in Sensors with Maximal Range Models}\n}"
		// What the first-page extractor made of the title block: three authors
		// and the institution they are all at, in one flat list.
		extracted = "Ilse Varnholm, Jean-Marc Delorme, Mireille Vaudoët, Univ Example"
	)

	seed := func(id, authors, source string) {
		t.Helper()
		if _, err := db.DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, raw_bibtex, dblp_rec, is_research_paper, user_id, user_name)
			VALUES ($1, $2, 'Anomaly Detection in Streams with Extreme Value Theory', $3, $4, $5, TRUE, $6, 'Test User')`,
			id, id+".pdf", authors, entry, rec, userID); err != nil {
			t.Fatalf("seeding %s: %v", id, err)
		}
		creators := bibgen.CreatorsFromAuthorString(authors, source)
		if _, err := db.ReplaceCreatorsFromSource(id, creators, source); err != nil {
			t.Fatalf("seeding creators for %s: %v", id, err)
		}
	}
	t.Cleanup(func() {
		db.DB.Exec(`DELETE FROM document_payload_queue WHERE doc_id = ANY($1)`,
			"{"+staleDoc+","+userDoc+"}")
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)
	})
	seed(staleDoc, extracted, db.CreatorSourceParsed)
	seed(userDoc, extracted, db.CreatorSourceParsed)

	// The second paper's names are then corrected by hand, which is what a
	// person editing the creator list in the detail pane leaves behind.
	typed := []db.Creator{
		{Role: db.RoleAuthor, Given: "Ilse", Family: "Varnholm", Source: db.CreatorSourceUser},
		{Role: db.RoleAuthor, Given: "J.-M.", Family: "Delorme", Source: db.CreatorSourceUser},
	}
	if err := db.ReplaceCreators(userDoc, typed); err != nil {
		t.Fatalf("seeding the hand-typed names: %v", err)
	}

	// Only the paper with machine-parsed names is a candidate.
	docs, err := db.ListDocumentsWithStaleDblpCreators()
	if err != nil {
		t.Fatalf("ListDocumentsWithStaleDblpCreators: %v", err)
	}
	var mine []string
	for _, d := range docs {
		if d.UserID == userID {
			mine = append(mine, d.ID)
		}
	}
	if len(mine) != 1 || mine[0] != staleDoc {
		t.Fatalf("candidates = %v, want just the paper with parsed names", mine)
	}

	backfillMetadataState.Lock()
	backfillMetadataState.creators = creatorCounters{}
	backfillMetadataState.Unlock()

	refreshDblpCreators()

	backfillMetadataState.Lock()
	got := backfillMetadataState.creators
	backfillMetadataState.Unlock()
	// Four names: the record's three authors, plus the proceedings editor it
	// crossrefs, who is stored in the editor role rather than as an author.
	if got.Refreshed != 1 || got.Names != 4 || got.Errors != 0 {
		t.Errorf("counters = %+v, want refreshed=1 names=4 errors=0", got)
	}

	// The affiliation is gone, and every name now says where it came from.
	creators, err := db.ListCreators(staleDoc)
	if err != nil {
		t.Fatalf("ListCreators: %v", err)
	}
	var names []string
	for _, c := range creators {
		if c.Source != db.CreatorSourceDblp {
			t.Errorf("creator %q has source %q, want dblp", c.Display(), c.Source)
		}
		if c.Role == db.RoleAuthor {
			names = append(names, c.Display())
		}
	}
	want := []string{"Ilse Varnholm", "Jean-Marc Delorme", "Mireille Vaudoët"}
	if strings.Join(names, "|") != strings.Join(want, "|") {
		t.Errorf("authors = %v, want %v", names, want)
	}

	// The display column is rewritten from the rows, so the library list and
	// the search vector agree with them…
	fixed, err := db.GetDocument(staleDoc)
	if err != nil {
		t.Fatalf("GetDocument: %v", err)
	}
	if fixed.Authors != strings.Join(want, ", ") {
		t.Errorf("authors = %q, want %q", fixed.Authors, strings.Join(want, ", "))
	}
	// …and so does the citation, which is the thing the reader actually sees.
	fixed.Creators = creators
	ref := bibgen.FromDocument(*fixed)
	if len(ref.Authors) != 3 {
		t.Fatalf("rendered %d authors, want 3: %+v", len(ref.Authors), ref.Authors)
	}
	for _, a := range ref.Authors {
		if strings.Contains(a.Full(), "Example") {
			t.Errorf("the affiliation is still cited as an author: %q", a.Full())
		}
	}

	// The Qdrant payload holds the same string and is written once, when the
	// chunks are indexed; the rewrite has to be queued for it too.
	var queued string
	if err := db.DB.QueryRow(`SELECT value FROM document_payload_queue
		WHERE doc_id = $1 AND field = 'authors'`, staleDoc).Scan(&queued); err != nil {
		t.Fatalf("no queued authors payload update: %v", err)
	}
	if queued != fixed.Authors {
		t.Errorf("queued payload authors = %q, want %q", queued, fixed.Authors)
	}

	// The hand-typed names stand.
	edited, err := db.GetDocument(userDoc)
	if err != nil {
		t.Fatalf("GetDocument(user): %v", err)
	}
	if edited.Authors != "Ilse Varnholm, J.-M. Delorme" {
		t.Errorf("hand-typed authors were overwritten: %q", edited.Authors)
	}
}

// TestRunBackfillTitle drives the title stage: a paper with no DOI is matched,
// adopts the DOI, gets its Crossref record, and the match lands in the change
// log with its evidence and the citation fields it moved. A paper nothing
// verifies is stamped as looked up; a failed search is not.
func TestRunBackfillTitle(t *testing.T) {
	requireTestDB(t)

	const (
		userID   = "backfill-title-test@example.com"
		hitDoc   = "cccccccc-0004-0000-0000-000000000001"
		missDoc  = "cccccccc-0004-0000-0000-000000000002"
		errorDoc = "cccccccc-0004-0000-0000-000000000003"
		duality  = "The Duality of Technology: Rethinking the Concept of Technology in Organizations"
	)
	for _, d := range []struct{ id, title string }{
		{hitDoc, duality}, {missDoc, "A Paper Nobody Indexed"}, {errorDoc, "A Paper Asked While Upstream Was Down"},
	} {
		if _, err := db.DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, is_research_paper, user_id, user_name)
			VALUES ($1, $2, $3, 'Wanda J. Orlikowski', TRUE, $4, 'Test User')`, d.id, d.id+".pdf", d.title, userID); err != nil {
			t.Fatalf("seeding: %v", err)
		}
	}
	// The owner keeps Crossref but not the citation sources, so adopting the
	// DOI makes no further upstream calls.
	if _, err := db.DB.Exec(`
		INSERT INTO user_preferences (user_id, disable_opencitations, disable_openalex) VALUES ($1, TRUE, TRUE)
		ON CONFLICT (user_id) DO UPDATE SET disable_opencitations = TRUE, disable_openalex = TRUE`, userID); err != nil {
		t.Fatalf("seeding prefs: %v", err)
	}
	runID, err := db.CreateCitationBackfillRun(db.BackfillKindMetadata, "test-admin")
	if err != nil {
		t.Fatalf("create run: %v", err)
	}
	t.Cleanup(func() {
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)
		db.DB.Exec(`DELETE FROM user_preferences WHERE user_id = $1`, userID)
		db.DB.Exec(`DELETE FROM citation_backfill_runs WHERE id = $1`, runID)
	})

	origFind, origStore := findDOIByTitle, storeTitleCrossrefRecord
	t.Cleanup(func() { findDOIByTitle, storeTitleCrossrefRecord = origFind, origStore })
	findDOIByTitle = func(_ context.Context, _, docID string, q rag.TitleQuery, useCrossref, useOA bool) (rag.TitleMatch, bool, error) {
		if !useCrossref || useOA {
			t.Errorf("sources = crossref %v, openalex %v; want the owner's preferences", useCrossref, useOA)
		}
		switch docID {
		case hitDoc:
			return rag.TitleMatch{DOI: "10.1287/orsc.3.3.398", Source: "crossref", Title: duality, Year: "1992",
				TitleSimilarity: 1, AuthorsMatched: 1, AuthorsCompared: 1}, true, nil
		case errorDoc:
			return rag.TitleMatch{}, false, errors.New("both sources down")
		}
		return rag.TitleMatch{}, false, nil
	}
	storeTitleCrossrefRecord = func(_ context.Context, docID, doi string) bool {
		if err := db.SetDocumentRawCSL(docID, `{"type":"article-journal","container-title":"Organization Science","issued":{"date-parts":[[1992,8]]}}`); err != nil {
			t.Errorf("store csl: %v", err)
		}
		return true
	}

	backfillMetadataState.Lock()
	backfillMetadataState.runID = runID
	backfillMetadataState.title = titleCounters{}
	backfillMetadataState.Unlock()
	t.Cleanup(func() {
		backfillMetadataState.Lock()
		backfillMetadataState.runID = ""
		backfillMetadataState.Unlock()
	})

	runBackfillTitle()

	backfillMetadataState.Lock()
	got := backfillMetadataState.title
	backfillMetadataState.Unlock()
	if got.Matched != 1 || got.Crossref != 1 || got.Records != 1 || got.Changed != 1 || got.Unmatched < 1 || got.Errors < 1 {
		t.Fatalf("counters = %+v", got)
	}

	hit, _ := db.GetDocument(hitDoc)
	if hit.DOI != "10.1287/orsc.3.3.398" {
		t.Fatalf("doi = %q", hit.DOI)
	}
	ref := bibgen.FromDocument(*hit)
	if ref.Type != "article" || ref.Venue != "Organization Science" || ref.Year != "1992" {
		t.Fatalf("citation = type %q venue %q year %q; want the Crossref record applied", ref.Type, ref.Venue, ref.Year)
	}

	var missStamped, errStamped bool
	db.DB.QueryRow(`SELECT doi_lookup_at IS NOT NULL FROM documents WHERE id = $1`, missDoc).Scan(&missStamped)
	db.DB.QueryRow(`SELECT doi_lookup_at IS NOT NULL FROM documents WHERE id = $1`, errorDoc).Scan(&errStamped)
	if !missStamped || errStamped {
		t.Fatalf("doi_lookup_at stamped: unmatched %v (want true), failed %v (want false)", missStamped, errStamped)
	}

	changes, total, err := db.ListCitationChanges(runID, "title", 0, 10)
	if err != nil || total != 1 {
		t.Fatalf("changes = %d, %v; want 1", total, err)
	}
	c := changes[0]
	if c.DocumentID != hitDoc || !strings.Contains(c.Note, "10.1287/orsc.3.3.398") {
		t.Fatalf("change = %+v", c)
	}
	fields := map[string]string{}
	for _, f := range c.Fields {
		fields[f.Field] = f.After
	}
	if fields["DOI"] != "10.1287/orsc.3.3.398" || fields["container-title"] != "Organization Science" {
		t.Fatalf("logged fields = %+v", c.Fields)
	}
}

// TestRevertTitleMatches undoes a title match made on a DBLP-matched paper:
// the preprint DOI and title go, the venue's citation comes back, and the data
// fetched for the preprint is dropped. A DOI edited by hand since is kept, and
// a title match on a paper without a DBLP record is left alone.
func TestRevertTitleMatches(t *testing.T) {
	requireTestDB(t)

	const (
		userID   = "backfill-revert-test@example.com"
		usenix   = "cccccccc-0005-0000-0000-000000000001"
		edited   = "cccccccc-0005-0000-0000-000000000002"
		noDblp   = "cccccccc-0005-0000-0000-000000000003"
		title    = "Exploiting Something at Scale"
		preprint = "10.48550/arxiv.2401.00001"
		entry    = "@inproceedings{DBLP:conf/uss/Doe24,\n  author = {Jane Doe},\n  title = {Exploiting Something at Scale},\n  booktitle = {33rd {USENIX} Security Symposium},\n  year = {2024}\n}"
	)
	seed := func(id, dblpRec, rawBibtex, venue, venueType string) {
		t.Helper()
		if _, err := db.DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, is_research_paper, user_id, user_name, dblp_rec, raw_bibtex, venue, venue_type, pub_year)
			VALUES ($1, $2, $3, 'Jane Doe', TRUE, $4, 'Test User', $5, $6, $7, $8, '2024')`,
			id, id+".pdf", title, userID, dblpRec, rawBibtex, venue, venueType); err != nil {
			t.Fatalf("seeding: %v", err)
		}
	}
	seed(usenix, "conf/uss/Doe24", entry, "33rd USENIX Security Symposium", "conference")
	seed(edited, "conf/uss/Doe24", entry, "33rd USENIX Security Symposium", "conference")
	seed(noDblp, "", "", "", "")

	oldRun, err := db.CreateCitationBackfillRun(db.BackfillKindMetadata, "test-admin")
	if err != nil {
		t.Fatalf("create run: %v", err)
	}
	runID, err := db.CreateCitationBackfillRun(db.BackfillKindMetadata, "test-admin")
	if err != nil {
		t.Fatalf("create run: %v", err)
	}
	t.Cleanup(func() {
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)
		db.DB.Exec(`DELETE FROM citation_backfill_runs WHERE id = ANY($1)`, "{"+oldRun+","+runID+"}")
	})

	// What the first title stage did to each paper.
	for _, id := range []string{usenix, edited, noDblp} {
		db.DB.Exec(`UPDATE documents SET doi = $1, description = 'Exploiting Something at Scale (preprint)',
			raw_csl = '{}', citation_count = 3, citation_count_fetched_at = NOW() WHERE id = $2`, preprint, id)
		if err := db.RecordCitationChangeNote(oldRun, "title", id, userID, title, "OpenAlex title match → "+preprint,
			[]db.CitationFieldChange{
				{Field: "title", Before: title, After: "Exploiting Something at Scale (preprint)"},
				{Field: "DOI", Before: "", After: preprint},
			}); err != nil {
			t.Fatalf("seed change: %v", err)
		}
	}
	db.DB.Exec(`UPDATE documents SET doi = '10.5555/hand.picked' WHERE id = $1`, edited)

	backfillMetadataState.Lock()
	backfillMetadataState.runID = runID
	backfillMetadataState.revert = revertCounters{}
	backfillMetadataState.Unlock()
	t.Cleanup(func() {
		backfillMetadataState.Lock()
		backfillMetadataState.runID = ""
		backfillMetadataState.Unlock()
	})

	runRevertTitleMatches()

	backfillMetadataState.Lock()
	got := backfillMetadataState.revert
	backfillMetadataState.Unlock()
	if got.Total != 1 || got.Reverted != 1 || got.Errors != 0 {
		t.Fatalf("counters = %+v; want exactly the USENIX paper reverted", got)
	}

	d, _ := db.GetDocument(usenix)
	if d.DOI != "" || d.Description != title || d.RawCSL != "" || d.CitationCount != nil {
		t.Fatalf("usenix doc = doi %q title %q csl %q count %v; want the DBLP state back", d.DOI, d.Description, d.RawCSL, d.CitationCount)
	}
	ref := bibgen.FromDocument(*d)
	if ref.Type != "inproceedings" || ref.Repository != "" || ref.DOI != "" {
		t.Fatalf("citation = type %q repository %q doi %q; want the USENIX paper", ref.Type, ref.Repository, ref.DOI)
	}
	if e, _ := db.GetDocument(edited); e.DOI != "10.5555/hand.picked" {
		t.Fatalf("hand-edited DOI = %q; want it kept", e.DOI)
	}
	if n, _ := db.GetDocument(noDblp); n.DOI != preprint {
		t.Fatalf("non-DBLP paper DOI = %q; want its match kept", n.DOI)
	}

	changes, total, err := db.ListCitationChanges(runID, "dblp", 0, 10)
	if err != nil || total != 1 || changes[0].DocumentID != usenix || !strings.Contains(changes[0].Note, "Reverted") {
		t.Fatalf("revert log = %+v (%d, %v)", changes, total, err)
	}

	// A second run finds nothing left to do.
	if todo, _ := titleMatchesToRevert(); len(todo) != 0 {
		for _, it := range todo {
			if it.Change.UserID == userID {
				t.Fatalf("still to revert: %+v", it)
			}
		}
	}
}
