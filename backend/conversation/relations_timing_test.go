package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/Jumpst3r/amberglow/backend/llm"
)

// blockingRelations replaces the model call with one that reports when it
// starts and answers "does" for every paper in its payload once release is
// closed, or fails when its context ends first.
type blockingRelations struct {
	entered chan struct{}
	release chan struct{}
	mu      sync.Mutex
	calls   int
	papers  []int
	ctxDone bool
}

func fakeBlockingRelations(t *testing.T) *blockingRelations {
	t.Helper()
	b := &blockingRelations{entered: make(chan struct{}, 16), release: make(chan struct{})}
	prev := relationsChat
	relationsChat = func(ctx context.Context, messages []llm.Message, _ string, _ ...llm.Option) (string, llm.Usage, error) {
		var payload struct {
			Papers []relationPaperInput `json:"papers"`
		}
		user := messages[len(messages)-1].Content
		if err := json.Unmarshal([]byte(user[strings.Index(user, "{"):]), &payload); err != nil {
			t.Errorf("payload: %v", err)
		}
		b.mu.Lock()
		b.calls++
		for _, p := range payload.Papers {
			b.papers = append(b.papers, p.Paper)
		}
		b.mu.Unlock()
		b.entered <- struct{}{}
		select {
		case <-b.release:
		case <-ctx.Done():
			b.mu.Lock()
			b.ctxDone = true
			b.mu.Unlock()
			return "", llm.Usage{}, fmt.Errorf("chat completion: %w", ctx.Err())
		}
		var out []relationReply
		for _, p := range payload.Papers {
			// The title is in the paper's own text: verbatim evidence.
			out = append(out, relationReply{Paper: p.Paper, Relation: "does", Evidence: p.Title, Answers: []string{"yes"}})
		}
		bs, _ := json.Marshal(map[string]any{"criteria": doesItCriteria, "papers": out})
		return string(bs), llm.Usage{}, nil
	}
	t.Cleanup(func() { relationsChat = prev })
	return b
}

func waitEntered(t *testing.T, b *blockingRelations) {
	t.Helper()
	select {
	case <-b.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the labelling did not start")
	}
}

// rootAttrs runs fn under a recorded root span and returns its attributes.
func rootAttrs(t *testing.T, fn func(ctx context.Context)) map[string]string {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	ctx, root := tp.Tracer("test").Start(context.Background(), "rag.pipeline")
	fn(ctx)
	root.End()
	attrs := map[string]string{}
	for _, s := range exporter.GetSpans() {
		if s.Name == "rag.pipeline" {
			for _, a := range s.Attributes {
				attrs[string(a.Key)] = a.Value.Emit()
			}
		}
	}
	return attrs
}

// The labelling starts in the background as soon as it is asked for, before
// anything waits on it, and an answer that waits gets the labels.
func TestPaperRelationsStartBeforeTheAnswerWaits(t *testing.T) {
	b := fakeBlockingRelations(t)
	var labels paperRelations
	attrs := rootAttrs(t, func(ctx context.Context) {
		p := startPaperRelations(ctx, time.Now().Add(-1500*time.Millisecond), "which papers implement consensus?", intentListPapers, relationTestSources(), nil, false)
		defer p.stop()
		// The call is under way before forAnswer is reached.
		waitEntered(t, b)
		close(b.release)
		labels = p.forAnswer()
		_ = p.forIntegrity()
	})
	if len(labels) != 3 {
		t.Fatalf("labels = %v, want all three papers", labels)
	}
	if attrs["rag.relations.used_by"] != "generation" || attrs["rag.relations.answer_has_labels"] != "true" {
		t.Errorf("attrs = %v, want the labels used by generation", attrs)
	}
	if off, err := strconv.Atoi(attrs["rag.relations.start_offset_ms"]); err != nil || off < 1500 || off > 3000 {
		t.Errorf("start_offset_ms = %q, want about 1500", attrs["rag.relations.start_offset_ms"])
	}
}

// Past the answer's wait the answer goes ahead without labels; labels that
// arrive later, before the final pass, reach it.
func TestPaperRelationsLateLabelsReachIntegrity(t *testing.T) {
	b := fakeBlockingRelations(t)
	var forAnswer, forIntegrity paperRelations
	var waited time.Duration
	attrs := rootAttrs(t, func(ctx context.Context) {
		p := startPaperRelations(ctx, time.Time{}, "which papers implement consensus?", intentListPapers, relationTestSources(), nil, false)
		defer p.stop()
		waitEntered(t, b)
		began := time.Now()
		forAnswer = p.forAnswerWithin(50 * time.Millisecond)
		waited = time.Since(began)
		// The answer is being written; the labels come in.
		close(b.release)
		<-p.done
		forIntegrity = p.forIntegrity()
	})
	if forAnswer != nil {
		t.Fatalf("answer got %v, want no labels past its wait", forAnswer)
	}
	if waited > time.Second {
		t.Errorf("the answer waited %v", waited)
	}
	if len(forIntegrity) != 3 || forIntegrity["b"].relation != relationDoes {
		t.Fatalf("integrity got %v, want the late labels", forIntegrity)
	}
	if attrs["rag.relations.used_by"] != "integrity" || attrs["rag.relations.answer_has_labels"] != "false" {
		t.Errorf("attrs = %v, want used by integrity only", attrs)
	}
	if _, ok := attrs["rag.relations.start_offset_ms"]; ok {
		t.Error("start offset recorded without a pipeline start")
	}
}

