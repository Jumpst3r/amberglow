package rag

import (
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// finishAttach completes an ingest into an existing PDF-less document, once
// the row has been updated with the file. It is the tail of a normal ingest
// minus everything that describes a *new* paper: the row's collection
// memberships, read-later flag and shared-collection activity already exist,
// and an abstract or metadata someone curated is not overwritten by what the
// PDF happens to say.
func finishAttach(job *jobs.Job, docItems []DocItem, meta Metadata, pdfPath string) error {
	setStage(job, StageSaving)
	logging.Infof("[job %s] attached PDF to existing document %s (blob=%v)", job.ID(), meta.DocID, meta.BlobName != "")

	if err := GenerateAndStoreThumbnail(meta.DocID, pdfPath); err != nil {
		logging.Errorf("[job %s] thumbnail for %s skipped: %v", job.ID(), meta.DocID, err)
	}
	queueFigures(meta.DocID, meta.BlobName)

	// The points were written with the primary collection only; a paper
	// filed in several collections needs every one of them on its chunks, or
	// a chat scoped to a secondary collection cannot see it.
	if doc, err := db.GetDocument(meta.DocID); err == nil && doc != nil {
		colID, cerr := db.DocumentPrimaryCollectionID(meta.DocID)
		if cerr != nil {
			logging.Errorf("[job %s] attach: read collection of %s: %v", job.ID(), meta.DocID, cerr)
		} else if err := db.EnqueueCollectionPayloadUpdate(meta.DocID, doc.Collection, colID); err != nil {
			logging.Errorf("[job %s] attach: queue collection payload for %s: %v", job.ID(), meta.DocID, err)
		}
		if meta.IsResearchPaper && doc.Abstract == "" {
			if abstract := ExtractAbstract(docItems); abstract != "" {
				if err := db.SetDocumentAbstract(meta.DocID, abstract); err != nil {
					logging.Errorf("[job %s] store abstract failed: %v", job.ID(), err)
				}
			}
		}
	}

	if err := db.EnqueueEnrichment(job.ID(), meta.DocID, meta.UserID, meta.IsResearchPaper, meta.Page1FurnitureText); err != nil {
		logging.Errorf("[job %s] enqueue enrichment failed: %v", job.ID(), err)
	}
	return nil
}
