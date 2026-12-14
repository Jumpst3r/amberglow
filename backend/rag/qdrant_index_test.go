package rag

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	pb "github.com/qdrant/go-client/qdrant"
)

// TestEnsurePayloadIndexes runs against a real Qdrant when TEST_QDRANT_HOST
// (and optionally TEST_QDRANT_PORT, gRPC, default 6334) is set, and is skipped
// otherwise. It creates a scratch collection, checks every filter field gets
// a keyword index with user_id as the tenant, and that a second call is a
// no-op rather than an error.
func TestEnsurePayloadIndexes(t *testing.T) {
	host := os.Getenv("TEST_QDRANT_HOST")
	if host == "" {
		t.Skip("TEST_QDRANT_HOST not set; skipping Qdrant integration test")
	}
	port := 6334
	if p, err := strconv.Atoi(os.Getenv("TEST_QDRANT_PORT")); err == nil {
		port = p
	}
	c, err := pb.NewClient(&pb.Config{Host: host, Port: port})
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	prevClient, prevName := client, collectionName
	client, collectionName = c, "test_payload_indexes_"+strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() {
		_ = c.DeleteCollection(context.Background(), collectionName)
		client, collectionName = prevClient, prevName
	})

	// A configured size: the test has no embedding model to ask.
	t.Cleanup(aiprovider.SetForTest(&aiprovider.Config{EmbeddingDimensions: 3072}))

	ctx := context.Background()
	if err := EnsureCollection(); err != nil {
		t.Fatalf("EnsureCollection: %v", err)
	}
	if err := EnsurePayloadIndexes(ctx); err != nil {
		t.Fatalf("second EnsurePayloadIndexes: %v", err)
	}
	info, err := c.GetCollectionInfo(ctx, collectionName)
	if err != nil {
		t.Fatalf("collection info: %v", err)
	}
	schema := info.GetPayloadSchema()
	for _, idx := range payloadIndexes {
		got, ok := schema[idx.field]
		if !ok {
			t.Errorf("no index on %q", idx.field)
			continue
		}
		if got.GetDataType() != pb.PayloadSchemaType_Keyword {
			t.Errorf("%q index type = %v, want keyword", idx.field, got.GetDataType())
		}
		if tenant := got.GetParams().GetKeywordIndexParams().GetIsTenant(); tenant != idx.tenant {
			t.Errorf("%q is_tenant = %t, want %t", idx.field, tenant, idx.tenant)
		}
	}
}
