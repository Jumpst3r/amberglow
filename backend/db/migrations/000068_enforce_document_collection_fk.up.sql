-- The legacy documents.collection_id column was created without a foreign key,
-- so collection deletion could strand document rows with an invalid id. Clean
-- existing strays and enforce the invariant for all future writes. This is a
-- separate migration so databases that already applied 000067 are repaired too.
UPDATE documents d
SET collection_id = NULL
WHERE d.collection_id IS NOT NULL
  AND NOT EXISTS (
      SELECT 1 FROM collections c
      WHERE c.id = d.collection_id
  );

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conrelid = 'documents'::regclass
          AND conname = 'documents_collection_id_fkey'
    ) THEN
        ALTER TABLE documents
            ADD CONSTRAINT documents_collection_id_fkey
            FOREIGN KEY (collection_id)
            REFERENCES collections(id)
            ON DELETE SET NULL;
    END IF;
END
$$;
