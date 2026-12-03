-- Drop the admin-editable RAG configuration.
--
-- rag_config held versioned snapshots of the pipeline's retrieval constants,
-- per-step model choices, and prompts; the admin console could edit a snapshot
-- and activate it at runtime. Those values are now compiled-in constants in the
-- conversation package (see conversation/config.go), so a tuning change ships
-- with the binary instead of diverging per deployment. Nothing reads the table
-- any more, so it goes rather than lingering as dead schema.
DROP TABLE IF EXISTS rag_config;
