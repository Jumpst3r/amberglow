-- Add blob storage reference column to documents.
-- pdf_blob_name stores the blob name (e.g. "{doc_id}.pdf") in Azure Blob Storage.
-- An empty string means the PDF is (still) stored in the pdf_data BYTEA column.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS pdf_blob_name TEXT NOT NULL DEFAULT '';