// Labels still missing when the final pass starts are not waited for: the
// call is ended, and the answer and the final pass go without them.
func TestPaperRelationsTimeoutEndsTheCall(t *testing.T) {
	b := fakeBlockingRelations(t)
	var forAnswer, forIntegrity paperRelations
	attrs := rootAttrs(t, func(ctx context.Context) {
		p := startPaperRelations(ctx, time.Time{}, "which papers implement consensus?", intentSurvey, relationTestSources(), nil, false)
		defer p.stop()
		waitEntered(t, b)
		forAnswer = p.forAnswerWithin(20 * time.Millisecond)
		forIntegrity = p.forIntegrity()
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
			t.Fatal("the call was not ended")
		}
	})
	if forAnswer != nil || forIntegrity != nil {
		t.Fatalf("labels = %v / %v, want none", forAnswer, forIntegrity)
	}
	b.mu.Lock()
	ended := b.ctxDone
	b.mu.Unlock()
	if !ended {
		t.Error("the model call's context was not cancelled")
	}
	if attrs["rag.relations.used_by"] != "none" {
		t.Errorf("used_by = %q, want none", attrs["rag.relations.used_by"])
	}
	// The no-labels answer prompt has no relations section, and the final
	// pass's support check is told how to judge an unlabelled paper.
	if forAnswer.guidance(intentSurvey) != nil {
		t.Error("guidance without labels")
	}
	if !strings.Contains(attributionPromptFor(true), `A paper with no "relation" was not labelled`) {
		t.Error("the support check has no rule for unlabelled papers")
	}
}

func TestPaperRelationsNilForOtherQuestions(t *testing.T) {
	fakeBlockingRelations(t)
	p := startPaperRelations(context.Background(), time.Now(), "q", intentLookup, relationTestSources(), nil, false)
	if p != nil {
		t.Fatal("labelling started for a lookup question")
	}
	if p.forAnswer() != nil || p.forIntegrity() != nil {
		t.Fatal("nil pending labels returned labels")
	}
	p.stop()
}

// Many papers are labelled in shards, one call each, all at once; a failed
// shard leaves only its own papers unlabelled.
func TestPaperRelationsShards(t *testing.T) {
	var sources []Source
	for i := range 20 {
		sources = append(sources, Source{DocID: fmt.Sprintf("d%02d", i), FileName: fmt.Sprintf("d%02d.pdf", i), Text: "A passage."})
	}
	shards := relationShards(func() []relationPaperInput { _, p := relationPapers(sources, nil); return p }())
	if len(shards) != 4 || len(shards[0]) != 5 || len(shards[3]) != 5 {
		t.Fatalf("shards = %d (%d, …, %d), want four of five", len(shards), len(shards[0]), len(shards[len(shards)-1]))
	}

	b := fakeBlockingRelations(t)
	p := startPaperRelations(context.Background(), time.Time{}, "which papers do it?", intentListPapers, sources, nil, false)
	defer p.stop()
	// All four calls are in flight together.
	for range 4 {
		waitEntered(t, b)
	}
	close(b.release)
	labels := p.forAnswer()
	if len(labels) != 20 {
		t.Fatalf("labels = %d, want 20", len(labels))
	}
	for i := range 20 {
		if l := labels[fmt.Sprintf("d%02d", i)]; l.paper != i+1 {
			t.Fatalf("d%02d labelled as paper %d, want %d", i, l.paper, i+1)
		}
	}
	b.mu.Lock()
	calls, papers := b.calls, len(b.papers)
	b.mu.Unlock()
	if calls != 4 || papers != 20 {
		t.Errorf("calls = %d with %d papers, want 4 with 20", calls, papers)
	}

	// One shard fails: the others' labels stand.
	prev := relationsChat
	inner := relationsChat
	relationsChat = func(ctx context.Context, messages []llm.Message, model string, opts ...llm.Option) (string, llm.Usage, error) {
		if strings.Contains(messages[len(messages)-1].Content, `"paper":1,`) {
			return "", llm.Usage{}, fmt.Errorf("chat completion: %w", context.DeadlineExceeded)
		}
		return inner(ctx, messages, model, opts...)
	}
	t.Cleanup(func() { relationsChat = prev })
	got := labelPaperRelations(context.Background(), "which papers do it?", intentListPapers, sources, nil, false)
	if len(got) != 15 {
		t.Fatalf("labels = %d, want 15 from the three shards that answered", len(got))
	}
	if _, ok := got["d00"]; ok {
		t.Error("a paper of the failed shard is labelled")
	}
	g := got.guidance(intentListPapers)
	if len(g) != 1 || !strings.Contains(g[0], "A paper with no label below was not labelled") {
		t.Errorf("guidance = %v, want the rule for unlabelled papers", g)
	}
}
