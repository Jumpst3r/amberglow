-- Security events keep the visitor's full address rather than its /24 or /48
-- network: incident response needs the exact address to block, report or
-- match against threat data. Safe to re-run.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.columns
               WHERE table_schema = current_schema() AND table_name = 'security_events' AND column_name = 'ip_prefix') THEN
        ALTER TABLE security_events RENAME COLUMN ip_prefix TO client_ip;
    END IF;
END $$;
