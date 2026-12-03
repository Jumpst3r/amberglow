-- Annotation style for highlights.
--
-- Underlining, striking through or boxing text is the same record as a fill
-- with a different rendering, not a different kind of annotation. `style` carries that rendering; everything else (the
-- anchor text, the context, the note, the colour) is unchanged.
--
-- Existing rows are fills, which is what the default backfills them as.
ALTER TABLE highlights ADD COLUMN IF NOT EXISTS style TEXT NOT NULL DEFAULT 'highlight';
