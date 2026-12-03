package dblpidx

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// buildTestIndex builds an index from testdata/sample.xml and returns it.
func buildTestIndex(t *testing.T) *Index {
	t.Helper()

	f, err := os.Open("testdata/sample.xml")
	if err != nil {
		t.Fatalf("open sample: %v", err)
	}
	defer f.Close()

	path := filepath.Join(t.TempDir(), "dblp-test.sqlite")
	stats, err := Build(context.Background(), f, path, "test-2026-09", nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	// Five publication records; the <www> homepage is not one of them.
	if stats.Records != 5 {
		t.Errorf("Records = %d, want 5", stats.Records)
	}
	if stats.Skipped != 1 {
		t.Errorf("Skipped = %d, want 1 (the www homepage)", stats.Skipped)
	}

	ix, err := OpenIndex(path)
	if err != nil {
		t.Fatalf("open index: %v", err)
	}
	t.Cleanup(func() { ix.Close() })
	return ix
}

func TestBuildMeta(t *testing.T) {
	ix := buildTestIndex(t)
	if ix.Version() != "test-2026-09" {
		t.Errorf("Version = %q, want %q", ix.Version(), "test-2026-09")
	}
	if ix.Records() != 5 {
		t.Errorf("Records = %d, want 5", ix.Records())
	}
}

// TestSearchExactTitle covers the common path: the extracted title matches a
// record's title once both are folded, and every record sharing that title is
// returned — here the conference paper and its CoRR preprint, which is exactly
// the pair the caller's "prefer a formal publication" rule has to choose from.
func TestSearchExactTitle(t *testing.T) {
	ix := buildTestIndex(t)

	got, err := ix.Search("Rolling Nearby Grouping Screening Through Estimated Modularity", 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	keys := map[string]string{}
	for _, r := range got {
		keys[r.Key] = r.Type
	}
	if keys["journals/jsds/OkaforBB24"] != "Journal Articles" {
		t.Errorf("journal record missing or misclassified: %v", keys)
	}
	if keys["journals/corr/abs-2301-99999"] != "Informal and Other Publications" {
		t.Errorf("CoRR preprint missing or misclassified: %v", keys)
	}
}

// TestSearchIgnoresAccentsAndMarkup verifies that a title carrying accents and
// inline markup in the dump is still found from the plain text a PDF yields.
func TestSearchIgnoresAccentsAndMarkup(t *testing.T) {
	ix := buildTestIndex(t)

	got, err := ix.Search("outlier screening in sensors with maximal range models", 5)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(got) == 0 || got[0].Key != "conf/fds/VarnholmDV17" {
		t.Fatalf("got %+v, want conf/fds/VarnholmDV17 first", got)
	}
	if want := "Mireille Vaudoët"; got[0].Authors[2] != want {
		t.Errorf("author = %q, want %q (the &euml; entity should be decoded)", got[0].Authors[2], want)
	}
	if strings.Contains(got[0].Title, "<") {
		t.Errorf("title carries markup: %q", got[0].Title)
	}
}

// TestSearchFallsBackToFullText verifies the second pass: a title the extractor
// mangled a word of no longer matches exactly, but its distinctive tokens still
// find the record.
func TestSearchFallsBackToFullText(t *testing.T) {
	ix := buildTestIndex(t)

	got, err := ix.Search("Outlier Screening in Sensors with Maximal Rauge Modelz", 5)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("expected the full-text pass to find the record")
	}
	if got[0].Key != "conf/fds/VarnholmDV17" {
		t.Errorf("best hit = %q, want conf/fds/VarnholmDV17", got[0].Key)
	}
}

// TestSearchOnSchemaV1 verifies that a schema-1 index (no records_terms)
// still opens — so upgrading does not switch DBLP off until the next rebuild —
// and answers exact matches without attempting the full-text pass.
func TestSearchOnSchemaV1(t *testing.T) {
	f, err := os.Open("testdata/sample.xml")
	if err != nil {
		t.Fatalf("open sample: %v", err)
	}
	defer f.Close()
	path := filepath.Join(t.TempDir(), "dblp-v1.sqlite")
	if _, err := Build(context.Background(), f, path, "test-2026-09", nil); err != nil {
		t.Fatalf("build: %v", err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open for downgrade: %v", err)
	}
	for _, stmt := range []string{
		`DROP TABLE records_terms`,
		`UPDATE meta SET value = '1' WHERE name = 'schema_version'`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	db.Close()

	ix, err := OpenIndex(path)
	if err != nil {
		t.Fatalf("a schema-1 index should still open: %v", err)
	}
	defer ix.Close()

	got, err := ix.Search("Outlier Screening in Sensors with Maximal Range Models", 5)
	if err != nil {
		t.Fatalf("exact search: %v", err)
	}
	if len(got) == 0 || got[0].Key != "conf/fds/VarnholmDV17" {
		t.Errorf("exact search = %+v, want conf/fds/VarnholmDV17", got)
	}

	got, err = ix.Search("Outlier Screening in Sensors with Maximal Rauge Modelz", 5)
	if err != nil {
		t.Fatalf("near-miss search: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected no full-text pass on a schema-1 index, got %+v", got)
	}
}

func TestSearchNoMatch(t *testing.T) {
	ix := buildTestIndex(t)

	got, err := ix.Search("Zygomorphic Quintessence of Nonexistent Bibliography", 5)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected no hits, got %+v", got)
	}
}

// TestLookupResolvesCrossref verifies that a conference paper picks up its
// venue from the proceedings record it points at — the paper's own <booktitle>
// is only the short tag "FDS".
func TestLookupResolvesCrossref(t *testing.T) {
	ix := buildTestIndex(t)

	rec, err := ix.Lookup("conf/fds/VarnholmDV17")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if !strings.HasPrefix(rec.Booktitle, "Proceedings of the 23rd XYZ FDS") {
		t.Errorf("Booktitle = %q, want the full proceedings title", rec.Booktitle)
	}
	if rec.Publisher != "XYZ" {
		t.Errorf("Publisher = %q, want XYZ", rec.Publisher)
	}
	if len(rec.Editors) != 1 || rec.Editors[0] != "Rosa M. Teller" {
		t.Errorf("Editors = %v, want the proceedings editor", rec.Editors)
	}
	if rec.DOI != "10.5555/1000001.1000002" {
		t.Errorf("DOI = %q", rec.DOI)
	}
	if rec.ISBN != "978-0-000-00000-2" {
		t.Errorf("ISBN = %q, want the proceedings ISBN", rec.ISBN)
	}
}

func TestLookupNotFound(t *testing.T) {
	ix := buildTestIndex(t)

	if _, err := ix.Lookup("conf/nope/Nobody99"); err == nil {
		t.Fatal("expected an error for an unknown key")
	}
}

// TestBibtexConference pins the rendered entry against DBLP's condensed
// format, as dblp.org's .bib endpoint serves it.
func TestBibtexConference(t *testing.T) {
	ix := buildTestIndex(t)

	rec, err := ix.Lookup("conf/fds/VarnholmDV17")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	want := `@inproceedings{DBLP:conf/fds/VarnholmDV17,
  author       = {Ilse Varnholm and
                  Jean{-}Marc Delorme and
                  Mireille Vaudoët},
  editor       = {Rosa M. Teller},
  title        = {Outlier Screening in Sensors with Maximal Range Models},
  booktitle    = {Proceedings of the 23rd {XYZ} {FDS} International Conference on Fictional Data Science, Lisbon, Portugal, August 13 - 17, 2017},
  pages        = {1067--1075},
  publisher    = {{XYZ}},
  year         = {2017},
  isbn         = {978-0-000-00000-2},
  url          = {https://doi.org/10.5555/1000001.1000002},
  doi          = {10.5555/1000001.1000002},
  biburl       = {https://dblp.org/rec/conf/fds/VarnholmDV17.bib},
  bibsource    = {dblp computer science bibliography, https://dblp.org}
}`
	if got := Bibtex(rec); got != want {
		t.Errorf("Bibtex mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestBibtexJournal(t *testing.T) {
	ix := buildTestIndex(t)

	rec, err := ix.Lookup("journals/jsds/OkaforBB24")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	want := `@article{DBLP:journals/jsds/OkaforBB24,
  author       = {Lina Okafor and
                  Tomas Berg},
  title        = {Rolling Nearby Grouping Screening Through Estimated Modularity},
  journal      = {{QRS} Trans. Synth. Data},
  volume       = {10},
  number       = {1},
  pages        = {12--22},
  year         = {2024},
  url          = {https://doi.org/10.5555/1000003.1000004},
  doi          = {10.5555/1000003.1000004},
  biburl       = {https://dblp.org/rec/journals/jsds/OkaforBB24.bib},
  bibsource    = {dblp computer science bibliography, https://dblp.org}
}`
	if got := Bibtex(rec); got != want {
		t.Errorf("Bibtex mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// TestDistinctiveMatch pins the shape of the full-text expression: tokens the
// index has never seen are dropped rather than required, and what is left is
// matched pairwise so bm25 can rank on how much of the title a record matches.
func TestDistinctiveMatch(t *testing.T) {
	ix := buildTestIndex(t)

	got, err := ix.distinctiveMatch(IndexKey("Outlier Screenlng in Sensors with Maximal Range Modelz"))
	if err != nil {
		t.Fatalf("distinctiveMatch: %v", err)
	}
	for _, absent := range []string{"screenlng", "modelz"} {
		if strings.Contains(got, absent) {
			t.Errorf("expected %q to be dropped, got %s", absent, got)
		}
	}
	for _, present := range []string{"outlier", "maximal"} {
		if !strings.Contains(got, `"`+present+`"`) {
			t.Errorf("expected %q in the expression, got %s", present, got)
		}
	}
	// Any two of the tokens, not any one: a single shared word is a different
	// paper, and ORing single tokens hands bm25 every row that carries one.
	if !strings.Contains(got, `("maximal" "outlier") OR `) && !strings.Contains(got, `("outlier" "maximal") OR `) {
		t.Errorf("expected a pairwise expression, got %s", got)
	}

	// A title whose tokens are almost all unknown is a different title, not a
	// near miss: it must not fall back to ranking the corpus by one word.
	got, err = ix.distinctiveMatch(IndexKey("Zygomorphic Quintessence Unfindable Sensors"))
	if err != nil {
		t.Fatalf("distinctiveMatch: %v", err)
	}
	if got != "" {
		t.Errorf("expected no expression from one surviving token, got %s", got)
	}
}

func TestPairwiseMatch(t *testing.T) {
	for _, tc := range []struct {
		in   []string
		want string
	}{
		{nil, ""},
		{[]string{`"a"`}, `"a"`},
		{[]string{`"a"`, `"b"`}, `("a" "b")`},
		{[]string{`"a"`, `"b"`, `"c"`}, `("a" "b") OR ("a" "c") OR ("b" "c")`},
	} {
		if got := pairwiseMatch(tc.in); got != tc.want {
			t.Errorf("pairwiseMatch(%v) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestIndexKey(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Outlier Screening in Sensors with Maximal Range Models.", "outlier screening in sensors with maximal range models"},
		{"Über die Möglichkeit", "uber die moglichkeit"},
		// Mathematical-italic letters fold back to plain ones, so a title a PDF
		// yields as a formula still matches the way DBLP spells it.
		{"Breaking The 𝑂(𝑛1/(2𝑘-1)) Barrier", "breaking the o n1 2k 1 barrier"},
		{"   ", ""},
	}
	for _, tc := range cases {
		if got := IndexKey(tc.in); got != tc.want {
			t.Errorf("IndexKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFoldsLigatures(t *testing.T) {
	// Æ is a letter in its own right, so normalization leaves it alone; without
	// an explicit fold, "ÆPIC Leak" and the "AEPIC Leak" a reader types for it
	// never meet.
	if got, want := IndexKey("ÆPIC Leak"), IndexKey("AEPIC Leak"); got != want {
		t.Errorf("IndexKey(%q) = %q, want %q", "ÆPIC Leak", got, want)
	}
	if got := IndexKey("Straße Ø Łódź"); got != "strasse o lodz" {
		t.Errorf("IndexKey = %q", got)
	}
}

func TestUndisambiguate(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Tomas Berg 0001", "Tomas Berg"},
		{"Lina Okafor 0039", "Lina Okafor"},
		{"Ilse Varnholm", "Ilse Varnholm"},
		{"Kevin R. B. Butler", "Kevin R. B. Butler"},
	}
	for _, tc := range cases {
		if got := Undisambiguate(tc.in); got != tc.want {
			t.Errorf("Undisambiguate(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPageRange(t *testing.T) {
	cases := []struct{ in, want string }{
		{"1067-1075", "1067--1075"},
		{"12--22", "12--22"},
		{"1:1-1:20", "1:1--1:20"},
		{"42", "42"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := pageRange(tc.in); got != tc.want {
			t.Errorf("pageRange(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestProtectAcronyms(t *testing.T) {
	cases := []struct{ in, want string }{
		{"QRS Trans. Synth. Data", "{QRS} Trans. Synth. Data"},
		{"Proceedings of the 23rd XYZ FDS International Conference", "Proceedings of the 23rd {XYZ} {FDS} International Conference"},
		{"A Study of RAM, ROM.", "A Study of {RAM}, {ROM}."},
		// Two-letter province and state codes stay unbraced, as in DBLP's output.
		{"Data Science, Lisbon, NS, Portugal", "Data Science, Lisbon, NS, Portugal"},
		{"Outlier Screening in Sensors", "Outlier Screening in Sensors"},
	}
	for _, tc := range cases {
		if got := protectAcronyms(tc.in); got != tc.want {
			t.Errorf("protectAcronyms(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestStoreSwapsOnNewManifest verifies that a store picks up a newly published
// index without a restart, which is how a rebuild reaches a running process.
func TestStoreSwapsOnNewManifest(t *testing.T) {
	dir := t.TempDir()

	publish := func(version string) {
		f, err := os.Open("testdata/sample.xml")
		if err != nil {
			t.Fatalf("open sample: %v", err)
		}
		defer f.Close()
		file := "dblp-" + version + ".sqlite"
		if _, err := Build(context.Background(), f, filepath.Join(dir, file), version, nil); err != nil {
			t.Fatalf("build %s: %v", version, err)
		}
		if err := WriteManifest(dir, &Manifest{
			SchemaVersion: SchemaVersion, Version: version, File: file, Records: 5,
		}); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
	}

	s := NewStore(dir)
	if _, err := s.Get(); err == nil {
		t.Fatal("expected ErrUnavailable before anything is published")
	}

	publish("2026-09")
	if err := s.Reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	ix, err := s.Get()
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if ix.Version() != "2026-09" {
		t.Fatalf("Version = %q, want 2026-09", ix.Version())
	}

	// Reloading an unchanged manifest keeps the same handle.
	if err := s.Reload(); err != nil {
		t.Fatalf("reload unchanged: %v", err)
	}
	if again, _ := s.Get(); again != ix {
		t.Error("an unchanged manifest should not reopen the index")
	}

	publish("2026-10")
	if err := s.Reload(); err != nil {
		t.Fatalf("reload after publish: %v", err)
	}
	next, err := s.Get()
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if next.Version() != "2026-10" {
		t.Errorf("Version = %q, want 2026-10", next.Version())
	}
}

// TestBuildBrowser checks the offline edition's copy: every record in the
// shard its title hash names, found by that hash, and the proceedings a
// crossref points at in shard 0.
func TestBuildBrowser(t *testing.T) {
	ix := buildTestIndex(t)
	prefix := filepath.Join(t.TempDir(), "browser")
	stats, err := BuildBrowser(context.Background(), ix.Path(), prefix)
	if err != nil {
		t.Fatalf("build browser: %v", err)
	}
	if stats.Records != ix.Records() {
		t.Errorf("Records = %d, want %d", stats.Records, ix.Records())
	}
	open := func(i int) *sql.DB {
		db, err := sql.Open("sqlite", "file:"+BrowserShardPath(prefix, i)+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	var total int64
	for i := 0; i < BrowserShards; i++ {
		var n int64
		if err := open(i).QueryRow(`SELECT count(*) FROM records`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		total += n
		var shards string
		if err := open(i).QueryRow(`SELECT value FROM meta WHERE name = 'shards'`).Scan(&shards); err != nil || shards != strconv.Itoa(BrowserShards) {
			t.Errorf("shard %d meta shards = %q (%v)", i, shards, err)
		}
	}
	if total != ix.Records() {
		t.Errorf("records across shards = %d, want %d", total, ix.Records())
	}

	title := "Rolling Nearby Grouping Screening Through Estimated Modularity"
	hash := titleHashOfKey(IndexKey(title))
	db := open(int(hash % BrowserShards))
	var key, typ, link, doi string
	if err := db.QueryRow(`SELECT key, type, url, doi FROM records WHERE title_hash = ? AND type = 'j'`, hash).Scan(&key, &typ, &link, &doi); err != nil {
		t.Fatalf("find by title hash: %v", err)
	}
	// Stored compactly: the class as a letter, the DOI's own link left out.
	if key != "journals/jsds/OkaforBB24" || link != "" || doi != "10.5555/1000003.1000004" {
		t.Errorf("key/url/doi = %q/%q/%q", key, link, doi)
	}
	var procTitle string
	if err := open(0).QueryRow(`SELECT title FROM proceedings WHERE key = 'conf/fds/2017'`).Scan(&procTitle); err != nil || procTitle == "" {
		t.Errorf("proceedings conf/fds/2017: %q (%v)", procTitle, err)
	}

	gz := BrowserShardPath(prefix, 0) + ".gz"
	size, sum, err := GzipFile(BrowserShardPath(prefix, 0), gz)
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	if info, _ := os.Stat(gz); info == nil || info.Size() != size || len(sum) != 64 {
		t.Errorf("gzip size/sum = %d/%q", size, sum)
	}
}

// TestTitleHashFixture pins IndexKey and the title hash on titles that
// exercise folding. The offline edition's browser matcher must compute the
// same values to find records by hash, so these are a cross-language contract.
func TestTitleHashFixture(t *testing.T) {
	cases := []struct {
		title, key string
		hash       int64
	}{
		{"Rolling Nearby Grouping Screening Through Estimated Modularity",
			"rolling nearby grouping screening through estimated modularity", 1127098314311881},
		{"Vaudoët: ÆPIC 𝑂(𝑛) — test", "vaudoet aepic o n test", 5742300301362822},
		{"A", "a", 1086646154030220},
		{"", "", 0},
	}
	for _, c := range cases {
		if got := IndexKey(c.title); got != c.key {
			t.Errorf("IndexKey(%q) = %q, want %q", c.title, got, c.key)
		}
		if got := titleHashOfKey(IndexKey(c.title)); got != c.hash {
			t.Errorf("title hash of %q = %d, want %d", c.title, got, c.hash)
		}
	}
}
