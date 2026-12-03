package rag

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/openalex"
	"github.com/Jumpst3r/amberglow/backend/opencitations"
)

// CleanDisplayTitle cleans a parsed title for display: strips trailing
// punctuation/venue fragments, normalizes whitespace, and truncates.
func CleanDisplayTitle(title string) string {
	s := strings.TrimSpace(title)
	if s == "" {
		return s
	}

	// Strip trailing venue fragments like "In Proceedings...", "Journal of...", etc.
	venueRe := regexp.MustCompile(`(?i)[,.]?\s*(?:In\s+(?:Proc|proceedings)|Journal\s+of|IEEE|ACM|Springer|LNCS|arXiv|Available\s+at|Retrieved\s+from).*$`)
	s = venueRe.ReplaceAllString(s, "")

	// Strip trailing punctuation and whitespace
	s = strings.TrimRight(s, " \t.,;:!?-–—")

	// Normalize internal whitespace
	s = regexp.MustCompile(`\s+`).ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)

	// Truncate to ~60 chars at word boundary
	if len(s) > 60 {
		cut := strings.LastIndex(s[:60], " ")
		if cut > 30 {
			s = s[:cut] + "…"
		} else {
			s = s[:60] + "…"
		}
	}

	return s
}

// NormalizeTitle lowercases, strips punctuation, and collapses whitespace.
func NormalizeTitle(title string) string {
	var b strings.Builder
	lastSpace := false
	for _, r := range strings.ToLower(title) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// longestCommonSubstringRatio computes the ratio of the longest common
// substring length to the shorter string's length.
func longestCommonSubstringRatio(a, b string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	// Use shorter string as rows to save memory
	if len(a) > len(b) {
		a, b = b, a
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	maxLen := 0

	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				curr[j] = prev[j-1] + 1
				if curr[j] > maxLen {
					maxLen = curr[j]
				}
			} else {
				curr[j] = 0
			}
		}
		prev, curr = curr, prev
		for k := range curr {
			curr[k] = 0
		}
	}

	shorter := len(a)
	return float64(maxLen) / float64(shorter)
}

// ── Reference enrichment (outgoing citations) ───────────────────────────────

// maxReferences caps how many references are stored for one document. Reference
// lists are short compared with citation lists — a survey with several hundred
// entries is the extreme — so the cap only guards against a pathological record.
const maxReferences = 500

// SourceResult reports what a single upstream source contributed to a
// citation-data fetch — references, citing papers or a citation count. Queried
// is false when the user has opted the source out; Err records a failure that
// did not necessarily sink the fetch, because the other source may still have
// answered.
type SourceResult struct {
	Queried bool  // the source was enabled and called
	Count   int   // records the source returned (or the count it reported)
	Err     error // non-nil when the call failed
}

// ReferenceResult summarises a reference fetch across both sources: how many
// distinct references the merge produced, and how each source fared. The
// refetch UI renders one row per source from it.
type ReferenceResult struct {
	Merged        int // distinct references after deduplication
	Stored        int // rows actually written to the database
	OpenCitations SourceResult
	OpenAlex      SourceResult
}

// AnySourceAnswered reports whether at least one enabled source returned
// without error, i.e. whether the merged (possibly empty) list is meaningful:
// an empty list then means "no references indexed", not "nothing could be
// reached".
func (r ReferenceResult) AnySourceAnswered() bool {
	return (r.OpenCitations.Queried && r.OpenCitations.Err == nil) ||
		(r.OpenAlex.Queried && r.OpenAlex.Err == nil)
}

// AllSourcesAnswered reports whether every source that was queried returned
// without error, i.e. whether the merged list is the complete picture both
// indexes can give. When it is false the list is partial — one index was
// unreachable — so it may be missing references a previous fetch already found.
func (r ReferenceResult) AllSourcesAnswered() bool {
	if !r.AnySourceAnswered() {
		return false
	}
	return r.OpenCitations.Err == nil && r.OpenAlex.Err == nil
}

