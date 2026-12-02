package admin

import (
	"context"
	"fmt"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// typeCounters records what the type stage did. FromRecords counts rows typed
// from what they already held (a BibTeX entry, a CSL record, a venue type),
// Classified the PDFs typed from their first page.
type typeCounters struct {
	Total       int `json:"total"`
	Processed   int `json:"processed"`
	FromRecords int `json:"from_records"`
	Classified  int `json:"classified"`
	Skipped     int `json:"skipped"` // nothing to go on, or the read found nothing
	Errors      int `json:"errors"`
}

// maxClassifiedPerRun bounds the first-page reads one run makes: each costs a
// PDF download and a model call, and a large library is typed over a few runs
// rather than in one burst.
const maxClassifiedPerRun = 300

// runBackfillTypes gives an item type to every row that has none: from its
// own records where they say, else, for a stored PDF that is not a research
// paper or whose read at ingest failed, from its leading pages as an upload
// is now typed, with its issuer, number, date, genre and ISBN. A research
// paper the records cannot type is left alone: it is shown and cited as a
// paper either way. A PDF whose pages name no type is typed "document" (or,
// for one taken for a paper, recorded as read), so it is not read again next
// run.
func runBackfillTypes() {
	runID := metadataRunID()
	classified := 0
	after := ""
	for {
		if metadataJob.cancelled() {
			return
		}
		docs, err := db.UntypedDocuments(after, 500)
		if err != nil {
			logging.Errorf("backfill-metadata: list untyped documents: %v", err)
			bumpTypes(func(c *typeCounters) { c.Errors++ })
			return
		}
		if len(docs) == 0 {
			return
		}
		after = docs[len(docs)-1].ID
		bumpTypes(func(c *typeCounters) { c.Total += len(docs) })
		for _, d := range docs {
			if metadataJob.cancelled() {
				return
			}
			outcome := typeOne(d, runID, &classified)
			bumpTypes(func(c *typeCounters) {
				c.Processed++
				switch outcome {
				case typedFromRecords:
					c.FromRecords++
				case typedClassified:
					c.Classified++
				case typeError:
					c.Errors++
				default:
					c.Skipped++
				}
			})
		}
	}
}

type typeOutcome int

const (
	typeSkipped typeOutcome = iota
	typedFromRecords
	typedClassified
	typeError
)

// classifyStoredPDF is rag.ClassifyStoredPDF; tests replace it.
var classifyStoredPDF = rag.ClassifyStoredPDF

func typeOne(d db.Document, runID string, classified *int) typeOutcome {
	if t := bibgen.ItemTypeFromRecords(d); t != "" {
		if err := db.SetDocumentItemType(d.ID, t); err != nil {
			logging.Errorf("backfill-metadata: type %s: %v", d.ID, err)
			return typeError
		}
		return typedFromRecords
	}
	// A PDF whose read at ingest failed is read again, paper or not.
	retry := d.WorkInference == db.WorkInferenceFailed
	if (d.IsResearchPaper && !retry) || d.PDFBlobName == "" || *classified >= maxClassifiedPerRun {
		return typeSkipped
	}
	*classified++
	ctx := aiusage.WithAttribution(context.Background(), d.UserID, "maintenance_classify", runID)
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	meta, err := classifyStoredPDF(ctx, d.PDFBlobName)
	if err != nil {
		logging.Warnf("backfill-metadata: classify %s: %v", d.ID, err)
		return typeError
	}
	outcome := db.WorkInferenceOK
	t := meta.ItemType
	switch {
	case d.IsResearchPaper:
		// Enriched as a paper when its read failed. A paper type is what it
		// was taken for. Anything else is believed only when the indexes
		// found nothing for it: a DBLP record or DOI says it is a paper.
		switch {
		case t == "":
			return recordUnread(d.ID, db.WorkInferenceUnknown)
		case !db.IsPaperItemType(t) && (d.DblpRec != "" || d.DOI != ""):
			return recordUnread(d.ID, db.WorkInferenceUnknown)
		case !db.IsPaperItemType(t) && t != "report":
			if err := db.SetDocumentIsResearchPaper(d.ID, false); err != nil {
				logging.Errorf("backfill-metadata: unmark paper %s: %v", d.ID, err)
				return typeError
			}
		}
	case t == "":
		t = "document"
		outcome = db.WorkInferenceUnknown
	case db.IsPaperItemType(t):
		// Enrichment never looked this up as a paper; showing it as one now
		// would promise a DOI and citations nobody fetched. Left for the
		// owner to set.
		t = "document"
	}
	pubDate, pubYear := "", ""
	if pd := bibgen.ParseDate(meta.Date); pd.Year > 0 {
		pubDate, pubYear = pd.ISO(), fmt.Sprint(pd.Year)
	}
	if err := db.FillDocumentWork(d.ID, t, meta.Publisher, meta.Number, pubDate, pubYear); err != nil {
		logging.Errorf("backfill-metadata: store type of %s: %v", d.ID, err)
		return typeError
	}
	rag.FillInferredFacts(ctx, d.ID, t, meta)
	if err := db.SetDocumentWorkInference(d.ID, outcome); err != nil {
		logging.Errorf("backfill-metadata: record read of %s: %v", d.ID, err)
	}
	return typedClassified
}

// recordUnread records that a row's pages were read but left it untyped, so
// it is not read again next run.
func recordUnread(id, outcome string) typeOutcome {
	if err := db.SetDocumentWorkInference(id, outcome); err != nil {
		logging.Errorf("backfill-metadata: record read of %s: %v", id, err)
		return typeError
	}
	return typeSkipped
}

func bumpTypes(f func(*typeCounters)) {
	backfillMetadataState.Lock()
	f(&backfillMetadataState.types)
	backfillMetadataState.Unlock()
}
