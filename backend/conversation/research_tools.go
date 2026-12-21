package conversation

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/openalex"
	"github.com/Jumpst3r/amberglow/backend/rerank"
)

// The live research actions: the library through the same search and rerank
// as the standard pipeline, the outside world through OpenAlex.

// researchSearchShape sizes one library action: narrower than a full
// retrieval, since each one answers a sub-question.
var researchSearchShape = retrievalShape{topK: 8, perDoc: 3, candidates: 40}

const (
	// externalSearchHits is how many OpenAlex hits a search looks at.
	externalSearchHits = 15
	// externalCitationCandidates bounds the references or citing papers
	// looked at for one paper.
	externalCitationCandidates = 50
	// externalAbstractCandidates is how many of those get their abstract
	// fetched and scored.
	externalAbstractCandidates = 15
	// externalKeep is the most external papers one action adds.
	externalKeep = 3
	// minExternalScore is the reranker score an external abstract needs to
	// count as relevant: the partial-evidence bar.
	minExternalScore = minimumPartialEvidenceScore
)

// openAlexAPI is the part of the OpenAlex client research uses.
type openAlexAPI interface {
	SearchWorks(ctx context.Context, query string, limit int) ([]openalex.SearchHit, error)
	GetReferencedWorks(ctx context.Context, doi string, limit int) ([]openalex.WorkRef, error)
	GetCitingWorks(ctx context.Context, doi string, limit int) ([]openalex.CitingWork, error)
	EnrichByDOIs(ctx context.Context, dois []string) (map[string]openalex.Work, error)
}

type liveResearchTools struct {
	userID   string
	scope    CollectionScope
	question string
	oa       openAlexAPI

	libraryOnce sync.Once
	library     *libraryIndex // the papers the searched library holds
}

func newLiveResearchTools(userID string, scope CollectionScope, question string) *liveResearchTools {
	return &liveResearchTools{userID: userID, scope: scope, question: question, oa: openalex.DefaultClient}
}

func (t *liveResearchTools) searchLibrary(ctx context.Context, query string, filter metadataFilter, within []string) ([]Source, error) {
	f := t.scope.Filter()
	if !filter.empty() {
		ids, truncated, err := db.FilterDocumentsByMetadata(t.userID, filter.Authors, filter.YearFrom, filter.YearTo)
		switch {
		case err != nil:
			return nil, fmt.Errorf("metadata filter: %w", err)
		case len(ids) == 0:
			return nil, nil
		case truncated:
			// Too broad to pass as a list: search unfiltered, as retrieval
			// does, rather than only the most recent matches.
		default:
			f.Within = ids
		}
	}
	if within = libraryDocIDs(within); len(within) > 0 {
		var ok bool
		if f, ok = withinFocus(f, within); !ok {
			return nil, nil
		}
	}
	r, err := searchAndRerank(ctx, []string{query}, query, t.userID, f, researchSearchShape, searchOptions{}, true, nil)
	if err != nil {
		return nil, err
	}
	return r.sources, nil
}

// readPaperShape sizes a read of one paper: no per-paper cap (it is one
// paper), and enough candidates that the passages not yet gathered remain
// once those already held are set aside.
var readPaperShape = retrievalShape{topK: readPaperPassages, perDoc: readPaperPassages, candidates: 40}

// readPaperPassages is how many new passages one read of a paper adds.
const readPaperPassages = 5

func (t *liveResearchTools) readPaper(ctx context.Context, query, docID string, exclude map[string]bool) ([]Source, error) {
	ids := libraryDocIDs([]string{docID})
	if len(ids) == 0 {
		return nil, nil
	}
	f, ok := withinFocus(t.scope.Filter(), ids)
	if !ok {
		return nil, nil
	}
	shape := readPaperShape
	shape.topK = min(readPaperPassages+len(exclude), shape.candidates)
	shape.perDoc = shape.topK
	r, err := searchAndRerank(ctx, []string{query}, query, t.userID, f, shape, searchOptions{}, false, nil)
	if err != nil {
		return nil, err
	}
	return unread(r.sources, exclude, readPaperPassages), nil
}

// unread keeps up to n of found that exclude does not hold, in order.
func unread(found []Source, exclude map[string]bool, n int) []Source {
	var out []Source
	for _, s := range found {
		if exclude[sourceKey(s)] {
			continue
		}
		out = append(out, s)
		if len(out) == n {
			break
		}
	}
	return out
}