// firstErr returns the first source error, used when no source answered.
func (r ReferenceResult) firstErr() error {
	if r.OpenCitations.Err != nil {
		return r.OpenCitations.Err
	}
	return r.OpenAlex.Err
}

// ExtractAndStoreCitations fetches a document's outgoing references from
// OpenCitations and OpenAlex, merges them, and appends the ones not already
// stored. Requires a DOI. Used by the ingestion pipeline on a fresh document;
// references already recorded for the document are left alone, so a second pass
// over the same paper tops up coverage instead of duplicating rows.
func ExtractAndStoreCitations(ctx context.Context, docID string, userID string, doi string, useOC, useOA bool) error {
	if doi == "" {
		logging.Ctx(ctx).Warnf("[citations] no DOI for doc %s, skipping reference extraction", docID)
		return nil
	}
	if !useOC && !useOA {
		logging.Ctx(ctx).Warnf("[citations] both citation sources disabled for user %s, skipping doc %s", logsafe.User(userID), docID)
		return nil
	}

	collected, res := fetchCitations(ctx, userID, doi, useOC, useOA)
	if !res.AnySourceAnswered() {
		return fmt.Errorf("fetch references for %s: %w", doi, res.firstErr())
	}
	if len(collected) == 0 {
		logging.Ctx(ctx).Infof("[citations] no references found for doi %s (opencitations=%d openalex=%d)",
			doi, res.OpenCitations.Count, res.OpenAlex.Count)
		return nil
	}

	stored, err := appendNewCitations(docID, collected)
	if err != nil {
		return err
	}
	logging.Ctx(ctx).Infof("[citations] stored %d new references for doc %s (opencitations=%d openalex=%d)",
		stored, docID, res.OpenCitations.Count, res.OpenAlex.Count)
	return nil
}

// RefetchCitations re-pulls a document's outgoing references from both sources
// and updates the stored rows, returning a per-source breakdown. An error is
// returned only when every enabled source failed — one source answering is
// enough to proceed.
//
// How the result is written depends on how complete it is. When every queried
// source answered, the merged list is the full picture and replaces what was
// there, so references an index has since withdrawn disappear. When one source
// failed, the list is partial: the stored rows are topped up with whatever is
// new instead, because replacing them would drop references the missing index
// had contributed on an earlier run. An empty result never touches the stored
// rows at all.
func RefetchCitations(ctx context.Context, docID string, userID string, doi string, useOC, useOA bool) (ReferenceResult, error) {
	if doi == "" || (!useOC && !useOA) {
		return ReferenceResult{}, nil
	}

	collected, res := fetchCitations(ctx, userID, doi, useOC, useOA)
	if !res.AnySourceAnswered() {
		return res, fmt.Errorf("fetch references for %s: %w", doi, res.firstErr())
	}
	if len(collected) == 0 {
		return res, nil
	}

	if !res.AllSourcesAnswered() {
		stored, err := appendNewCitations(docID, collected)
		if err != nil {
			return res, err
		}
		res.Stored = stored
		logging.Ctx(ctx).Infof("[citations] topped up %d references for doc %s after a partial fetch (opencitations=%d openalex=%d)",
			stored, docID, res.OpenCitations.Count, res.OpenAlex.Count)
		return res, nil
	}

	if err := db.DeleteCitationsByDocID(docID); err != nil {
		return res, fmt.Errorf("delete existing citations: %w", err)
	}
	if err := db.InsertCitations(docID, collected); err != nil {
		return res, fmt.Errorf("insert citations: %w", err)
	}
	res.Stored = len(collected)
	logging.Ctx(ctx).Infof("[citations] refetched %d references for doc %s (opencitations=%d openalex=%d)",
		len(collected), docID, res.OpenCitations.Count, res.OpenAlex.Count)
	return res, nil
}

