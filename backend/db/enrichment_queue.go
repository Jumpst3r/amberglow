package db

import "time"

// EnrichmentItem is a row from enrichment_queue describing a document whose
// indexing phase finished and that still needs summary generation, DBLP
// cross-check and citation graph extraction.
type EnrichmentItem struct {
	JobID           string
	DocID           string
	UserID          string
	IsResearchPaper bool
	Page1Text       string
}

// EnqueueEnrichment records that the indexing phase for the given job has
// completed and the document is now ready for the slow async enrichment phase.
func EnqueueEnrichment(jobID, docID, userID string, isResearchPaper bool, page1Text string) error {
	_, err := DB.Exec(`
		INSERT INTO enrichment_queue (job_id, doc_id, user_id, is_research_paper, page1_text)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (job_id) DO NOTHING
	`, jobID, docID, userID, isResearchPaper, page1Text)
	return err
}

// ClaimEnrichmentBatch claims up to batchSize unclaimed items for the given
// claimedBy identifier using SELECT FOR UPDATE SKIP LOCKED so multiple worker
// replicas can drain the queue without double-processing.
func ClaimEnrichmentBatch(batchSize int, claimedBy string) ([]EnrichmentItem, error) {
	rows, err := DB.Query(`
		UPDATE enrichment_queue
		SET claimed_at = NOW(), claimed_by = $2
		WHERE job_id IN (
			SELECT job_id FROM enrichment_queue
			WHERE claimed_at IS NULL
			ORDER BY job_id
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING job_id, doc_id, user_id, is_research_paper, page1_text
	`, batchSize, claimedBy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []EnrichmentItem
	for rows.Next() {
		var it EnrichmentItem
		if err := rows.Scan(&it.JobID, &it.DocID, &it.UserID, &it.IsResearchPaper, &it.Page1Text); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// DeleteEnrichmentItem removes a successfully enriched item from the queue.
func DeleteEnrichmentItem(jobID string) error {
	_, err := DB.Exec(`DELETE FROM enrichment_queue WHERE job_id = $1`, jobID)
	return err
}

// ReclaimStaleEnrichment re-makes claimed items available when the claiming
// replica appears to have died (claim older than staleAfter).
func ReclaimStaleEnrichment(staleAfter time.Duration) (int, error) {
	res, err := DB.Exec(`
		UPDATE enrichment_queue
		SET claimed_at = NULL, claimed_by = ''
		WHERE claimed_at IS NOT NULL AND claimed_at < NOW() - $1::interval
	`, staleAfter.String())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
