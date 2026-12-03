DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.columns
               WHERE table_schema = current_schema() AND table_name = 'security_events' AND column_name = 'client_ip') THEN
        ALTER TABLE security_events RENAME COLUMN client_ip TO ip_prefix;
    END IF;
END $$;