// appendNewCitations stores the references the document does not already have,
// returning how many rows were written. Keeping the existing rows is what makes
// a re-run safe: a second ingestion pass, or a refetch where one index was
// unreachable, adds coverage instead of duplicating or discarding it.
func appendNewCitations(docID string, collected []db.Citation) (int, error) {
	existing, err := db.GetCitationsByDocID(docID)
	if err != nil {
		return 0, fmt.Errorf("load existing citations: %w", err)
	}

	fresh := collected
	if len(existing) > 0 {
		have := make(map[string]bool, len(existing))
		for _, c := range existing {
			if c.ReferenceDOI != "" {
				have[normalizeRefDOI(c.ReferenceDOI)] = true
			}
		}
		fresh = make([]db.Citation, 0, len(collected))
		for _, c := range collected {
			if !have[normalizeRefDOI(c.ReferenceDOI)] {
				fresh = append(fresh, c)
			}
		}
	}
	if len(fresh) == 0 {
		return 0, nil
	}

	if err := db.InsertCitations(docID, fresh); err != nil {
		return 0, fmt.Errorf("insert citations: %w", err)
	}
	return len(fresh), nil
}

// fetchCitations pulls the outgoing references for doi from every enabled
// source, merges them into one deduplicated list and enriches each entry with
// bibliographic metadata, without touching the database.
//
// OpenCitations and OpenAlex index overlapping but far from identical slices of
// the literature, so the union is materially larger than either alone. The two
// are queried concurrently; OpenAlex resolves its own references to full
// bibliographic records, and whatever it does not cover is filled from
// OpenCitations' batched metadata endpoint. References that already exist in
// the user's library are linked via MatchedDocID.
//
// The returned ReferenceResult records how each source fared, so callers can
// tell "no references indexed" apart from "both sources failed".
func fetchCitations(ctx context.Context, userID string, doi string, useOC, useOA bool) ([]db.Citation, ReferenceResult) {
	var res ReferenceResult

	// DOI → doc ID index for library matching, over every document the user can
	// reach. A dedicated projection keeps this cheap enough to call per document
	// in the bulk refresh jobs.
	libDOIIndex, err := db.ListDocumentDOIsByUserID(userID)
	if err != nil {
		logging.Ctx(ctx).Errorf("[citations] failed to index user library DOIs: %v", err)
		libDOIIndex = nil
	}

	var (
		mu     sync.Mutex
		ocDOIs []string
		oaRefs []openalex.WorkRef
	)
	var wg sync.WaitGroup

	if useOC {
		res.OpenCitations.Queried = true
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "rag.fetchCitations")
			defer wg.Done()
			dois, err := opencitations.DefaultClient.GetReferenceDOIs(ctx, doi)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				res.OpenCitations.Err = fmt.Errorf("opencitations references: %w", err)
				logging.Ctx(ctx).Errorf("[citations] opencitations references failed for %s: %v", doi, err)
				return
			}
			ocDOIs = dois
			res.OpenCitations.Count = len(dois)
		}()
	}

	if useOA {
		res.OpenAlex.Queried = true
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "rag.fetchCitations")
			defer wg.Done()
			refs, err := openalex.DefaultClient.GetReferencedWorks(ctx, doi, maxReferences)
			mu.Lock()
			defer mu.Unlock()
			// GetReferencedWorks returns whatever it collected before a mid-paging
			// failure, so keep the partial list and still record the error.
			oaRefs = refs
			res.OpenAlex.Count = len(refs)
			if err != nil {
				res.OpenAlex.Err = fmt.Errorf("openalex references: %w", err)
				logging.Ctx(ctx).Errorf("[citations] openalex references failed for %s (%d partial): %v", doi, len(refs), err)
			}
		}()
	}

	wg.Wait()
	logging.Ctx(ctx).Infof("[citations] references for %s: opencitations=%d openalex=%d", doi, res.OpenCitations.Count, res.OpenAlex.Count)

	order := mergeReferenceDOIs(ocDOIs, oaRefs, doi)
	res.Merged = len(order)
	if len(order) == 0 {
		return nil, res
	}

	// OpenAlex returns each reference's metadata inline with the list; whatever
	// it does not cover is filled from OpenCitations' batched metadata endpoint —
	// one request per 50 DOIs rather than one request per reference.
	metaByDOI := referenceMetaFromWorks(oaRefs, order)
	if useOC {
		missing := make([]string, 0, len(order))
		for _, d := range order {
			if _, ok := metaByDOI[d]; !ok {
				missing = append(missing, d)
			}
		}
		if len(missing) > 0 {
			ocMeta, err := opencitations.DefaultClient.GetPaperMetadataBatch(ctx, missing)
			if err != nil {
				// A partial map is returned alongside the error; use what arrived.
				logging.Ctx(ctx).Errorf("[citations] opencitations metadata batch for %s: %v", doi, err)
			}
			for d, m := range ocMeta {
				d = normalizeRefDOI(d)
				if m == nil || d == "" {
					continue
				}
				if _, ok := metaByDOI[d]; ok {
					continue
				}
				metaByDOI[d] = refMeta{Title: m.Title, Authors: m.Authors, Year: m.PubYear}
			}
		}
	}

	return buildCitationRows(order, metaByDOI, libDOIIndex), res
}

