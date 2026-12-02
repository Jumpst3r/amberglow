package db

import (
	"strings"
	"time"
)

// DocumentPayloadUpdate is a row from document_payload_queue describing a
// single Qdrant point-payload field change that still needs to be applied for
// a document whose Postgres row has already been updated.
type DocumentPayloadUpdate struct {
	DocID string
	Field string
	Value string
}

// EnqueuePayloadUpdate records that the given document's Qdrant payload field
// should be set to value asynchronously. Safe to call repeatedly: updates to
// the same (doc_id, field) coalesce to a last-write-wins row and the claim is
// reset so a stuck update can be retried by re-enqueuing.
func EnqueuePayloadUpdate(docID, field, value string) error {
	_, err := DB.Exec(`
		INSERT INTO document_payload_queue (doc_id, field, value)
		VALUES ($1, $2, $3)
		ON CONFLICT (doc_id, field) DO UPDATE SET
			value      = EXCLUDED.value,
			enqueued_at = NOW(),
			claimed_at = NULL,
			claimed_by = ''
	`, docID, field, value)
	return err
}

// EnqueueCollectionPayloadUpdate queues both halves of a document's collection
// payload: the display path, and the collection id retrieval filters on.
//
// They travel together because they are written together — filing a paper sets
// both — and because a point carrying one without the other is a paper that
// either shows the wrong collection or drops out of a collection-scoped chat.
// An empty collectionID is the uncategorized case, which clears both.
func EnqueueCollectionPayloadUpdate(docID, path, collectionID string) error {
	if err := EnqueuePayloadUpdate(docID, "collection", path); err != nil {
		return err
	}
	if err := EnqueuePayloadUpdate(docID, "collection_id", collectionID); err != nil {
		return err
	}
	ids, err := DocumentCollectionIDs(docID)
	if err != nil {
		return err
	}
	return EnqueuePayloadUpdate(docID, "collection_ids", strings.Join(ids, ","))
}

// ClaimPayloadUpdateBatch claims up to batchSize unclaimed payload updates for
// the given claimedBy identifier using SELECT FOR UPDATE SKIP LOCKED so
// multiple worker replicas can drain the queue without double-processing.
func ClaimPayloadUpdateBatch(batchSize int, claimedBy string) ([]DocumentPayloadUpdate, error) {
	rows, err := DB.Query(`
		UPDATE document_payload_queue q
		SET claimed_at = NOW(), claimed_by = $2
		FROM (
			SELECT doc_id, field FROM document_payload_queue
			WHERE claimed_at IS NULL
			ORDER BY enqueued_at
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		) sub
		WHERE q.doc_id = sub.doc_id AND q.field = sub.field
		RETURNING q.doc_id, q.field, q.value
	`, batchSize, claimedBy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []DocumentPayloadUpdate
	for rows.Next() {
		var it DocumentPayloadUpdate
		if err := rows.Scan(&it.DocID, &it.Field, &it.Value); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// DeletePayloadUpdateItem removes a successfully applied update from the queue.
// It only deletes the row the worker actually claimed: if a newer value was
// enqueued meanwhile (which resets claimed_at to NULL), the row is left in
// place so the fresher value gets applied on the next pass.
func DeletePayloadUpdateItem(claimedBy, docID, field string) error {
	_, err := DB.Exec(`
		DELETE FROM document_payload_queue
		WHERE doc_id = $1 AND field = $2 AND claimed_by = $3 AND claimed_at IS NOT NULL
	`, docID, field, claimedBy)
	return err
}

// ReclaimStalePayloadUpdates re-makes claimed items available when the claiming
// replica appears to have died (claim older than staleAfter).
func ReclaimStalePayloadUpdates(staleAfter time.Duration) (int, error) {
	res, err := DB.Exec(`
		UPDATE document_payload_queue
		SET claimed_at = NULL, claimed_by = ''
		WHERE claimed_at IS NOT NULL AND claimed_at < NOW() - $1::interval
	`, staleAfter.String())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
