// Package modelcheck checks, once the API has started, that the models a
// self-hoster configured answer: the embedding model (and that its vectors fit
// the search index), the two chat models, and, when the chat API is Ollama,
// the context window the answer model actually runs with.
//
// A broken model setup otherwise shows itself only when the first paper fails
// to process. Each problem is logged with its fix and kept for the admin
// console (GET /api/admin/model-status). While anything fails the check runs
// again every minute, so `ollama pull` clears it without a restart; once
// everything passes it stops.
//
// Only the env-configured setup (aiprovider.FromEnv) is checked. A deployment
// that brings its own (aiprovider.ConfigureFunc) is skipped: see Start.
package modelcheck

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// MinContextTokens is the smallest context window answers fit in. A retrieval
// answer's prompt (system prompt, up to ~20 sources with their neighbouring
// passages, the question) runs to 12-20k tokens, and the answer needs room
// after it. RecommendedContextTokens leaves room for the larger ones;
// scripts/pick-local-model.sh gives local models that much.
const (
	MinContextTokens         = 24576
	RecommendedContextTokens = 32768
)

const (
	// recheckInterval is how often a failing check runs again.
	recheckInterval = time.Minute
	// runTimeout bounds one whole check.
	runTimeout = 4 * time.Minute
	// embedTimeout and chatTimeout bound one model call each: generous, since
	// Ollama loads a model on its first request, which on a CPU takes a while.
	embedTimeout = time.Minute
	chatTimeout  = 2 * time.Minute
	// ollamaTimeout bounds a call to Ollama's own API (version, ps, show).
	ollamaTimeout = 10 * time.Second
)

// Problem is one thing wrong with the model setup, worded for the person who
// can fix it.
type Problem struct {
	// Component is "embedding", "chat", "context" or "vector store".
	Component string `json:"component"`
	Message   string `json:"message"`
}

// Status is the latest check's outcome.
type Status struct {
	OK bool `json:"ok"`
	// CheckedAt is nil until the first check has finished.
	CheckedAt *time.Time `json:"checked_at"`
	// Skipped is true when the deployment configures its own models.
	Skipped bool `json:"skipped,omitempty"`
	// ContextTokens is the answer model's context window as answers use it
	// (llm.ContextTokens), 0 when unknown.
	ContextTokens int       `json:"context_tokens,omitempty"`
	Problems      []Problem `json:"problems"`
}

var (
	mu      sync.Mutex
	current = Status{OK: true, Problems: []Problem{}}
	deps    *Deps

	// runMu makes checks run one at a time: a manual re-check waits for the
	// one in progress rather than doubling the load on a model server.
	runMu   sync.Mutex
	looping atomic.Bool
)

// Start begins checking in the background; it returns at once, so a slow or
// absent model server never holds up boot. Call it after llm.Init and
// rag.Init.
func Start() {
	// A deployment with its own model setup (aiprovider.ConfigureFunc) is not
	// checked: its APIs, credentials and settings are not the OPENAI_* /
	// EMBEDDING_* / LLM_* variables these messages tell a self-hoster to fix,
	// and it watches its own providers.
	if aiprovider.ConfigureFunc != nil {
		mu.Lock()
		current = Status{OK: true, Skipped: true, Problems: []Problem{}}
		mu.Unlock()
		return
	}
	cfg, err := aiprovider.Load()
	if err != nil || cfg == nil {
		return
	}
	d := DefaultDeps(cfg)
	mu.Lock()
	deps = &d
	mu.Unlock()
	startLoop()
}

// DefaultDeps checks cfg with the app's own clients: the embedding and chat
// calls go through the same clients, auth and transport as real requests.
func DefaultDeps(cfg *aiprovider.Config) Deps {
	return Deps{
		Config:         cfg,
		ChatBase:       baseOf(cfg.Chat, "chat/completions", cfg.HeavyModel),
		EmbeddingBase:  baseOf(cfg.Embeddings, "embeddings", cfg.EmbeddingModel),
		ProbeEmbedding: rag.ProbeEmbeddingSize,
		CollectionSize: rag.CollectionVectorSize,
		PingChat:       llm.Ping,
		HTTP:           &http.Client{Timeout: ollamaTimeout},
	}
}

// baseOf recovers the configured base URL (".../v1") from an OpenAI-style API.
func baseOf(api aiprovider.API, op, model string) string {
	if api.URL == nil {
		return ""
	}
	return strings.TrimSuffix(api.URL(op, model), "/"+op)
}

// Current returns the latest check's outcome.
func Current() Status {
	mu.Lock()
	defer mu.Unlock()
	return current
}

// RecheckNow runs the check now and returns its outcome. A failure keeps the
// background re-check going (or starts it again).
func RecheckNow(ctx context.Context) Status {
	mu.Lock()
	d := deps
	mu.Unlock()
	if d == nil {
		return Current()
	}
	st := run(ctx, *d)
	if !st.OK {
		startLoop()
	}
	return st
}

func startLoop() {
	if !looping.CompareAndSwap(false, true) {
		return
	}
	logging.Go("modelcheck.loop", func() {
		mu.Lock()
		d := *deps
		mu.Unlock()
		for {
			if st := run(context.Background(), d); st.OK {
				looping.Store(false)
				// A manual check may have failed while this one passed; keep
				// going for it unless another loop already has.
				if Current().OK || !looping.CompareAndSwap(false, true) {
					return
				}
			}
			time.Sleep(recheckInterval)
		}
	})
}

// run checks once, stores the outcome and logs what changed.
func run(ctx context.Context, d Deps) Status {
	runMu.Lock()
	defer runMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	res := Check(ctx, d)
	llm.SetDetectedContextTokens(res.DetectedContextTokens)
	// Once seen, Ollama stays Ollama: a check it misses while busy or
	// restarting does not make it another server.
	if res.ChatOllama {
		llm.SetOllama(true)
	}
	now := time.Now().UTC()
	st := Status{
		OK:            len(res.Problems) == 0,
		CheckedAt:     &now,
		ContextTokens: llm.ContextTokens(),
		Problems:      res.Problems,
	}
	if st.Problems == nil {
		st.Problems = []Problem{}
	}

	mu.Lock()
	prev := current
	current = st
	mu.Unlock()
	logChanges(prev, st)
	return st
}

// logChanges logs each problem when the set of problems changes, so a check
// failing the same way every minute does not repeat itself in the logs.
func logChanges(prev, st Status) {
	if prev.CheckedAt != nil && sameProblems(prev.Problems, st.Problems) {
		return
	}
	if st.OK {
		if prev.CheckedAt != nil && !prev.OK {
			logging.Infof("model check: the model setup works now")
		} else {
			logging.Infof("model check: embedding and chat models answer (context window: %s)", contextLabel(st.ContextTokens))
		}
		return
	}
	for _, p := range st.Problems {
		logging.Warnf("model check (%s): %s", p.Component, p.Message)
	}
	logging.Warnf("model check: checking again every %s until this is fixed; admins also see it in the app", recheckInterval)
}

func sameProblems(a, b []Problem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func contextLabel(n int) string {
	if n <= 0 {
		return "unknown"
	}
	return fmt.Sprintf("%d tokens", n)
}
