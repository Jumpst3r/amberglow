package conversation

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEmbedQueriesSharesOneCallPerText(t *testing.T) {
	var calls, texts int32
	release := make(chan struct{})
	orig := embedTexts
	t.Cleanup(func() { embedTexts = orig })
	embedTexts = func(_ context.Context, in []string) ([][]float32, error) {
		atomic.AddInt32(&calls, 1)
		atomic.AddInt32(&texts, int32(len(in)))
		<-release
		out := make([][]float32, len(in))
		for i, s := range in {
			out[i] = []float32{float32(len(s))}
		}
		return out, nil
	}

	ctx := withEmbedCache(context.Background())
	var wg sync.WaitGroup
	results := make([][][]float32, 3)
	for i, qs := range [][]string{{"alpha", "beta"}, {"beta", "alpha"}, {"alpha", "gamma!"}} {
		wg.Add(1)
		go func(i int, qs []string) {
			defer wg.Done()
			r, err := embedQueries(ctx, qs)
			if err != nil {
				t.Error(err)
			}
			results[i] = r
		}(i, qs)
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if texts != 3 {
		t.Errorf("embedded %d texts in %d calls, want each of the 3 distinct texts once", texts, calls)
	}
	if results[1][0][0] != 4 || results[1][1][0] != 5 || results[2][1][0] != 6 {
		t.Errorf("vectors returned out of order: %v", results)
	}
}

func TestEmbedQueriesForgetsFailures(t *testing.T) {
	orig := embedTexts
	t.Cleanup(func() { embedTexts = orig })
	fail := true
	embedTexts = func(_ context.Context, in []string) ([][]float32, error) {
		if fail {
			return nil, errors.New("embedding service down")
		}
		return [][]float32{{1}}, nil
	}
	ctx := withEmbedCache(context.Background())
	if _, err := embedQueries(ctx, []string{"q"}); err == nil {
		t.Fatal("want the failure")
	}
	fail = false
	if v, err := embedQueries(ctx, []string{"q"}); err != nil || len(v) != 1 {
		t.Errorf("a failed text is tried again: %v %v", v, err)
	}
}

func TestEmbedSurvivesCancelledSearch(t *testing.T) {
	orig := embedTexts
	t.Cleanup(func() { embedTexts = orig })
	started := make(chan struct{})
	release := make(chan struct{})
	embedTexts = func(ctx context.Context, in []string) ([][]float32, error) {
		close(started)
		<-release
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return [][]float32{{1}}, nil
	}
	ctx := withEmbedCache(context.Background())
	branch, cancel := context.WithCancel(ctx)
	go func() { _, _ = embedQueries(branch, []string{"q"}) }() // the fallback search
	<-started
	cancel() // the fallback is no longer needed
	done := make(chan error, 1)
	go func() {
		_, err := embedQueries(ctx, []string{"q"}) // the search that is kept
		done <- err
	}()
	close(release)
	if err := <-done; err != nil {
		t.Errorf("a cancelled search must not fail another's shared embedding: %v", err)
	}
}
