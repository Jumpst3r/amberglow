package rag

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
)

// licenseSweepBatch is how many documents one sweep looks up. Most lookups go
// to arXiv, which is asked at most once every three seconds and shares that
// pace with PDF downloads, so a batch takes up to about half a minute.
const licenseSweepBatch = 10

// licenseSweepMinAge leaves a freshly ingested paper to its enrichment for a
// while: its DOI may still be on the way, and a DOI change would only make
// the sweep look it up again.
const licenseSweepMinAge = 2 * time.Minute

var (
	licenseSweepMu sync.Mutex
	// licenseRetryAt holds back documents whose lookup just failed, so a
	// source that keeps failing for one paper does not pin every sweep on it.
	// Per process; guarded by licenseSweepMu.
	licenseRetryAt = map[string]time.Time{}
)

const licenseRetryDelay = time.Hour

// sweepDocumentLicenses records the licence of the open-access copy of
// documents not yet checked: new papers, papers whose DOI or source URL
// changed, and every paper that predates licence tracking. The licence is
// what a public conversation link is checked against. Runs in the background
// and never overlaps itself. Returns how many documents it recorded.
func sweepDocumentLicenses() int {
	if !licenseSweepMu.TryLock() {
		return 0
	}
	defer licenseSweepMu.Unlock()

	// Over-fetch so documents being held back do not leave the batch empty.
	targets, err := db.DocumentsNeedingLicense(licenseSweepBatch*5, int(licenseSweepMinAge.Seconds()))
	if err != nil {
		logging.Errorf("[maintenance] licence sweep: list documents: %v", err)
		return 0
	}
	now := time.Now()
	for id, at := range licenseRetryAt {
		if now.After(at) {
			delete(licenseRetryAt, id)
		}
	}
	recorded, tried := 0, 0
	for _, t := range targets {
		if tried >= licenseSweepBatch {
			break
		}
		if _, held := licenseRetryAt[t.DocID]; held {
			continue
		}
		tried++
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		lic, err := oafetch.WorkLicense(ctx, t.DOI, "", t.SourceURL)
		cancel()
		if err != nil {
			// Not an answer: leave the row unchecked so a later sweep asks again.
			licenseRetryAt[t.DocID] = time.Now().Add(licenseRetryDelay)
			if !errors.Is(err, oafetch.ErrLicenseLookup) && !errors.Is(err, oafetch.ErrBusy) {
				logging.Warnf("[maintenance] licence sweep: doc %s: %v", t.DocID, err)
			}
			continue
		}
		if err := db.SetDocumentLicense(t.DocID, lic.ID, lic.URL, lic.Source); err != nil {
			logging.Errorf("[maintenance] licence sweep: record licence for doc %s: %v", t.DocID, err)
			continue
		}
		recorded++
	}
	return recorded
}