// mergeReferenceDOIs unions the reference DOIs the two sources returned into one
// ordered, deduplicated list of bare lower-cased DOIs. OpenCitations goes first
// so its ordering survives where both sources agree, then the references only
// OpenAlex knows about. The paper's own DOI is dropped (some records cite
// themselves through an erratum) and the result is capped at maxReferences.
func mergeReferenceDOIs(ocDOIs []string, oaRefs []openalex.WorkRef, self string) []string {
	order := make([]string, 0, len(ocDOIs)+len(oaRefs))
	seen := make(map[string]bool, len(ocDOIs)+len(oaRefs))
	selfDOI := normalizeRefDOI(self)

	add := func(d string) {
		d = normalizeRefDOI(d)
		if d == "" || d == selfDOI || seen[d] || len(order) >= maxReferences {
			return
		}
		seen[d] = true
		order = append(order, d)
	}
	for _, d := range ocDOIs {
		add(d)
	}
	for _, w := range oaRefs {
		add(w.DOI)
	}
	return order
}

// referenceMetaFromWorks indexes the bibliographic metadata OpenAlex resolved
// for its references, keyed by bare lower-cased DOI and restricted to the
// merged reference set. Works with nothing but a DOI are left out so the
// OpenCitations lookup still gets a chance at them.
func referenceMetaFromWorks(oaRefs []openalex.WorkRef, order []string) map[string]refMeta {
	wanted := make(map[string]bool, len(order))
	for _, d := range order {
		wanted[d] = true
	}
	meta := make(map[string]refMeta, len(order))
	for _, w := range oaRefs {
		d := normalizeRefDOI(w.DOI)
		if d == "" || !wanted[d] {
			continue
		}
		if w.Title == "" && w.Authors == "" && w.PubYear == "" {
			continue
		}
		meta[d] = refMeta{Title: w.Title, Authors: w.Authors, Year: w.PubYear}
	}
	return meta
}

// buildCitationRows turns the merged reference DOIs into citation rows, attaching
// whatever metadata was resolved and linking references the user already has in
// their library. A reference with no metadata still gets a row: the DOI alone is
// enough for the citation graph, and a later refetch can fill the rest in.
func buildCitationRows(order []string, metaByDOI map[string]refMeta, libDOIIndex map[string]string) []db.Citation {
	rows := make([]db.Citation, 0, len(order))
	for _, refDOI := range order {
		c := db.Citation{ReferenceDOI: refDOI, RawReference: refDOI}
		if libDocID, ok := libDOIIndex[refDOI]; ok {
			id := libDocID
			c.MatchedDocID = &id
		}
		if m, ok := metaByDOI[refDOI]; ok {
			c.ParsedTitle = m.Title
			c.ParsedAuthors = m.Authors
			c.ParsedYear = m.Year
			if m.Title != "" {
				c.RawReference = fmt.Sprintf("%s. %s (%s). doi:%s", m.Authors, m.Title, m.Year, refDOI)
			}
		}
		rows = append(rows, c)
	}
	return rows
}

