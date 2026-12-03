package db

import "encoding/json"

// Outcomes of reading a document's leading pages for its kind of work (see
// the work_inference column).
const (
	// WorkInferenceOK: the pages said what kind of work it is.
	WorkInferenceOK = "ok"
	// WorkInferenceUnknown: the pages were read but did not say.
	WorkInferenceUnknown = "unknown"
	// WorkInferenceFailed: the model could not be asked (a rate limit, a
	// timeout, a malformed answer). The metadata backfill tries again.
	WorkInferenceFailed = "failed"
	// WorkInferenceNoText: the PDF has no text to read (image-only).
	WorkInferenceNoText = "no_text"
)

// ValidWorkInference reports whether s is one of the outcomes above.
func ValidWorkInference(s string) bool {
	switch s {
	case WorkInferenceOK, WorkInferenceUnknown, WorkInferenceFailed, WorkInferenceNoText:
		return true
	}
	return false
}

// SetDocumentWorkInference records what came of reading a row's leading
// pages, and when.
func SetDocumentWorkInference(id, outcome string) error {
	_, err := DB.Exec(`
		UPDATE documents SET work_inference = $2, work_inferred_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL`, id, outcome)
	return err
}

// FillDocumentWorkFields adds work fields (see WorkFieldKeys) a row does not
// have yet; a value already there, whoever set it, is kept. Unknown keys and
// empty or over-long values are dropped.
func FillDocumentWorkFields(id string, fields map[string]string) error {
	add := map[string]string{}
	for k, v := range fields {
		if v == "" {
			continue
		}
		if norm, bad := NormalizeWorkFields(map[string]string{k: v}); bad == "" {
			add[k] = norm[k]
		}
	}
	if len(add) == 0 {
		return nil
	}
	raw, err := json.Marshal(add)
	if err != nil {
		return err
	}
	_, err = DB.Exec(`
		UPDATE documents SET csl_fields = $2::jsonb || csl_fields, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL`, id, string(raw))
	return err
}
