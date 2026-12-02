package rag

import (
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

const (
	// reaperTickInterval is how often expired trash is looked for. The window is
	// measured in days, so an hour of slack either side of it costs nothing and
	// keeps the query off the database.
	reaperTickInterval = time.Hour
	// reaperBatchSize bounds one tick's work, so a library emptied all at once
	// is purged over several ticks rather than in a single long transaction.
	reaperBatchSize = 200
)

// StartTrashReaper begins purging documents whose retention window has closed.
//
// It is the one place a trashed paper is actually destroyed without a person
// asking for it, and it does the same two things the old delete path did
// inline: the row goes, and the document's Qdrant chunks and PDF blob are
// enqueued for the cleanup worker that has always reaped them.
//
// Safe to run on every worker replica: PurgeDocument deletes by primary key, so
// a row two replicas both pick up is purged once and reported as missing by the
// second, which is not an error worth raising.
func StartTrashReaper() {
	logging.GoForever("rag.StartTrashReaper", func() {
		ticker := time.NewTicker(reaperTickInterval)
		defer ticker.Stop()
		// Run one pass at start-up too: a deployment that was down over the end
		// of a retention window should not wait another hour to catch up.
		reapExpiredTrash()
		for range ticker.C {
			reapExpiredTrash()
		}
	})
	logging.Infof("[trash-reaper] started — retention %s", db.TrashRetention())
}

func reapExpiredTrash() {
	retention := db.TrashRetention()
	docs, err := db.ListExpiredTrash(retention, reaperBatchSize)
	if err != nil {
		logging.Errorf("[trash-reaper] listing expired trash: %v", err)
		return
	}
	if len(docs) == 0 {
		return
	}

	purged := 0
	for _, d := range docs {
		if err := db.PurgeDocument(d.ID); err != nil {
			logging.Errorf("[trash-reaper] purge %s (%s): %v", d.ID, logsafe.Ref(d.FileName), err)
			continue
		}
		if err := db.EnqueueDocumentCleanup(d.ID, d.PDFBlobName); err != nil {
			logging.Errorf("[trash-reaper] enqueue cleanup for %s: %v", d.ID, err)
		}
		purged++
	}
	logging.Infof("[trash-reaper] purged %d document(s) past the %s retention window", purged, retention)
}
