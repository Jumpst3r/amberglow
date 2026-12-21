package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Storage reservations set bytes (and documents) aside against an account's
// limits for work in flight, so a burst of imports cannot each pass the
// storage check before any of them is recorded. See migration 000133.
//
// A reservation is taken atomically with the check (ReserveStorage), handed
// to the ingestion job that carries the work on (LinkStorageReservation), and
// stops counting when it is released, when it expires, or when its job is no
// longer queued, running or paused: a job that finished has written its
// document row, which counts instead, and one that failed wrote nothing.

// JobReservationTTL bounds how long a job's reservation counts if the job is
// never finished (a row left "running" by a crash that nothing recovered).
// Far longer than a queued job waits.
const JobReservationTTL = 7 * 24 * time.Hour

// IngestReservationTTL bounds a reservation taken by a request for the
// seconds until it hands its work to a job.
const IngestReservationTTL = time.Hour

// Reservation is storage set aside for one piece of work in flight.
type Reservation struct {
	// Key names the reservation, so it can be linked to a job or released;
	// unique across the deployment.
	Key    string
	UserID string
	// Bytes is what the work will store; Documents how many document rows
	// it will add.
	Bytes     int64
	Documents int
	// TTL is how long the reservation counts unless released first.
	TTL time.Duration
}

// ReserveStorage checks that r fits in its account's storage and document
// limits, counting every reservation already in force, and records it, as
// one step: reservations for one account are taken one at a time (an
// advisory lock), so parallel requests cannot all fit into the same room. It
// returns a *StorageLimitError when r does not fit, and a plain error when
// the usage could not be read or the reservation written. Taking the same
// key again replaces it.
func ReserveStorage(ctx context.Context, r Reservation) error {
	if DB == nil {
		return errors.New("database not connected")
	}
	tx, err := DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op once committed
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('storage:' || $1))`, r.UserID); err != nil {
		return err
	}
	// The key's own earlier reservation does not count against it.
	if _, err := tx.ExecContext(ctx, `DELETE FROM storage_reservations WHERE key = $1`, r.Key); err != nil {
		return err
	}
	usage, err := readUserStorage(tx, r.UserID)
	if err != nil {
		return err
	}
	if err := usage.fits(r.Bytes, r.Documents); err != nil {
		var limitErr *StorageLimitError
		if errors.As(err, &limitErr) && r.Documents > 0 && !limitErr.Documents {
			// fits counted the records in; report the size the caller knows.
			limitErr.Incoming = r.Bytes
		}
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO storage_reservations (key, user_id, size_bytes, documents, expires_at)
		VALUES ($1, $2, $3, $4, NOW() + make_interval(secs => $5))
	`, r.Key, r.UserID, r.Bytes+int64(r.Documents)*DocumentRecordBytes, r.Documents, r.TTL.Seconds()); err != nil {
		return err
	}
	return tx.Commit()
}

// ReserveStorageForJob records what an ingestion job will store, without
// checking it: the caller has checked already (a staged upload, a bulk
// import's budget), and refusing here, with the job created, would only
// strand it. It counts while the job is in flight (see JobReservationTTL).
func ReserveStorageForJob(userID, jobID string, bytes int64, documents int) error {
	if DB == nil {
		return errors.New("database not connected")
	}
	_, err := DB.Exec(`
		INSERT INTO storage_reservations (key, user_id, size_bytes, documents, job_id, expires_at)
		VALUES ($1, $2, $3, $4, $5::uuid, NOW() + make_interval(secs => $6))
		ON CONFLICT (key) DO UPDATE SET size_bytes = EXCLUDED.size_bytes, documents = EXCLUDED.documents,
			job_id = EXCLUDED.job_id, expires_at = EXCLUDED.expires_at
	`, "job:"+jobID, userID, bytes+int64(documents)*DocumentRecordBytes, documents, jobID, JobReservationTTL.Seconds())
	return err
}

// LinkStorageReservation hands the reservation key to the job jobID: it
// counts from now on while the job is in flight, up to JobReservationTTL.
func LinkStorageReservation(key, jobID string) error {
	if DB == nil {
		return errors.New("database not connected")
	}
	_, err := DB.Exec(`
		UPDATE storage_reservations SET job_id = $2::uuid, expires_at = NOW() + make_interval(secs => $3)
		WHERE key = $1
	`, key, jobID, JobReservationTTL.Seconds())
	return err
}

// ReleaseStorageReservation ends a reservation; releasing one that is gone
// does nothing.
func ReleaseStorageReservation(key string) error {
	if DB == nil {
		return errors.New("database not connected")
	}
	_, err := DB.Exec(`DELETE FROM storage_reservations WHERE key = $1`, key)
	return err
}

// StorageReservationActive reports whether the reservation key is still in
// force for userID.
func StorageReservationActive(key, userID string) (bool, error) {
	if DB == nil {
		return false, errors.New("database not connected")
	}
	var one int
	err := DB.QueryRow(`
		SELECT 1 FROM storage_reservations WHERE key = $1 AND user_id = $2 AND expires_at > NOW()
	`, key, userID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// PurgeStorageReservations deletes reservations that no longer count: expired,
// or belonging to a job that is no longer in flight. Returns how many it
// removed.
func PurgeStorageReservations() (int, error) {
	res, err := DB.Exec(`
		DELETE FROM storage_reservations r
		WHERE r.expires_at <= NOW()
		   OR (r.job_id IS NOT NULL AND NOT EXISTS (
				SELECT 1 FROM jobs j WHERE j.id = r.job_id AND j.status IN ('queued', 'running', 'paused')))
	`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
