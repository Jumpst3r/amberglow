package db

import (
	"github.com/lib/pq"
)

// PaperNotices is what the citation panes warn about when a paper is cited:
// an editorial notice against it (retraction, withdrawal, expression of
// concern), or a published version of a preprint. Both are found by the
// background passes (retractions.go, published_versions.go); the panes only
// read them. Bibliographic facts about the work, like the rest of what an
// add-in key may read, nothing about the owner's notes or highlights.
type PaperNotices struct {
	Retraction       *Retraction       `json:"retraction,omitempty"`
	PublishedVersion *PublishedVersion `json:"published_version,omitempty"`
}

// noticeColumns are the columns scanNotices reads, in its order. A notice
// recorded for a DOI the paper no longer carries is not shown (see
// retractionCurrent).
const noticeColumns = `CASE WHEN ` + retractionCurrent + ` THEN retraction_status ELSE '' END,
	retraction_notice_doi, retraction_date, retraction_source,
	published_version_rec, published_version_venue, published_version_year`

// noticeFields receives noticeColumns.
type noticeFields struct {
	status, noticeDOI, date, source string
	rec, venue, year                string
}

func (f *noticeFields) dest() []any {
	return []any{&f.status, &f.noticeDOI, &f.date, &f.source, &f.rec, &f.venue, &f.year}
}

func (f *noticeFields) notices() PaperNotices {
	var n PaperNotices
	if f.status != "" {
		n.Retraction = &Retraction{Status: f.status, NoticeDOI: f.noticeDOI, Date: f.date, Source: f.source}
	}
	if f.rec != "" {
		n.PublishedVersion = &PublishedVersion{DblpRec: f.rec, Venue: f.venue, Year: f.year}
	}
	return n
}

// CitationNotices returns the notices on each of the given documents that
// has any, by id. The caller has checked the reader may see each document,
// and passes the ids of documents it loaded, so each is a valid UUID.
func CitationNotices(ids []string) (map[string]PaperNotices, error) {
	out := map[string]PaperNotices{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := DB.Query(`
		SELECT id, `+noticeColumns+`
		FROM documents
		WHERE id = ANY($1::uuid[]) AND deleted_at IS NULL`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var f noticeFields
		if err := rows.Scan(append([]any{&id}, f.dest()...)...); err != nil {
			return nil, err
		}
		if n := f.notices(); n.Retraction != nil || n.PublishedVersion != nil {
			out[id] = n
		}
	}
	return out, rows.Err()
}
