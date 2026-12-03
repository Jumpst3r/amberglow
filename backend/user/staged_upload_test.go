package user

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A staged PDF whose pending row was never written is removed, and a second
// removal (or one of a file already gone) is quiet.
func TestDiscardStagedUploadRemovesTheLocalCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "staged.pdf")
	if err := os.WriteFile(path, []byte("%PDF-1.7"), 0o600); err != nil {
		t.Fatal(err)
	}
	discardStagedUpload(context.Background(), "", path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("staged file still there: %v", err)
	}
	discardStagedUpload(context.Background(), "", path)
}
