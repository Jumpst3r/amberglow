package rag

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/tracing"

	"golang.org/x/sync/errgroup"
)

const embeddingBatchSize = 64

type embedProgressKey struct{}

// withEmbedProgress returns a context under which EmbedTextsCtx calls onBatch
// with the size of each batch as it comes back. Batches return concurrently,
// so onBatch must be safe to call from several goroutines.
func withEmbedProgress(ctx context.Context, onBatch func(texts int)) context.Context {
	return context.WithValue(ctx, embedProgressKey{}, onBatch)
}

const defaultEmbeddingConcurrency = 8

// embeddingPerCallConcurrency caps how many of one call's batches hold a slot
// of the process-wide gate at once, so one huge document cannot queue
// hundreds of batches ahead of every other document and chat query. Two in
// flight is usually more than a provider's tokens-per-minute limit admits.
const embeddingPerCallConcurrency = 2

const (
	// Retry budgets are per response status. A 5xx may be a real outage, so
	// its budget stays modest. A 429 clears once the provider's quota window
	// resets, and a bulk re-embed can keep every worker over quota for
	// minutes, so it gets a patient budget rather than failing the document.
	// Embedding runs without a request deadline, so waiting is safe.
	embeddingMaxRetries          = 6
	embeddingRateLimitMaxRetries = 30

	embeddingBaseBackoff = 500 * time.Millisecond
	// embeddingMaxBackoff caps the exponential backoff used when the server
	// sends no Retry-After.
	embeddingMaxBackoff = 30 * time.Second
	// embeddingRetryAfterMax bounds a server-provided Retry-After. Per-minute
	// quotas ask for waits of up to about 60s; the full wait is honoured
	// (retrying early only earns another 429), bounded so a pathological
	// header cannot park a worker.
	embeddingRetryAfterMax = 90 * time.Second
	embeddingFallbackRetry = 2 * time.Second
)

var embeddingClient *http.Client

// embeddingSem is a process-wide gate on in-flight embedding requests
// (EMBEDDING_CONCURRENCY), which dampens 429 cascades from fan-out across
// documents.
var (
	embeddingSem     chan struct{}
	embeddingSemOnce sync.Once
)

func initEmbeddingClient() {
	cfg, err := aiprovider.Load()
	if err != nil {
		logging.Fatalf("[embeddings] %v", err)
	}
	embeddingClient = tracing.TracedHTTPClient(cfg.Embeddings.Name)
	// The API's own auth transport, when it has one (e.g. token-minting
	// auth).
	if wrap := cfg.Embeddings.WrapTransport; wrap != nil {
		t, err := wrap(embeddingClient.Transport)
		if err != nil {
			logging.Fatalf("[embeddings] %v", err)
		}
		embeddingClient.Transport = t
	}
}

func embeddingConcurrency() int {
	v := os.Getenv("EMBEDDING_CONCURRENCY")
	if v == "" {
		return defaultEmbeddingConcurrency
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		logging.Warnf("[embeddings] invalid EMBEDDING_CONCURRENCY=%q, falling back to %d", v, defaultEmbeddingConcurrency)
		return defaultEmbeddingConcurrency
	}
	return n
}

func embeddingGate() chan struct{} {
	embeddingSemOnce.Do(func() {
		embeddingSem = make(chan struct{}, embeddingConcurrency())
	})
	return embeddingSem
}

type embeddingRequest struct {
	Input []string `json:"input"`
	// Model is set for APIs that name the model in the body (OpenAI).
	Model string `json:"model,omitempty"`
}

