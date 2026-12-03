package db

import (
	"time"

	"github.com/lib/pq"
)

// ── Which candidates have an abstract ───────────────────────────────────────
//
// Discovery needs a candidate's abstract for a moment (to embed it once, and
// to show the ranking model the top of a feed) and fetches it from OpenAlex
// each time. The text is the authors' or publishers', so it is never stored
// (migration 000108). What is stored is whether a paper has an abstract and
// when that was asked, so a paper without one is not asked about every pass.

// discoveryAbstractRetry is how long an answer of "no abstract" stands before
// the paper is asked about again. Abstracts are added to OpenAlex records
// late, but not often enough to ask weekly.
const discoveryAbstractRetry = 60 * 24 * time.Hour

// AbstractsToFetch returns the DOIs among dois (lower-cased, deduplicated, in
// the order given) worth asking OpenAlex for an abstract: every one not known
// to lack one. A DOI looked up recently and found to have none is left out
// until discoveryAbstractRetry has passed.
func AbstractsToFetch(dois []string) ([]string, error) {
	keys := lowerDOIs(dois)
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := DB.Query(`
		SELECT doi FROM discovery_abstracts
		WHERE doi = ANY($1) AND NOT has_abstract AND fetched_at > NOW() - make_interval(secs => $2)
	`, pq.Array(keys), discoveryAbstractRetry.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lacking := map[string]bool{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		lacking[d] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if !lacking[k] {
			out = append(out, k)
		}
	}
	return out, nil
}

// RecordAbstractLookups notes, for every DOI in attempted, whether the lookup
// found an abstract (found holds the lower-cased DOIs that had one). No text
// is stored.
func RecordAbstractLookups(found map[string]bool, attempted []string) error {
	keys := lowerDOIs(attempted)
	if len(keys) == 0 {
		return nil
	}
	has := make([]bool, len(keys))
	for i, k := range keys {
		has[i] = found[k]
	}
	_, err := DB.Exec(`
		INSERT INTO discovery_abstracts (doi, has_abstract, fetched_at)
		SELECT d, h, NOW() FROM unnest($1::text[], $2::bool[]) AS t(d, h)
		ON CONFLICT (doi) DO UPDATE SET has_abstract = EXCLUDED.has_abstract, fetched_at = NOW()
	`, pq.Array(keys), pq.Array(has))
	return err
}
