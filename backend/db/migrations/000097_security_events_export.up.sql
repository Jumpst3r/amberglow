-- How far security_events has been shipped to an external log store, for a
-- deployment that exports them. One row; the exporting replica holds its lock
-- while it sends a batch, so two replicas never ship the same rows.
CREATE TABLE IF NOT EXISTS security_events_export (
    id         SMALLINT PRIMARY KEY CHECK (id = 1),
    last_id    BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO security_events_export (id, last_id) VALUES (1, 0) ON CONFLICT (id) DO NOTHING;
