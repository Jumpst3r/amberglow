package rag

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	pb "github.com/qdrant/go-client/qdrant"
)

func TestResolveVectorSize(t *testing.T) {
	var probes int
	probe := func(n int, err error) func() (int, error) {
		return func() (int, error) { probes++; return n, err }
	}
	cases := []struct {
		name               string
		configured, exists int
		probe              func() (int, error)
		want               int
		wantMismatch       bool
		wantErr            bool
		wantProbes         int
	}{
		{name: "existing collection, nothing configured", exists: 768, probe: probe(1024, nil), want: 768},
		{name: "existing collection, same size configured", configured: 768, exists: 768, want: 768},
		{name: "existing collection, other size configured", configured: 3072, exists: 768, want: 768, wantMismatch: true},
		{name: "new collection, configured", configured: 1536, probe: probe(768, nil), want: 1536},
		{name: "new collection, detected", probe: probe(768, nil), want: 768, wantProbes: 1},
		{name: "new collection, model not answering", probe: probe(0, errors.New("connection refused")), wantErr: true, wantProbes: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probes = 0
			got, mismatch, err := resolveVectorSize(tc.configured, tc.exists, tc.probe)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %t", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("size = %d, want %d", got, tc.want)
			}
			if (mismatch != "") != tc.wantMismatch {
				t.Errorf("mismatch = %q, want one: %t", mismatch, tc.wantMismatch)
			}
			if probes != tc.wantProbes {
				t.Errorf("probed %d times, want %d", probes, tc.wantProbes)
			}
		})
	}
	_, mismatch, _ := resolveVectorSize(3072, 768, nil)
	for _, want := range []string{"3072", "768", "EMBEDDING_DIMENSIONS=768", "Re-embed all"} {
		if !strings.Contains(mismatch, want) {
			t.Errorf("mismatch message %q lacks %q", mismatch, want)
		}
	}
	_, _, err := resolveVectorSize(0, 0, func() (int, error) { return 0, errors.New("boom") })
	if err == nil || !strings.Contains(err.Error(), "EMBEDDING_DIMENSIONS") {
		t.Errorf("probe failure should name EMBEDDING_DIMENSIONS: %v", err)
	}
}

func TestDenseVectorSize(t *testing.T) {
	named := pb.NewVectorsConfigMap(map[string]*pb.VectorParams{
		vecText:    {Size: 768, Distance: pb.Distance_Cosine},
		vecHeading: {Size: 768, Distance: pb.Distance_Cosine},
	})
	if got := denseVectorSize(named); got != 768 {
		t.Errorf("named vectors: %d, want 768", got)
	}
	single := pb.NewVectorsConfig(&pb.VectorParams{Size: 1024, Distance: pb.Distance_Cosine})
	if got := denseVectorSize(single); got != 1024 {
		t.Errorf("single vector: %d, want 1024", got)
	}
	if got := denseVectorSize(nil); got != 0 {
		t.Errorf("no config: %d, want 0", got)
	}
}

func TestProbeEmbeddingSize(t *testing.T) {
	var calls atomic.Int32
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"message":"model \"nomic-embed-text\" not found, try pulling it first"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3,0.4]}]}`))
	}))
	defer srv.Close()
	useTestEmbeddings(t, srv.URL)

	n, err := ProbeEmbeddingSize(context.Background())
	if err != nil || n != 4 {
		t.Fatalf("ProbeEmbeddingSize = %d, %v; want 4", n, err)
	}

	// A refusal comes back typed and is not retried, even a retryable one.
	for _, s := range []int{http.StatusNotFound, http.StatusServiceUnavailable} {
		status = s
		calls.Store(0)
		_, err = ProbeEmbeddingSize(context.Background())
		var se *aiprovider.StatusError
		if !errors.As(err, &se) || se.Status != s || se.Kind != "embedding" {
			t.Errorf("status %d: err = %v, want a *aiprovider.StatusError", s, err)
		}
		if calls.Load() != 1 {
			t.Errorf("status %d: %d calls, want 1", s, calls.Load())
		}
	}
}
