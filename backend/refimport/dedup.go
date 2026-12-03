package refimport

import (
	"github.com/Jumpst3r/amberglow/backend/dedup"
)

// FindDuplicates returns every existing document that plausibly matches the
// incoming entry. It is a thin adapter over the shared dedup engine, which
// every ingestion path uses so the same paper is recognised however it
// arrives.
//
// contentHash may be empty when no PDF was attached; the hash signal is then
// simply skipped.
func FindDuplicates(e RefEntry, contentHash, userID string) ([]DuplicateMatch, error) {
	matches, err := dedup.Find(dedup.Candidate{
		DOI:         e.DOI,
		Title:       e.Title,
		Authors:     e.Authors,
		ContentHash: contentHash,
	}, userID)
	if err != nil {
		return nil, err
	}
	out := make([]DuplicateMatch, 0, len(matches))
	for _, m := range matches {
		out = append(out, DuplicateMatch(m))
	}
	return out, nil
}