func (t *liveResearchTools) searchExternal(ctx context.Context, query string, yearFrom, yearTo int) (externalFind, error) {
	yearFrom, yearTo = plausibleYear(yearFrom), plausibleYear(yearTo)
	limit := externalSearchHits
	if yearFrom != 0 || yearTo != 0 {
		limit = 25 // some of the hits will fall outside the years
	}
	hits, err := t.oa.SearchWorks(ctx, query, limit)
	if err != nil {
		return externalFind{}, err
	}
	refs := make([]openalex.WorkRef, 0, len(hits))
	for _, h := range hits {
		if inYears(h.PubYear, yearFrom, yearTo) {
			refs = append(refs, h.WorkRef)
		}
	}
	return t.resolve(ctx, refs, query)
}

func (t *liveResearchTools) citations(ctx context.Context, p *researchPaper, direction string) (externalFind, error) {
	doi := p.doi
	if doi == "" && !p.external {
		doc, err := db.GetDocumentHeader(p.docID)
		if err != nil {
			return externalFind{}, fmt.Errorf("paper doi: %w", err)
		}
		if doc.DeletedAt == nil {
			doi = doc.DOI
		}
	}
	if doi == "" {
		return externalFind{}, nil
	}
	var refs []openalex.WorkRef
	var err error
	if direction == "cited_by" {
		refs, err = t.oa.GetCitingWorks(ctx, doi, externalCitationCandidates)
	} else {
		refs, err = t.oa.GetReferencedWorks(ctx, doi, externalCitationCandidates)
	}
	if err != nil && len(refs) == 0 {
		return externalFind{}, err
	}
	return t.resolve(ctx, refs, t.question)
}

// resolve turns found works into what the loop can use: those already in the
// library by their library ids, and the rest, with their abstracts fetched,
// scored against query and kept when relevant. A work counts as in the
// library when it matches a library paper by DOI, arXiv id or title (see
// libraryIndex), checked again on the fuller record the abstract comes with.
func (t *liveResearchTools) resolve(ctx context.Context, refs []openalex.WorkRef, query string) (externalFind, error) {
	library := t.libraryIndex(ctx)
	var find externalFind
	var dois []string
	seen := map[string]bool{}
	held := map[string]bool{}
	inLibrary := func(id string) {
		if !held[id] {
			held[id] = true
			find.inLibrary = append(find.inLibrary, id)
		}
	}
	for _, r := range refs {
		if r.DOI == "" || seen[r.DOI] {
			continue
		}
		seen[r.DOI] = true
		if id, ok := library.match(r.DOI, r.Title, r.Authors, r.PubYear); ok {
			inLibrary(id)
			continue
		}
		if len(dois) < externalAbstractCandidates {
			dois = append(dois, r.DOI)
		}
	}
	if len(dois) == 0 {
		return find, nil
	}
	works, err := t.oa.EnrichByDOIs(ctx, dois)
	if err != nil && len(works) == 0 {
		return find, err
	}
	var candidates []Source
	for _, d := range dois { // keep the search's or the citation list's order
		w := works[d]
		if id, ok := library.match(w.DOI, w.Title, w.Authors, w.PubYear); ok {
			inLibrary(id)
			continue
		}
		if s, ok := externalSource(w); ok {
			candidates = append(candidates, s)
		}
	}
	find.sources = rankExternal(ctx, query, candidates)
	return find, nil
}

// rankExternal keeps the external abstracts that bear on the query. Without a
// working reranker there is no relevance score, so the first few in the
// source's own order stand.
func rankExternal(ctx context.Context, query string, candidates []Source) []Source {
	if len(candidates) == 0 {
		return nil
	}
	if !rerank.Configured() {
		if len(candidates) > externalKeep {
			candidates = candidates[:externalKeep]
		}
		return candidates
	}
	ranked, degraded, err := rerankSources(ctx, query, candidates, externalKeep, 0, nil)
	if err != nil || degraded {
		if len(candidates) > externalKeep {
			candidates = candidates[:externalKeep]
		}
		return candidates
	}
	var out []Source
	for _, s := range ranked {
		if s.Score >= minExternalScore {
			out = append(out, s)
		}
		if len(out) == externalKeep {
			break
		}
	}
	return out
}

// libraryIndex indexes the papers the searched library holds, once per run.
// A failure leaves it empty: every find then counts as external, which at
// worst shows a paper the reader has as one they lack.
func (t *liveResearchTools) libraryIndex(ctx context.Context) *libraryIndex {
	t.libraryOnce.Do(func() {
		keys, err := db.ListLibraryPaperKeysByUserID(t.userID)
		if err != nil {
			logging.Ctx(ctx).Warnf("[research] library index failed: %v", err)
		}
		t.library = newLibraryIndex(keys)
	})
	return t.library
}

func inYears(year string, from, to int) bool {
	if from == 0 && to == 0 {
		return true
	}
	y, err := strconv.Atoi(year)
	if err != nil {
		return false
	}
	return (from == 0 || y >= from) && (to == 0 || y <= to)
}
