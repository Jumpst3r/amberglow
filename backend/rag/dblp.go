package rag

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag/dblpidx"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// DblpResult represents a single publication from the local DBLP index.
type DblpResult struct {
	Key     string
	Title   string
	Authors []string
	Year    string
	Type    string // e.g. "Conference and Workshop Papers", "Journal Articles", "Informal and Other Publications"
}

// dblpSearchLimit is how many candidates a title search returns for the match
// filter below to choose between. The dblp.org API capped this at 5; a local
// index has no reason to be that stingy, and more candidates mean a paper whose
// title it shares with several records is still found.
const dblpSearchLimit = 20

// dblpReloadInterval is how often a replica re-reads the index manifest, so a
// monthly rebuild reaches a running process without a restart.
const dblpReloadInterval = 5 * time.Minute

// dblpStore holds the local index. It is nil when DBLP_INDEX_DIR is unset, in
// which case every lookup reports the index as unavailable and enrichment skips
// DBLP — this app has no online DBLP path to fall back to.
var dblpStore *dblpidx.Store

// InitDblpIndex points DBLP lookups at the index directory named by
// DBLP_INDEX_DIR and keeps it refreshed. It is called once per process from
// Init; a missing directory is logged, not fatal, because everything else the
// process does works without it.
func InitDblpIndex() {
	dir := os.Getenv("DBLP_INDEX_DIR")
	if dir == "" {
		logging.Infof("[dblp] DBLP_INDEX_DIR is unset; DBLP enrichment is disabled")
		return
	}
	store := dblpidx.NewStore(dir)
	store.Watch(context.Background(), dblpReloadInterval)
	dblpStore = store
}

// dblpIndex returns the live index, or an error when none is loaded.
func dblpIndex() (*dblpidx.Index, error) {
	if dblpStore == nil {
		return nil, dblpidx.ErrUnavailable
	}
	return dblpStore.Get()
}

// DblpSearchInfo holds details about a DBLP index lookup for logging.
type DblpSearchInfo struct {
	// Query is the title the index was searched for, and Version the build of
	// the index that answered. Together they are what a log line needs to
	// explain a match: the same query against next month's index can differ.
	Query   string
	Version string
	Results []DblpResult
}

// SearchDblpDetailed is like SearchDblp but also returns which index answered.
func SearchDblpDetailed(query string) (*DblpSearchInfo, error) {
	info := &DblpSearchInfo{Query: query}

	ix, err := dblpIndex()
	if err != nil {
		return info, err
	}
	info.Version = ix.Version()

	records, err := ix.Search(query, dblpSearchLimit)
	if err != nil {
		return info, fmt.Errorf("dblp index search: %w", err)
	}
	for _, r := range records {
		authors := make([]string, len(r.Authors))
		for i, a := range r.Authors {
			authors[i] = dblpidx.Undisambiguate(a)
		}
		info.Results = append(info.Results, DblpResult{
			Key:     r.Key,
			Title:   r.Title,
			Authors: authors,
			Year:    r.Year,
			Type:    r.Type,
		})
	}
	return info, nil
}

// stripAccents removes diacritical marks from a string.
func stripAccents(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	result, _, _ := transform.String(t, s)
	return result
}

// extractSurnames extracts the last word from each author name in a comma/and-separated list.
func extractSurnames(authors string) []string {
	// "Rosinol et al." names one author; "al" is not a surname, and taking it
	// for one fails every author-overlap check the list is put through.
	authors, _ = bibgen.StripEtAl(authors)
	authors = stripAccents(strings.ToLower(authors))
	// Split by comma, semicolon, "and"
	authors = strings.ReplaceAll(authors, " and ", ",")
	authors = strings.ReplaceAll(authors, ";", ",")
	parts := strings.Split(authors, ",")

	var surnames []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		words := strings.Fields(p)
		if len(words) > 0 {
			// Take last word as surname
			surname := words[len(words)-1]
			// Strip trailing punctuation
			surname = strings.TrimRight(surname, ".,;:")
			if surname != "" {
				surnames = append(surnames, surname)
			}
		}
	}
	return surnames
}

// authorsOverlap checks if there is sufficient overlap between two author lists.
// Returns true if ≥50% of the shorter list's surnames appear in the longer list.
func authorsOverlap(authorsA string, authorsB []string) bool {
	surnamesA := extractSurnames(authorsA)
	surnamesB := make([]string, len(authorsB))
	for i, a := range authorsB {
		parts := extractSurnames(a)
		if len(parts) > 0 {
			surnamesB[i] = parts[len(parts)-1]
		}
	}

	if len(surnamesA) == 0 || len(surnamesB) == 0 {
		return true // If we can't compare authors, don't reject
	}

	shorter, longer := surnamesA, surnamesB
	if len(shorter) > len(longer) {
		shorter, longer = longer, shorter
	}

	longerSet := make(map[string]bool)
	for _, s := range longer {
		longerSet[stripAccents(strings.ToLower(s))] = true
	}

	matches := 0
	for _, s := range shorter {
		if longerSet[stripAccents(strings.ToLower(s))] {
			matches++
		}
	}

	return float64(matches)/float64(len(shorter)) >= 0.5
}

