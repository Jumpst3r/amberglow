package db

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
)

// WorkFieldKeys are the citation facts kept in documents.csl_fields, keyed by
// their CSL variable name, each with the most it may hold. Nothing else is
// stored there.
var WorkFieldKeys = map[string]int{
	"ISBN":             40,
	"edition":          60,
	"publisher-place":  200,
	"collection-title": 300, // series
	"genre":            100, // a report's or thesis's type ("Technical report", "PhD thesis")
	"event-title":      300, // the conference or meeting a talk was given at
	"event-place":      200,
	"medium":           100,
}

// decodeWorkFields reads the stored JSON object, keeping only known keys with
// string values.
func decodeWorkFields(raw []byte) map[string]string {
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
		if _, known := WorkFieldKeys[k]; !known || !ok || strings.TrimSpace(s) == "" {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[k] = s
	}
	return out
}

// NormalizeWorkFields checks a patch of work fields: every key must be one
// of WorkFieldKeys, and every value fit its length. Values are trimmed; an
// empty one clears the field. Returns the offending key on failure.
func NormalizeWorkFields(in map[string]string) (map[string]string, string) {
	out := make(map[string]string, len(in))
	for k, v := range in {
		max, ok := WorkFieldKeys[k]
		if !ok {
			return nil, k
		}
		v = strings.TrimSpace(v)
		if utf8.RuneCountInString(v) > max {
			return nil, k
		}
		out[k] = v
	}
	return out, ""
}

// UpdateDocumentWorkFields merges a patch into a document's work fields: a
// non-empty value sets its key, an empty one removes it. The patch must come
// from NormalizeWorkFields.
func UpdateDocumentWorkFields(id string, patch map[string]string) error {
	if len(patch) == 0 {
		return nil
	}
	set := map[string]string{}
	var drop []string
	for k, v := range patch {
		if v == "" {
			drop = append(drop, k)
		} else {
			set[k] = v
		}
	}
	setJSON, err := json.Marshal(set)
	if err != nil {
		return err
	}
	if drop == nil {
		drop = []string{}
	}
	_, err = DB.Exec(`
		UPDATE documents
		SET csl_fields = (csl_fields - $3::text[]) || $2::jsonb, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL`, id, string(setJSON), pq.Array(drop))
	return err
}