// refMeta is the subset of bibliographic metadata a reference row stores,
// whichever source supplied it.
type refMeta struct {
	Title   string
	Authors string
	Year    string
}

// normalizeRefDOI reduces a DOI to the bare lower-cased form used as the key
// for reference deduplication and library matching. Upstream records carry the
// same DOI as "10.1/x", "doi:10.1/X" or "https://doi.org/10.1/x".
func normalizeRefDOI(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	for _, p := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"} {
		if strings.HasPrefix(s, p) {
			s = strings.TrimSpace(s[len(p):])
			break
		}
	}
	return s
}

// ── Bibliographic lookup for a bare DOI ─────────────────────────────────────

// PaperFacts is the bibliographic metadata the citation sources can supply for
// a DOI. Empty fields mean "no source knew", never "the value is blank".
type PaperFacts struct {
	Title    string
	Authors  string
	PubYear  string
	Venue    string
	Abstract string
}

// Empty reports whether no source supplied anything at all.
func (f PaperFacts) Empty() bool {
	return f.Title == "" && f.Authors == "" && f.PubYear == "" && f.Venue == "" && f.Abstract == ""
}

// LookupPaperFacts asks every enabled citation source what it knows about a DOI
// and merges the answers field by field, so a paper missing from one index is
// still described by the other.
//
// OpenAlex leads because it carries fields OpenCitations does not (an abstract,
// a reliable venue); OpenCitations fills whatever OpenAlex left blank. Both are
// queried concurrently. Failures are logged and treated as "knows nothing" —
// this runs during ingestion, where a missing venue is not worth failing over.
func LookupPaperFacts(ctx context.Context, doi string, useOC, useOA bool) PaperFacts {
	if doi == "" || (!useOC && !useOA) {
		return PaperFacts{}
	}

	var (
		mu     sync.Mutex
		ocMeta *opencitations.PaperMetadata
		oaWork openalex.Work
		wg     sync.WaitGroup
	)

	if useOC {
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "rag.LookupPaperFacts")
			defer wg.Done()
			meta, err := opencitations.DefaultClient.GetPaperMetadata(ctx, doi)
			if err != nil {
				logging.Ctx(ctx).Errorf("[citations] opencitations metadata for %s: %v", doi, err)
				return
			}
			mu.Lock()
			ocMeta = meta
			mu.Unlock()
		}()
	}

	if useOA {
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "rag.LookupPaperFacts")
			defer wg.Done()
			works, err := openalex.DefaultClient.EnrichByDOIs(ctx, []string{doi})
			if err != nil {
				logging.Ctx(ctx).Errorf("[citations] openalex metadata for %s: %v", doi, err)
			}
			mu.Lock()
			oaWork = works[normalizeRefDOI(doi)]
			mu.Unlock()
		}()
	}

	wg.Wait()

	facts := PaperFacts{
		Title:    oaWork.Title,
		Authors:  oaWork.Authors,
		PubYear:  oaWork.PubYear,
		Venue:    oaWork.Venue,
		Abstract: oaWork.Abstract,
	}
	if ocMeta != nil {
		if facts.Title == "" {
			facts.Title = ocMeta.Title
		}
		if facts.Authors == "" {
			facts.Authors = ocMeta.Authors
		}
		if facts.PubYear == "" {
			facts.PubYear = ocMeta.PubYear
		}
		if facts.Venue == "" {
			facts.Venue = ocMeta.Venue
		}
	}
	return facts
}
