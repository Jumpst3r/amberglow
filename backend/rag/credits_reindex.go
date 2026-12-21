package rag

import (
	"context"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

// Documents added while their owner's AI credits could not cover embedding
// them are stored, readable and citable, but left out of search and chat
// (db.EmbeddingSkippedAICredits): a library should not refuse a paper because
// the month's answers are spent. They are indexed once the credits can cover
// it: a sweep in the API process (the worker may be stopped while its queue is
// empty) queues them as re-embed jobs, and the reader can ask for one at once.

// creditsReindexInterval is how often the sweep looks for documents to index.
// Allowances renew on the 1st, so a document waits this long at most after
// that, or after an administrator raises an allowance.
const creditsReindexInterval = 30 * time.Minute

// creditsReindexBatch bounds what one sweep queues per account, and
// creditsReindexOwners how many accounts it looks at.
const (
	creditsReindexBatch  = 20
	creditsReindexOwners = 200
)

// EmbeddingsFit reports whether the account userID can be charged for
// embedding about textBytes of text now. A call that is not limited and an
// unpriced model fit; an allowance that cannot be read does not. The hold
// before each batch still has the last word.
func EmbeddingsFit(ctx context.Context, userID string, textBytes int) bool {
	cfg, err := aiprovider.Load()
	if err != nil || cfg == nil {
		return true
	}
	cost, ok := aiusage.WorstCost(cfg.EmbeddingModel, aiusage.PricedUsage{InputTokens: aiusage.EstimateTokens(textBytes)})
	if !ok {
		return true
	}
	// A failed read does not fit: the document is stored to index later,
	// and the credits sweep picks it up once the allowance can be read.
	fits, _, _ := aiusage.Fits(ctx, userID, cost)
	return fits
}

// StartCreditsReindexScheduler runs the sweep every creditsReindexInterval
// until stop is closed.
func StartCreditsReindexScheduler(stop <-chan struct{}) {
	logging.GoForever("rag.creditsReindexSweep", func() {
		t := time.NewTicker(creditsReindexInterval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				SweepCreditsReindex(context.Background())
			}
		}
	})
}

// SweepCreditsReindex queues the documents waiting for AI credits of every
// account that can now afford to index them, and returns how many it queued.
func SweepCreditsReindex(ctx context.Context) int {
	owners, err := db.CreditsReindexOwners(creditsReindexOwners)
	if err != nil {
		logging.Ctx(ctx).Errorf("[reindex] listing documents waiting for AI credits: %v", err)
		return 0
	}
	queued := 0
	for _, userID := range owners {
		n, err := QueueCreditsReindex(ctx, userID, "")
		if err != nil {
			logging.Ctx(ctx).Errorf("[reindex] queueing for %s: %v", logsafe.User(userID), err)
			continue
		}
		queued += n
	}
	if queued > 0 {
		logging.Ctx(ctx).Infof("[reindex] queued %d document(s) held back for AI credits", queued)
	}
	return queued
}

// ErrReindexNeedsCredits is returned when a reader asks for a document to be
// indexed and their AI credits still cannot cover it.
var ErrReindexNeedsCredits = aiusage.ErrAICreditsExhausted

// QueueCreditsReindex queues re-embed jobs for userID's documents waiting for
// AI credits (docID alone when set), if the account can afford a small model
// call now, and returns how many it queued. A job that finds the credits
// short again leaves its document waiting, as it was.
func QueueCreditsReindex(ctx context.Context, userID, docID string) (int, error) {
	fits, _, err := aiusage.Fits(ctx, userID, aiusage.LightReserveMicros())
	if err != nil {
		return 0, err
	}
	if !fits {
		if docID != "" {
			return 0, ErrReindexNeedsCredits
		}
		return 0, nil
	}
	targets, err := db.ClaimCreditsReindexTargets(userID, docID, creditsReindexBatch)
	if err != nil {
		return 0, err
	}
	queued := 0
	for _, t := range targets {
		collectionID := ""
		if t.CollectionID != nil {
			collectionID = *t.CollectionID
		}
		meta := Metadata{
			DocID:           t.ID,
			FileName:        t.FileName,
			Description:     t.Description,
			Authors:         t.Authors,
			Version:         t.Version,
			UserName:        t.UserName,
			UserID:          t.UserID,
			PageCount:       t.PageCount,
			IsResearchPaper: t.IsResearchPaper,
			Collection:      t.Collection,
			CollectionID:    collectionID,
			ContentHash:     t.ContentHash,
			BlobName:        t.PDFBlobName,
			Reembed:         true,
		}
		if _, err := SubmitJob("", meta); err != nil {
			logging.Ctx(ctx).Errorf("[reindex] submitting %s: %v", t.ID, err)
			continue
		}
		queued++
	}
	return queued, nil
}
