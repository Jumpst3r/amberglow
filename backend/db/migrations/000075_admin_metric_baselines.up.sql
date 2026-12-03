-- Per-dashboard reset points for the admin console. Resetting a dashboard
-- records a baseline instead of deleting rows: the AI-usage table is a ledger
-- that future quotas will read, and the RAG telemetry exists precisely so a
-- tuning change can be compared against what came before it. Dashboards count
-- only rows at or after their baseline; clearing the baseline brings the older
-- rows back.
CREATE TABLE IF NOT EXISTS admin_metric_baselines (
    metric   TEXT PRIMARY KEY CHECK (metric IN ('rag', 'upstream', 'ai_usage')),
    reset_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    reset_by TEXT NOT NULL DEFAULT ''
);
