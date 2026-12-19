package db

import (
	"database/sql"
	"fmt"
)

// claimImports claims up to batchSize rows of an import queue (queue is
// zotero_import_queue or refimport_queue) for claimedBy, scanning each
// claimed row (returning names its columns, qualified by the alias u) with
// scan.
//
// An account's imports run one at a time: a row is not claimed while another
// import of the same account in the queue is claimed, and one claim takes at
// most one row per account. Among the accounts that may run, the import
// queued first goes first. A long import therefore holds one import slot
// only, and with more slots than one (the workers run several) other
// accounts' imports run beside it rather than waiting for it to finish.
//
// Claims on a queue are serialised by a transaction lock, so two workers
// cannot both see an account as idle and each claim one of its imports.
func claimImports(queue string, batchSize int, claimedBy, returning string, scan func(*sql.Rows) error) error {
	if queue != "zotero_import_queue" && queue != "refimport_queue" {
		return fmt.Errorf("claimImports: unknown queue %q", queue)
	}
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext('import_claim:' || $1))`, queue); err != nil {
		return err
	}
	rows, err := tx.Query(`
		UPDATE `+queue+` u
		SET claimed_at = NOW(), claimed_by = $2
		FROM (
			SELECT job_id FROM (
				SELECT DISTINCT ON (j.user_id) q.job_id, q.enqueued_at
				FROM `+queue+` q
				JOIN jobs j ON j.id = q.job_id
				WHERE q.claimed_at IS NULL AND NOT q.held
				  AND NOT EXISTS (
					SELECT 1 FROM `+queue+` c
					JOIN jobs cj ON cj.id = c.job_id
					WHERE c.claimed_at IS NOT NULL AND cj.user_id = j.user_id
				  )
				ORDER BY j.user_id, q.enqueued_at, q.job_id
			) first_per_account
			ORDER BY enqueued_at, job_id
			LIMIT $1
		) pick
		WHERE u.job_id = pick.job_id AND u.claimed_at IS NULL AND NOT u.held
		RETURNING `+returning, batchSize, claimedBy)
	if err != nil {
		return err
	}
	for rows.Next() {
		if err := scan(rows); err != nil {
			rows.Close()
			return err
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	return tx.Commit()
}