// isDblpFormalPublication returns true for conference/journal publications (not preprints).
func isDblpFormalPublication(pubType string) bool {
	t := strings.ToLower(pubType)
	return strings.Contains(t, "conference") ||
		strings.Contains(t, "workshop") ||
		strings.Contains(t, "journal")
}

// isDblpCodeArtifact returns true for "Code and Software Artifacts" entries, which
// should be excluded from paper matching.
func isDblpCodeArtifact(pubType string) bool {
	t := strings.ToLower(pubType)
	return strings.Contains(t, "code") || strings.Contains(t, "artifact")
}

// DblpMatchResult holds the result of a dblp match attempt with debug info.
type DblpMatchResult struct {
	Key        string // matched dblp key, or ""
	Query      string // the title the index was searched for
	Version    string // build of the index that answered
	NumResults int
}

// BestDblpMatch searches the local DBLP index by title and verifies author
// overlap. Returns the dblp key (e.g. "conf/kdd/SifferFTL17") or "" if no match.
func BestDblpMatch(title string, authors string) string {
	r := BestDblpMatchDetailed(title, authors)
	return r.Key
}

// BestDblpMatchDetailed is like BestDblpMatch but returns lookup details for logging.
func BestDblpMatchDetailed(title string, authors string) DblpMatchResult {
	candidates, result := dblpCandidates(title, authors)
	if len(candidates) == 0 {
		return result
	}

	// Selection rules:
	// 1. Prefer formal publications (conference/journal) over preprints
	// 2. Among same category, pick most recent
	var best *DblpResult
	for i := range candidates {
		c := &candidates[i]
		if best == nil {
			best = c
			continue
		}
		bestFormal := isDblpFormalPublication(best.Type)
		cFormal := isDblpFormalPublication(c.Type)
		if cFormal && !bestFormal {
			best = c
		} else if cFormal == bestFormal && c.Year > best.Year {
			best = c
		}
	}

	if best != nil {
		result.Key = best.Key
	}
	return result
}

// dblpCandidates searches the index for a title and keeps the records that are
// plausibly the same paper: a close title and at least one shared author.
func dblpCandidates(title string, authors string) ([]DblpResult, DblpMatchResult) {
	if title == "" {
		return nil, DblpMatchResult{}
	}

	info, err := searchDblp(title)
	if err != nil || info == nil {
		logging.Errorf("[dblp] search error for %q: %v", title, err)
		version := ""
		if info != nil {
			version = info.Version
		}
		return nil, DblpMatchResult{Query: title, Version: version}
	}

	result := DblpMatchResult{
		Query:      info.Query,
		Version:    info.Version,
		NumResults: len(info.Results),
	}

	logging.Infof("[dblp] %d result(s) for %q", len(info.Results), title)

	// Filter by title similarity and author overlap
	normQuery := NormalizeTitle(title)
	var candidates []DblpResult
	for _, r := range info.Results {
		if isDblpCodeArtifact(r.Type) {
			logging.Infof("[dblp]   skip %q: code/artifact entry (type=%q)", r.Title, r.Type)
			continue
		}
		normResult := NormalizeTitle(r.Title)
		ratio := longestCommonSubstringRatio(normQuery, normResult)
		overlap := authorsOverlap(authors, r.Authors)
		if ratio >= 0.7 && overlap {
			candidates = append(candidates, r)
		} else {
			logging.Infof("[dblp]   skip %q: lcs=%.2f authors_overlap=%v", r.Title, ratio, overlap)
		}
	}

	if len(candidates) == 0 && len(info.Results) > 0 {
		logging.Infof("[dblp] no candidate matched for %q (authors: %q)", title, authors)
	}
	return candidates, result
}

// searchDblp is SearchDblpDetailed, swappable in tests.
var searchDblp = func(query string) (*DblpSearchInfo, error) { return SearchDblpDetailed(query) }

// FindPublishedVersion looks for the formally published version (conference,
// workshop or journal) of a paper recorded as a preprint. It returns the most
// recent such record that is not the paper's current one, or "" when DBLP
// knows only the preprint.
func FindPublishedVersion(title, authors, currentRec string) string {
	candidates, _ := dblpCandidates(title, authors)
	best := ""
	bestYear := ""
	for _, c := range candidates {
		if c.Key == currentRec || strings.HasPrefix(c.Key, "journals/corr/") || !isDblpFormalPublication(c.Type) {
			continue
		}
		if best == "" || c.Year > bestYear {
			best, bestYear = c.Key, c.Year
		}
	}
	return best
}

// CrossCheckDocument searches the local DBLP index for the uploaded document
// itself. Returns the dblp key or "".
func CrossCheckDocument(title string, authors string) string {
	return BestDblpMatch(title, authors)
}

// DblpIndexStatus describes the local index a lookup would be answered by.
// Available is false when DBLP_INDEX_DIR is unset or no build has been
// published yet — in which case a backfill pass would find nothing and is
// better refused up front than run to completion with every paper unmatched.
type DblpIndexStatus struct {
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Records   int64  `json:"records,omitempty"`
}

// DblpIndexInfo reports the live index's build version and size.
func DblpIndexInfo() DblpIndexStatus {
	ix, err := dblpIndex()
	if err != nil {
		return DblpIndexStatus{}
	}
	return DblpIndexStatus{Available: true, Version: ix.Version(), Records: ix.Records()}
}
