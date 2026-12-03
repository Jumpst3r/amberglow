package rag

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Preprints are looked up again weekly: the DBLP index is rebuilt monthly, and
// a paper's acceptance is not urgent news, but a week keeps the suggestion
// within reach of when the reader would want it.
const (
	publishedVersionInterval = 7 * 24 * time.Hour
	publishedVersionBatch    = 200
)

// lookupPublishedVenue reads where a DBLP record was published. Swappable in
// tests, which have no index.
var lookupPublishedVenue = func(rec string) (venue, year string, err error) {
	meta, _, _, err := LookupDblpBibtex(rec)
	if err != nil {
		return "", "", err
	}
	return meta.Venue, meta.PubYear, nil
}

// dblpIndexAvailable reports whether a lookup would be answered. Swappable in
// tests.
var dblpIndexAvailable = func() bool { return DblpIndexInfo().Available }

// CheckPreprintVersions runs one batch of the published-version pass: each
// claimed preprint is looked up in the DBLP index, and the formally published
// version found (if any) is recorded on it for the owner to accept or dismiss.
// Returns how many suggestions it recorded. Without an index there is nothing
// to ask, and nothing is claimed, so the papers are checked once there is one.
func CheckPreprintVersions() int {
	if !dblpIndexAvailable() {
		return 0
	}
	batch, err := db.ClaimPreprintsForVersionCheck(publishedVersionBatch, publishedVersionInterval)
	if err != nil {
		logging.Errorf("[published-version] claim: %v", err)
		return 0
	}
	found := 0
	optedOut := map[string]bool{}
	for _, c := range batch {
		off, seen := optedOut[c.UserID]
		if !seen {
			_, disableDBLP, _, _, _ := db.GetIntegrationPrefs(c.UserID)
			off = disableDBLP
			optedOut[c.UserID] = off
		}
		if off {
			continue
		}
		v := findPublishedVersion(c)
		if err := db.SetPublishedVersion(c.ID, v); err != nil {
			logging.Errorf("[published-version] record for %s: %v", c.ID, err)
			continue
		}
		if v != nil {
			found++
			logging.Infof("[published-version] doc %s: published as %s (%s %s)", c.ID, v.DblpRec, v.Venue, v.Year)
		}
	}
	return found
}

func findPublishedVersion(c db.PreprintCandidate) *db.PublishedVersion {
	rec := FindPublishedVersion(c.Title, c.Authors, c.DblpRec)
	if rec == "" || rec == c.DismissedRec {
		return nil
	}
	venue, year, err := lookupPublishedVenue(rec)
	if err != nil {
		logging.Errorf("[published-version] read %s: %v", rec, err)
		return nil
	}
	return &db.PublishedVersion{DblpRec: rec, Venue: venue, Year: year}
}

// ErrNoPublishedVersion means the document has no published version on record
// to switch to.
var ErrNoPublishedVersion = errors.New("no published version recorded for this paper")

// UpgradeToPublishedVersion switches a preprint's bibliographic record to the
// published version found for it. The cite key is kept, so every \cite that
// names the paper keeps resolving; tags, notes, highlights and the PDF are
// untouched, since it is the same work.
//
// A published record with no DOI (NeurIPS and ICLR records often have none)
// keeps the preprint's DOI, which still identifies the work and is what its
// reference and citation data are keyed on.
func UpgradeToPublishedVersion(ctx context.Context, docID, userID string) error {
	v, err := db.GetPublishedVersion(docID)
	if err != nil {
		return fmt.Errorf("load published version: %w", err)
	}
	if v == nil {
		return ErrNoPublishedVersion
	}
	doc, err := db.GetDocument(docID)
	if err != nil {
		return fmt.Errorf("load document: %w", err)
	}
	oldDOI := strings.ToLower(strings.TrimSpace(doc.DOI))

	if !StoreDblpBibtexMetaKeepingKey(docID, v.DblpRec, doc.RawBibtex) {
		return fmt.Errorf("could not read %s from the DBLP index", v.DblpRec)
	}
	if err := db.SetDocumentDblpRec(docID, v.DblpRec); err != nil {
		return fmt.Errorf("record dblp key: %w", err)
	}
	if err := db.SetPublishedVersion(docID, nil); err != nil {
		logging.Ctx(ctx).Errorf("[published-version] clear suggestion on %s: %v", docID, err)
	}

	updated, err := db.GetDocument(docID)
	if err != nil {
		return nil
	}
	newDOI := strings.ToLower(strings.TrimSpace(updated.DOI))
	switch {
	case newDOI == "" && oldDOI != "":
		if err := db.SetDocumentDOI(docID, oldDOI); err != nil {
			logging.Ctx(ctx).Errorf("[published-version] keep DOI on %s: %v", docID, err)
		}
	case newDOI != "" && newDOI != oldDOI:
		if err := db.ClearCitationCachesForNewDOI(docID); err != nil {
			logging.Ctx(ctx).Errorf("[published-version] clear caches on %s: %v", docID, err)
		}
		refreshAfterUpgrade(docID, userID, newDOI)
	}
	return nil
}

// refreshAfterUpgrade fetches the Crossref record and the reference and
// citation data for the published version's DOI, in the background. Swappable
// in tests.
var refreshAfterUpgrade = func(docID, userID, doi string) {
	go func() {
		defer logging.Recover(context.Background(), "rag.refreshAfterUpgrade")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		disableOC, _, disableCrossref, disableOA, _ := db.GetIntegrationPrefs(userID)
		if !disableCrossref {
			StoreCrossrefRecord(ctx, docID, doi)
		}
		if !disableOC || !disableOA {
			if err := ExtractAndStoreCitations(ctx, docID, userID, doi, !disableOC, !disableOA); err != nil {
				logging.Ctx(ctx).Errorf("[published-version] citations for %s: %v", docID, err)
			}
		}
		flagPossibleDuplicate("published-version", docID, userID)
	}()
}
