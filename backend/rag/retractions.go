package rag

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Jumpst3r/amberglow/backend/crossref"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Every paper with a DOI is asked about again weekly. Retractions are rare and
// often come years after publication, so there is no point checking more
// often, but a reader citing a paper should not be months behind the notice.
//
// The batch is sized to get through a large deployment's library inside the
// week (500 an hour is 84,000 a week), while each run stays a minute or two of
// Crossref requests at the polite-pool rate.
const (
	retractionInterval = 7 * 24 * time.Hour
	retractionBatch    = 500
	retractionTimeout  = 20 * time.Second
)

// lookupWorkUpdates asks Crossref for the notices recorded against a DOI.
// Swappable in tests.
var lookupWorkUpdates = func(ctx context.Context, doi string) ([]crossref.Update, error) {
	return crossref.DefaultClient.WorkUpdates(ctx, doi)
}

// retractionPassRunning keeps a slow run from overlapping the next one.
var retractionPassRunning atomic.Bool

// CheckRetractions runs one batch of the retraction pass: each claimed paper's
// DOI is looked up in Crossref, and the most serious notice found (retraction,
// withdrawal, removal, partial retraction or expression of concern) is
// recorded on it. The owner is notified the first time a notice is found, and
// again if it gets more serious. Papers of users who have switched Crossref off
// are claimed (so they are not asked about every hour) but not looked up.
// Returns how many papers newly carry a notice.
func CheckRetractions() int {
	if !retractionPassRunning.CompareAndSwap(false, true) {
		return 0
	}
	defer retractionPassRunning.Store(false)

	batch, err := db.ClaimDocumentsForRetractionCheck(retractionBatch, retractionInterval)
	if err != nil {
		logging.Errorf("[retraction] claim: %v", err)
		return 0
	}
	flagged := 0
	optedOut := map[string]bool{}
	// One answer per DOI per batch: the same paper is often in several
	// libraries.
	answers := map[string]*crossref.Update{}
	failed := map[string]bool{}
	for _, c := range batch {
		off, seen := optedOut[c.UserID]
		if !seen {
			_, _, disableCrossref, _, _ := db.GetIntegrationPrefs(c.UserID)
			off = disableCrossref
			optedOut[c.UserID] = off
		}
		if off {
			continue
		}
		doi := strings.ToLower(strings.TrimSpace(c.DOI))
		if failed[doi] {
			continue
		}
		notice, known := answers[doi]
		if !known {
			ctx, cancel := context.WithTimeout(context.Background(), retractionTimeout)
			updates, err := lookupWorkUpdates(ctx, doi)
			cancel()
			if err != nil {
				// Keep what is on record: a failed lookup says nothing about
				// the paper. It is asked again next week.
				logging.Errorf("[retraction] lookup %s for doc %s: %v", doi, c.ID, err)
				failed[doi] = true
				continue
			}
			notice = crossref.MostSevereUpdate(updates)
			answers[doi] = notice
		}
		if recordRetraction(c, notice) {
			flagged++
		}
	}
	return flagged
}

// recordRetraction stores what the lookup found and tells the owner when it is
// news to them. Reports whether the paper newly carries a notice.
func recordRetraction(c db.RetractionCandidate, notice *crossref.Update) bool {
	var r *db.Retraction
	if notice != nil {
		r = &db.Retraction{Status: notice.Type, NoticeDOI: notice.NoticeDOI, Date: notice.Date, Source: notice.Source}
	}
	if err := db.SetRetraction(c.ID, r); err != nil {
		logging.Errorf("[retraction] record for %s: %v", c.ID, err)
		return false
	}
	if r == nil || r.Status == c.Status {
		return false
	}
	logging.Infof("[retraction] doc %s: %s (notice %s, %s)", c.ID, r.Status, r.NoticeDOI, r.Source)
	if err := db.NotifyUser(c.UserID, db.NotifyPaperRetracted, map[string]any{
		"document_id":   c.ID,
		"document_name": c.Title,
		"status":        r.Status,
		"notice_doi":    r.NoticeDOI,
		"date":          r.Date,
	}); err != nil {
		logging.Errorf("[retraction] notify %s about %s: %v", c.UserID, c.ID, err)
	}
	return true
}
