package rag

import (
	"context"
	"strconv"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// inferredValues are the facts a job wrote from a read of the PDF's pages,
// keyed as db.FieldSources: the type's facts when the read typed it, and the
// title, authors and version when the worker read those too.
func inferredValues(meta Metadata) map[string]string {
	out := map[string]string{}
	if meta.titleFromPages {
		out["description"] = meta.Description
		out["authors"] = meta.Authors
		out["version"] = meta.Version
	}
	if meta.WorkInference == db.WorkInferenceOK && meta.ItemType != "" {
		out["publisher"] = meta.Publisher
		out["number"] = meta.Number
		if d := bibgen.ParseDate(meta.PubDate); d.Year > 0 {
			out["pub_date"] = d.ISO()
			// The year is written from the same date (storeWorkFields), so it
			// is as much a guess, and a record of the paper replaces it.
			out["pub_year"] = strconv.Itoa(d.Year)
		}
		work, cols := splitWorkExtra(meta)
		for k, v := range work {
			out[k] = v
		}
		for k, v := range cols {
			out[k] = v
		}
	}
	for k, v := range out {
		if strings.TrimSpace(v) == "" {
			delete(out, k)
		}
	}
	return out
}

// markInferredSources records as read off the pages each fact the row now
// holds with the value the job wrote, and that has no source yet: what the
// owner sees flagged to check. A value the row already had from elsewhere is
// left unmarked.
func markInferredSources(ctx context.Context, jobID string, meta Metadata) {
	vals := inferredValues(meta)
	if len(vals) == 0 {
		return
	}
	doc, err := db.GetDocument(meta.DocID)
	if err != nil || doc == nil {
		return
	}
	var keys []string
	for k, v := range vals {
		if doc.FieldSources[k] == "" && strings.TrimSpace(doc.FieldValue(k)) == strings.TrimSpace(v) {
			keys = append(keys, k)
		}
	}
	if err := db.MarkFieldSources(meta.DocID, keys, db.FieldSourcePDF); err != nil {
		logging.Ctx(ctx).Errorf("[job %s] record sources on %s: %v", jobID, meta.DocID, err)
	}
}
