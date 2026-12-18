package db

import (
	"encoding/json"
	"strings"

	"github.com/lib/pq"
)

// Where a citation fact came from (see the field_sources column).
const (
	// FieldSourcePDF: read off the document's pages by the model. Shown to
	// the owner to check, and replaced by a better source.
	FieldSourcePDF = "pdf"
	// FieldSourceCrossref: from the Crossref record of an identifier the
	// document carries.
	FieldSourceCrossref = "crossref"
	// FieldSourceUser: entered or confirmed by the owner. Never replaced by
	// a machine.
	FieldSourceUser = "user"
	// FieldSourceIndex: from another index's record of the document's DOI
	// (arXiv, OpenAlex, OpenCitations), written over a value read off the
	// pages.
	FieldSourceIndex = "index"
)

// trackedFieldColumns are the document columns whose source is recorded,
// beyond the work fields (WorkFieldKeys).
var trackedFieldColumns = map[string]bool{
	"description": true, "authors": true, "version": true, "publisher": true, "number": true,
	"venue": true, "volume": true, "pages": true, "pub_date": true, "pub_year": true,
	"doi": true, "source_url": true, "access_date": true,
}

// IsTrackedField reports whether a field's source is recorded: a tracked
// column or a work field.
func IsTrackedField(key string) bool {
	if trackedFieldColumns[key] {
		return true
	}
	_, ok := WorkFieldKeys[key]
	return ok
}

// decodeFieldSources reads the stored JSON object, keeping tracked keys with
// string values.
func decodeFieldSources(raw []byte) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	var out map[string]string
	for k, v := range m {
		s, ok := v.(string)
		if !ok || s == "" || !IsTrackedField(k) {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[k] = s
	}
	return out
}

// MarkFieldSources records source as where each of fields came from.
// Untracked keys are ignored.
func MarkFieldSources(id string, fields []string, source string) error {
	set := map[string]string{}
	for _, f := range fields {
		if IsTrackedField(f) {
			set[f] = source
		}
	}
	if len(set) == 0 {
		return nil
	}
	raw, err := json.Marshal(set)
	if err != nil {
		return err
	}
	_, err = DB.Exec(`UPDATE documents SET field_sources = field_sources || $2::jsonb WHERE id = $1 AND deleted_at IS NULL`, id, string(raw))
	return err
}

// FieldValue is the value a document holds for a tracked field: a column by
// its name, or a work field by its key ("" for anything else).
func (d Document) FieldValue(key string) string {
	switch key {
	case "description":
		return d.Description
	case "authors":
		return d.Authors
	case "version":
		return d.Version
	case "publisher":
		return d.Publisher
	case "number":
		return d.Number
	case "venue":
		return d.Venue
	case "volume":
		return d.Volume
	case "pages":
		return d.Pages
	case "pub_date":
		if d.PubDate != "" {
			return d.PubDate
		}
		return d.PubYear
	case "pub_year":
		return d.PubYear
	case "doi":
		return d.DOI
	case "source_url":
		return d.SourceURL
	case "access_date":
		return d.AccessDate
	}
	return d.WorkFields[key]
}

// MachineMayWrite reports whether a machine source may write a field: it is
// empty, or its value was itself read off the pages. An owner's value, and
// one an import brought, stay.
func (d Document) MachineMayWrite(key string) bool {
	if strings.TrimSpace(d.FieldValue(key)) == "" {
		return d.FieldSources[key] != FieldSourceUser
	}
	return d.FieldSources[key] == FieldSourcePDF
}

// clearableRecordColumns are the columns ClearDocumentRecordFields may empty:
// the bibliographic facts an upstream record of a DOI fills in.
var clearableRecordColumns = map[string]bool{
	"venue": true, "venue_type": true, "pub_year": true, "pub_date": true,
	"volume": true, "number": true, "pages": true, "publisher": true,
}

// ClearDocumentRecordFields empties the given bibliographic columns and drops
// their recorded sources, for facts that came from a record the document no
// longer claims (see rag.ForgetOldDOI). Unknown columns are ignored.
func ClearDocumentRecordFields(id string, cols []string) error {
	var sets []string
	var keys []string
	for _, c := range cols {
		if !clearableRecordColumns[c] {
			continue
		}
		sets = append(sets, c+" = ''")
		keys = append(keys, c)
	}
	if len(sets) == 0 {
		return nil
	}
	_, err := DB.Exec(`UPDATE documents SET `+strings.Join(sets, ", ")+`,
		field_sources = field_sources - $2::text[], updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL`, id, pq.Array(keys))
	return err
}