type embeddingResponse struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Usage *struct {
		PromptTokens int `json:"prompt_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// EmbedTextsCtx embeds texts with the configured embedding model (package
// aiprovider), in batches of embeddingBatchSize. Embedding HTTP spans nest
// under ctx's span, and cancelling ctx stops the call.
func EmbedTextsCtx(ctx context.Context, texts []string) ([][]float32, error) {
	cfg, err := aiprovider.Load()
	if err != nil {
		return nil, err
	}
	api, deployment := cfg.Embeddings, cfg.EmbeddingModel
	url := api.URL("embeddings", deployment)

	client := embeddingClient
	if client == nil {
		client = http.DefaultClient
	}

	all := make([][]float32, len(texts))

	// Build batch index ranges.
	type batchRange struct{ start, end int }
	var ranges []batchRange
	for i := 0; i < len(texts); i += embeddingBatchSize {
		end := i + embeddingBatchSize
		if end > len(texts) {
			end = len(texts)
		}
		ranges = append(ranges, batchRange{i, end})
	}

	gate := embeddingGate()

	// Fire the batches concurrently, at most embeddingPerCallConcurrency at a
	// time; each request also takes a slot of the process-wide gate.
	var eg errgroup.Group
	eg.SetLimit(embeddingPerCallConcurrency)
	for _, r := range ranges {
		r := r
		eg.Go(func() error {
			embeddings, err := callEmbeddingAPI(ctx, client, gate, url, api, deployment, texts[r.start:r.end])
			if err != nil {
				return fmt.Errorf("embedding batch %d-%d: %w", r.start, r.end, err)
			}
			copy(all[r.start:r.end], embeddings)
			if onBatch, ok := ctx.Value(embedProgressKey{}).(func(int)); ok {
				onBatch(r.end - r.start)
			}
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, err
	}
	return all, nil
}

// callEmbeddingAPI sends one batch, retrying on 429 and transient 5xx. It
// holds a slot of gate only while a request is in flight, not while it waits
// out a Retry-After: a throttled batch sleeping for a minute would otherwise
// keep a slot from every other document and chat query the whole time.
func callEmbeddingAPI(ctx context.Context, client *http.Client, gate chan struct{}, url string, api aiprovider.API, deployment string, texts []string) ([][]float32, error) {
	req := embeddingRequest{Input: texts}
	if api.ModelInBody {
		req.Model = deployment
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	// One hold covers the batch's retries: only one of them is billed.
	textBytes := 0
	for _, t := range texts {
		textBytes += len(t)
	}
	release, err := aiusage.Hold(ctx, deployment, aiusage.PricedUsage{InputTokens: aiusage.EstimateTokens(textBytes)})
	if err != nil {
		return nil, err
	}
	defer release()

	for attempt := 0; ; attempt++ {
		select {
		case gate <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		resp, respBody, err := doEmbeddingRequest(ctx, client, url, api, body)
		<-gate
		if err != nil {
			return nil, err
		}

		if resp.StatusCode == http.StatusOK {
			var result embeddingResponse
			if err := json.Unmarshal(respBody, &result); err != nil {
				return nil, err
			}
			if result.Error != nil {
				return nil, fmt.Errorf("embedding API error: %s", result.Error.Message)
			}
			if result.Usage != nil && (result.Usage.PromptTokens > 0 || result.Usage.TotalTokens > 0) {
				aiusage.Record(ctx, aiusage.Event{
					Provider: api.Name, Model: deployment,
					InputTokens: int64(result.Usage.PromptTokens), TotalTokens: int64(result.Usage.TotalTokens),
				})
			} else {
				// A provider that reports no usage still bills the call: count
				// it from what was sent, as the hold did, rather than as free.
				aiusage.Record(ctx, aiusage.Event{
					Provider: api.Name, Model: deployment,
					InputTokens: aiusage.EstimateTokens(textBytes), Estimated: true,
				})
			}
			embeddings := make([][]float32, len(result.Data))
			for i, d := range result.Data {
				embeddings[i] = d.Embedding
			}
			return embeddings, nil
		}

		maxRetries := maxRetriesForStatus(resp.StatusCode)
		if !shouldRetryStatus(resp.StatusCode) || attempt >= maxRetries {
			return nil, &aiprovider.StatusError{Kind: "embedding", Status: resp.StatusCode, Body: string(respBody)}
		}

		wait := retryDelay(resp.Header, attempt)
		logging.Ctx(ctx).Warnf("[embeddings] API returned %d, retrying after %s (attempt %d/%d)",
			resp.StatusCode, wait, attempt+1, maxRetries)

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// ProbeEmbeddingSize embeds one short string, once, and returns the length of
// the vector the model gives back: its native size, since requests do not ask
// for a size. No retries and no slot of the embedding gate: the startup check
// and the index's first creation would rather hear about a failure now. A
// refusal is an *aiprovider.StatusError.
func ProbeEmbeddingSize(ctx context.Context) (int, error) {
	cfg, err := aiprovider.Load()
	if err != nil {
		return 0, err
	}
	api, model := cfg.Embeddings, cfg.EmbeddingModel
	req := embeddingRequest{Input: []string{"Amberglow embedding check"}}
	if api.ModelInBody {
		req.Model = model
	}
	body, err := json.Marshal(req)
	if err != nil {
		return 0, err
	}
	client := embeddingClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, respBody, err := doEmbeddingRequest(ctx, client, api.URL("embeddings", model), api, body)
	if err != nil {
		return 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return 0, &aiprovider.StatusError{Kind: "embedding", Status: resp.StatusCode, Body: string(respBody)}
	}
	var result embeddingResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return 0, fmt.Errorf("embedding API answered with something other than embeddings: %w", err)
	}
	if result.Error != nil {
		return 0, fmt.Errorf("embedding API error: %s", result.Error.Message)
	}
	if len(result.Data) == 0 || len(result.Data[0].Embedding) == 0 {
		return 0, fmt.Errorf("embedding API returned no vector")
	}
	return len(result.Data[0].Embedding), nil
}

// doEmbeddingRequest performs a single embedding HTTP request and reads the
// whole response.
func doEmbeddingRequest(ctx context.Context, client *http.Client, url string, api aiprovider.API, body []byte) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if api.Authorize != nil {
		api.Authorize(req)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}
	return resp, respBody, nil
}

func shouldRetryStatus(code int) bool {
	return code == http.StatusTooManyRequests ||
		code == http.StatusInternalServerError ||
		code == http.StatusBadGateway ||
		code == http.StatusServiceUnavailable ||
		code == http.StatusGatewayTimeout
}

// maxRetriesForStatus returns the retry budget for a given response status:
// generous for 429 (rate limiting, which self-resolves) and modest for the
// retryable 5xx codes (which may be a real outage).
func maxRetriesForStatus(code int) int {
	if code == http.StatusTooManyRequests {
		return embeddingRateLimitMaxRetries
	}
	return embeddingMaxRetries
}

// retryDelay honours the retry-after-ms or Retry-After header when present,
// falling back to exponential backoff. Either way the result carries jitter so
// workers that received the same Retry-After do not retry in lockstep.
func retryDelay(h http.Header, attempt int) time.Duration {
	if v := h.Get("retry-after-ms"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
			return withJitter(capRetryAfter(time.Duration(ms) * time.Millisecond))
		}
	}
	if v := h.Get("Retry-After"); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			return withJitter(capRetryAfter(time.Duration(secs) * time.Second))
		}
		if t, err := http.ParseTime(v); err == nil {
			if d := time.Until(t); d > 0 {
				return withJitter(capRetryAfter(d))
			}
		}
	}
	backoff := embeddingBaseBackoff << attempt
	if backoff <= 0 || backoff > embeddingMaxBackoff {
		backoff = embeddingMaxBackoff
	}
	jitter := time.Duration(rand.Int63n(int64(backoff) / 2))
	return backoff/2 + jitter
}

// capRetryAfter clamps a server-provided Retry-After to
// (0, embeddingRetryAfterMax].
func capRetryAfter(d time.Duration) time.Duration {
	if d <= 0 {
		return embeddingFallbackRetry
	}
	if d > embeddingRetryAfterMax {
		return embeddingRetryAfterMax
	}
	return d
}

// withJitter adds up to 1s on top of a server-provided wait: never less than
// the server asked, but spread across workers.
func withJitter(d time.Duration) time.Duration {
	return d + time.Duration(rand.Int63n(int64(time.Second)))
}
