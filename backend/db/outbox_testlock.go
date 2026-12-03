package db

import "context"

// outboxTestLockKey is a Postgres advisory-lock key shared by the tests that
// claim from the email outbox. ClaimDueEmails takes any due row, and go test
// runs packages in parallel against one database, so without this the db
// package's lifecycle test could claim (and lease for an hour) the row the
// email package's worker test is waiting to send, and the other way round.
const outboxTestLockKey = 7346201

// HoldOutboxTestLock blocks until no other test holds the outbox lock, then
// holds it until release is called. For tests only.
func HoldOutboxTestLock(ctx context.Context) (release func(), err error) {
	conn, err := DB.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, outboxTestLockKey); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, outboxTestLockKey)
		_ = conn.Close()
	}, nil
}
