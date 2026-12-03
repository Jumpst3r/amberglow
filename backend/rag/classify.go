package rag

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/staging"
)

// ClassifyStoredPDF reads the leading pages of a document's stored PDF and asks
// what kind of work it is, for a row ingested before uploads were typed. It
// downloads the PDF to a temporary file, which is removed before it returns.
func ClassifyStoredPDF(ctx context.Context, blobName string) (InferredMetadata, error) {
	if blobName == "" || !blob.Enabled() {
		return InferredMetadata{}, fmt.Errorf("no stored PDF")
	}
	f, err := staging.CreateTemp("techno-rag-classify-*.pdf")
	if err != nil {
		return InferredMetadata{}, err
	}
	defer os.Remove(f.Name())
	if err := blob.DownloadToFile(blobName, f, 2*time.Minute); err != nil {
		f.Close()
		return InferredMetadata{}, err
	}
	if err := f.Close(); err != nil {
		return InferredMetadata{}, err
	}
	in, err := WorkInputFromFile(ctx, f.Name())
	if err != nil {
		return InferredMetadata{}, err
	}
	return InferWork(ctx, in)
}
