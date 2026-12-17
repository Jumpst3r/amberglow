package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/reqmetrics"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

var (
	// chat is the chat-completions API (see package aiprovider).
	chat            aiprovider.API
	deploymentLight string
	deploymentHeavy string
	httpClient      *http.Client

	// configuredContextTokens is the configured context window
	// (LLM_CONTEXT_TOKENS), 0 when unknown; detectedContextTokens is the one
	// the startup check read from the model server (see ContextTokens).
	configuredContextTokens int
	detectedContextTokens   atomic.Int64
)

// Init reads the chat model configuration (package aiprovider).
func Init() {
	cfg, err := aiprovider.Load()
	if err != nil {
		logging.Fatalf("LLM: %v", err)
	}
	chat = cfg.Chat
	deploymentLight = cfg.LightModel
	deploymentHeavy = cfg.HeavyModel
	configuredContextTokens = cfg.ContextTokens

	logging.Infof("LLM configured: api=%s, light=%s, heavy=%s", chat.Name, deploymentLight, deploymentHeavy)

	httpClient = tracing.TracedHTTPClient(chat.Name)
	// Record each round trip for the upstream-API metrics.
	httpClient.Transport = reqmetrics.Transport(chat.Name, httpClient.Transport)
	// Outermost hop: the API's own auth transport, when it has one.
	if chat.WrapTransport != nil {
		t, err := chat.WrapTransport(httpClient.Transport)
		if err != nil {
			logging.Fatalf("LLM: %v", err)
		}
		httpClient.Transport = t
	}
}

// ContextTokens is the answer model's context window in tokens, prompt and
// answer together: LLM_CONTEXT_TOKENS when configured, else what the startup
// check read from the model server (Ollama), else 0 for unknown, in which
// case prompts are not fitted to a window.
func ContextTokens() int {
	if configuredContextTokens > 0 {
		return configuredContextTokens
	}
	return int(detectedContextTokens.Load())
}

// SetDetectedContextTokens records the context window the model server
// reports for the answer model (0 forgets it). A configured window wins.
func SetDetectedContextTokens(n int) {
	detectedContextTokens.Store(int64(max(n, 0)))
}

// pingRequest is the smallest completion: one token, when the API takes
// max_tokens.
type pingRequest struct {
	Model     string    `json:"model,omitempty"`
	Messages  []Message `json:"messages"`
	MaxTokens int       `json:"max_tokens,omitempty"`
}

// Ping asks a model tier ("light" or "heavy") for a one-token completion,
// once and without retries, so the startup check can tell whether it answers.
// An API that refuses max_tokens (OpenAI's reasoning models want
// max_completion_tokens, which Ollama ignores) is asked once more without
// it. A refusal is an *aiprovider.StatusError.
func Ping(ctx context.Context, model string) error {
	deployment := DeploymentName(model)
	req := pingRequest{Messages: []Message{{Role: "user", Content: "Reply with OK."}}, MaxTokens: 1}
	if chat.ModelInBody {
		req.Model = deployment
	}
	url := chat.URL("chat/completions", deployment)
	status, body, _, err := postChatHeader(ctx, url, req)
	if err == nil && status == http.StatusBadRequest && strings.Contains(string(body), "max_tokens") {
		req.MaxTokens = 0
		status, body, _, err = postChatHeader(ctx, url, req)
	}
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return &aiprovider.StatusError{Kind: "chat", Status: status, Body: string(body)}
	}
	var result chatResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("chat API answered with something other than a completion: %w", err)
	}
	if result.Error != nil {
		return fmt.Errorf("chat API error: %s", result.Error.Message)
	}
	if len(result.Choices) == 0 {
		return fmt.Errorf("no choices in response")
	}
	return nil
}

// Message represents a chat message.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Usage contains token usage information.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	// PromptTokensDetails splits PromptTokens by prompt-cache meter: cache
	// reads (cached_tokens) and, where the API reports them, cache writes
	// (cache_write_tokens); both are subsets of PromptTokens.
	PromptTokensDetails *PromptTokensDetails `json:"prompt_tokens_details,omitempty"`
}

type PromptTokensDetails struct {
	CachedTokens     int `json:"cached_tokens"`
	CacheWriteTokens int `json:"cache_write_tokens"`
}

// usageEvent is the ledger entry for one chat completion's usage.
func usageEvent(deployment string, u Usage) aiusage.Event {
	e := aiusage.Event{
		Provider: chat.Name, Model: deployment,
		InputTokens: int64(u.PromptTokens), OutputTokens: int64(u.CompletionTokens),
		TotalTokens: int64(u.TotalTokens),
	}
	if d := u.PromptTokensDetails; d != nil {
		e.CachedTokens, e.CacheWriteTokens = int64(d.CachedTokens), int64(d.CacheWriteTokens)
	}
	return e
}

type chatRequest struct {
	// Model is set for APIs that name the model in the body (OpenAI).
	Model           string          `json:"model,omitempty"`
	Messages        []Message       `json:"messages"`
	ReasoningEffort string          `json:"reasoning_effort,omitempty"`
	ResponseFormat  json.RawMessage `json:"response_format,omitempty"`
	// MaxTokens limits the completion; set only for a local server (see
	// localMaxTokens).
	MaxTokens int `json:"max_tokens,omitempty"`
	// MaxCompletionTokens limits the completion, reasoning included, of a
	// call charged to an account with AI credits (see holdChat).
	MaxCompletionTokens int `json:"max_completion_tokens,omitempty"`

	// retries is how many more times a call is made after a transient
	// failure (see WithRetries). Never sent.
	retries int
	// extra is the provider's own fields for this deployment (see
	// extraBodyFor), merged into the body by sendChat.
	extra map[string]any
}

// Option configures a chat completion request.
type Option func(*chatRequest)

// WithReasoningEffort sets the reasoning_effort parameter (e.g. "minimal", "low", "medium", "high").
func WithReasoningEffort(effort string) Option {
	return func(r *chatRequest) {
		r.ReasoningEffort = effort
	}
}

// WithResponseFormat sets the response_format field (e.g. a json_schema object).
// Pass a pre-marshaled JSON value.
func WithResponseFormat(format json.RawMessage) Option {
	return func(r *chatRequest) {
		r.ResponseFormat = format
	}
}

// WithRetries makes a call try again, up to n more times, when the chat API is
// momentarily unable to answer: a rate limit (429), a server error (500, 502,
// 503, 504) or a connection that failed. The wait honours Retry-After, else
// backs off exponentially, and never outlasts the context. Off by default:
// an interactive caller may rather fail fast than wait.
func WithRetries(n int) Option {
	return func(r *chatRequest) {
		r.retries = n
	}
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// DeploymentName returns the configured deployment for a model tier ("light"
// or "heavy"). Callers record it alongside generated output so a cached result
// can be traced back to the model that produced it.
func DeploymentName(model string) string {
	if model == "light" {
		return deploymentLight
	}
	return deploymentHeavy
}

// ChatCompletionWithModel sends messages to the chat model using either the light
// or heavy model based on the model string ("light" or "heavy"). Defaults to
// the heavy model if the value is not recognised.
func ChatCompletionWithModel(ctx context.Context, messages []Message, model string, opts ...Option) (string, Usage, error) {
	if model == "light" {
		return chatCompletionWithDeployment(ctx, messages, deploymentLight, opts...)
	}
	return chatCompletionWithDeployment(ctx, messages, deploymentHeavy, opts...)
}

// ChatCompletionStreamWithModel returns a streaming channel using either the
// light or heavy deployment based on the model string. Defaults to heavy.
func ChatCompletionStreamWithModel(ctx context.Context, messages []Message, model string, opts ...Option) (<-chan StreamDelta, <-chan Usage) {
	deployment := deploymentHeavy
	if model == "light" {
		deployment = deploymentLight
	}
	return chatCompletionStreamWithDeployment(ctx, messages, deployment, opts...)
}

// ChatCompletion sends messages to the chat model using the light model.
// The HTTP call is automatically traced by the tracing middleware,
// which captures prompts, completions, token usage, and model info.
func ChatCompletion(ctx context.Context, messages []Message, opts ...Option) (string, Usage, error) {
	return chatCompletionWithDeployment(ctx, messages, deploymentLight, opts...)
}

func chatCompletionWithDeployment(ctx context.Context, messages []Message, deployment string, opts ...Option) (string, Usage, error) {
	url := chat.URL("chat/completions", deployment)

	chatReq := chatRequest{Messages: messages}
	if chat.ModelInBody {
		chatReq.Model = deployment
	}
	for _, opt := range opts {
		opt(&chatReq)
	}

	requested := localEffort(chatReq.ReasoningEffort)
	chatReq.ReasoningEffort = supportedReasoningEffort(deployment, requested)
	chatReq.MaxTokens = localMaxTokens(chatReq.MaxTokens)

	release, err := holdChat(ctx, deployment, &chatReq)
	if err != nil {
		return "", Usage{}, err
	}
	defer release()

	chatReq.extra = extraBodyFor(deployment)
	status, respBody, err := postChatRetrying(ctx, url, chatReq)
	if err != nil {
		return "", Usage{}, err
	}
	// A refused effort is retried with the next one in its fallback chain
	// (see effortFallbacks), and finally without the field; refused provider
	// fields, without them.
resend:
	for {
		switch {
		case chatReq.ReasoningEffort != "" && reasoningEffortRejected(status, respBody):
			markReasoningEffortUnsupported(deployment, chatReq.ReasoningEffort)
			chatReq.ReasoningEffort = supportedReasoningEffort(deployment, requested)
		case chatReq.extra != nil && extraBodyRejected(status, respBody, chatReq.extra):
			markExtraBodyRefused(deployment, respBody)
			chatReq.extra = nil
		default:
			break resend
		}
		status, respBody, err = postChatRetrying(ctx, url, chatReq)
		if err != nil {
			return "", Usage{}, err
		}
	}

	if status != http.StatusOK {
		return "", Usage{}, &aiprovider.StatusError{Kind: "chat", Status: status, Body: string(respBody)}
	}

	var result chatResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return "", Usage{}, fmt.Errorf("unmarshal response: %w", err)
	}
	if result.Error != nil {
		return "", Usage{}, fmt.Errorf("chat API error: %s", result.Error.Message)
	}
	if len(result.Choices) == 0 {
		return "", Usage{}, fmt.Errorf("no choices in response")
	}

	usage := Usage{}
	if result.Usage != nil {
		usage = *result.Usage
	}
	aiusage.Record(ctx, usageEvent(deployment, usage))

	// An answer cut off at the token limit is not the JSON the schema asked
	// for; say so rather than leave the caller a parse error to puzzle over.
	if len(chatReq.ResponseFormat) > 0 && result.Choices[0].FinishReason == "length" {
		return "", usage, ErrTruncated
	}

	return result.Choices[0].Message.Content, usage, nil
}

// holdChat holds what a completion charged to an account with AI credits
// can cost (see aiusage.Hold), first bounding its output so that is known: a
// local server's max_tokens where one is set, else max_completion_tokens,
// which also bounds a reasoning model's thinking. The prompt's size is
// estimated from its bytes. Calls that are not limited are left as they are.
func holdChat(ctx context.Context, deployment string, req *chatRequest) (func(), error) {
	if !aiusage.Limited(ctx) {
		return func() {}, nil
	}
	maxOut := req.MaxTokens
	if maxOut <= 0 {
		if req.MaxCompletionTokens <= 0 || req.MaxCompletionTokens > aiusage.MaxOutputTokens() {
			req.MaxCompletionTokens = aiusage.MaxOutputTokens()
		}
		maxOut = req.MaxCompletionTokens
	}
	return aiusage.Hold(ctx, deployment, aiusage.PricedUsage{
		InputTokens:  promptTokenEstimate(req),
		OutputTokens: int64(maxOut),
	})
}

// promptTokenEstimate bounds a request's prompt tokens from its size,
// allowing each message a few tokens of framing.
func promptTokenEstimate(req *chatRequest) int64 {
	n := len(req.ResponseFormat)
	for _, m := range req.Messages {
		n += len(m.Role) + len(m.Content) + 16
	}
	return aiusage.EstimateTokens(n)
}

// ErrTruncated is returned for a structured (response_format) answer the model
// stopped before finishing, because it ran out of tokens.
var ErrTruncated = errors.New("the model's answer was cut off at its token limit")

// Backoff bounds for WithRetries. Variables so tests can shorten them.
var (
	retryBaseDelay = 2 * time.Second
	retryMaxDelay  = 30 * time.Second
)

// retryableStatus reports whether a status is worth asking again for.
func retryableStatus(status int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// retryDelay is how long to wait before attempt n+1 (n counts from 0): what
// the server asked for in Retry-After / retry-after-ms when it said, else an
// exponential backoff with jitter. Both are capped at retryMaxDelay.
func retryDelay(n int, header http.Header) time.Duration {
	if header != nil {
		if ms, err := strconv.Atoi(strings.TrimSpace(header.Get("retry-after-ms"))); err == nil && ms > 0 {
			return min(time.Duration(ms)*time.Millisecond, retryMaxDelay)
		}
		if s, err := strconv.Atoi(strings.TrimSpace(header.Get("Retry-After"))); err == nil && s > 0 {
			return min(time.Duration(s)*time.Second, retryMaxDelay)
		}
	}
	d := retryBaseDelay << n
	d += time.Duration(rand.Int64N(int64(d)/2 + 1))
	return min(d, retryMaxDelay)
}

// postChatRetrying is postChat, tried again on a transient failure as many
// times as the request's WithRetries allows.
func postChatRetrying(ctx context.Context, url string, req chatRequest) (int, []byte, error) {
	for attempt := 0; ; attempt++ {
		status, body, header, err := postChatHeader(ctx, url, req)
		retryable := (err != nil && ctx.Err() == nil) || (err == nil && retryableStatus(status))
		if !retryable || attempt >= req.retries {
			return status, body, err
		}
		wait := retryDelay(attempt, header)
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < wait {
			// No time left to wait and ask again: the answer we have stands.
			return status, body, err
		}
		logging.Ctx(ctx).Warnf("llm: attempt %d failed (status %d, err %v); retrying in %s", attempt+1, status, err, wait)
		select {
		case <-ctx.Done():
			return status, body, err
		case <-time.After(wait):
		}
	}
}

// sendChat marshals payload and POSTs it to the chat completions route. The caller owns the returned response body.
func sendChat(ctx context.Context, url string, payload any) (*http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}
	var extra map[string]any
	switch p := payload.(type) {
	case chatRequest:
		extra = p.extra
	case chatStreamRequest:
		extra = p.extra
	}
	if body, err = withExtraBody(body, extra); err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if chat.Authorize != nil {
		chat.Authorize(httpReq)
	}

	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	return resp, nil
}

// extraBodyRefused holds the deployments that refused the provider's own
// request fields (aiprovider.API's ExtraBody): they get requests without them
// from then on, as the API was before they were set.
var extraBodyRefused sync.Map

// extraBodyFor is the provider's own fields for a deployment, nil when there
// are none or the deployment has refused them.
func extraBodyFor(deployment string) map[string]any {
	if len(chat.ExtraBody) == 0 {
		return nil
	}
	if _, refused := extraBodyRefused.Load(deployment); refused {
		return nil
	}
	return chat.ExtraBody
}

// extraBodyRejected reports whether a 400 is the API refusing one of the
// provider's own fields, which it names in its error.
func extraBodyRejected(status int, body []byte, extra map[string]any) bool {
	if status != http.StatusBadRequest {
		return false
	}
	for k := range extra {
		if strings.Contains(string(body), k) {
			return true
		}
	}
	return false
}

// markExtraBodyRefused records the refusal and logs it once per deployment.
func markExtraBodyRefused(deployment string, body []byte) {
	if _, seen := extraBodyRefused.LoadOrStore(deployment, struct{}{}); seen {
		return
	}
	logging.Warnf("LLM: deployment %s refused the provider's extra request fields (api %s); sending requests without them from now on: %.300s",
		deployment, chat.Name, body)
}

// withExtraBody adds the provider's own request fields (aiprovider.API's
// ExtraBody) to a marshalled request, leaving any field it already has.
func withExtraBody(body []byte, extra map[string]any) ([]byte, error) {
	if len(extra) == 0 {
		return body, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	for k, v := range extra {
		if _, set := fields[k]; set {
			continue
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		fields[k] = raw
	}
	return json.Marshal(fields)
}

// postChatHeader is sendChat for the non-streaming callers: it reads and
// closes the body, returning the status and headers alongside it so the caller
// can inspect an error payload (and its retry hints) without leaking the
// connection.
func postChatHeader(ctx context.Context, url string, payload any) (int, []byte, http.Header, error) {
	resp, err := sendChat(ctx, url, payload)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, resp.Header, fmt.Errorf("read response: %w", err)
	}
	return resp.StatusCode, respBody, resp.Header, nil
}

// reasoningEffortRejected reports whether an error response is the deployment
// refusing the reasoning_effort parameter rather than a real failure. Chat-tuned
// deployments (the gpt-*-chat variants) and the small non-reasoning models do
// not accept the field, so a request carrying it comes back 400 instead of
// being served with the field ignored. Retrying without it is strictly better
// than dropping the call: the answer is just not reasoning-boosted.
func reasoningEffortRejected(status int, body []byte) bool {
	if status != http.StatusBadRequest {
		return false
	}
	s := string(body)
	if !strings.Contains(s, "reasoning_effort") {
		return false
	}
	for _, marker := range []string{
		"Unrecognized request argument",
		"Unknown parameter",
		"unsupported_parameter",
		"unsupported_value",
		"is not supported with this model",
		"does not support",
	} {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}

// reasoningEffortUnsupported remembers each (deployment, effort) pair the
// service has refused. A deployment's answer to that does not change while the
// process runs, so asking again on every request only buys a failed round trip
// ahead of the real one. On the answer call, that is latency the reader waits
// through before the first token.
var reasoningEffortUnsupported sync.Map

func reasoningEffortKey(deployment, effort string) string {
	return deployment + "\x00" + effort
}

// effortFallbacks is what to send instead of an effort a deployment refuses,
// in order. The lowest settings changed names across model generations (GPT-5
// takes "minimal", GPT-5.1 and later "none"), and both mean "answer with next
// to no reasoning". Dropping the field instead would hand the request the
// deployment's default effort — the slow setting the caller asked to avoid.
var effortFallbacks = map[string][]string{
	"none":    {"minimal", "low"},
	"minimal": {"none", "low"},
}

// supportedReasoningEffort returns effort, or the first of its fallbacks this
// deployment is not known to refuse, or "" when it refuses them all.
func supportedReasoningEffort(deployment, effort string) string {
	if effort == "" {
		return ""
	}
	for _, e := range append([]string{effort}, effortFallbacks[effort]...) {
		if _, refused := reasoningEffortUnsupported.Load(reasoningEffortKey(deployment, e)); !refused {
			return e
		}
	}
	return ""
}

// markReasoningEffortUnsupported records the refusal and logs it once per
// (deployment, effort) instead of once per request.
func markReasoningEffortUnsupported(deployment, effort string) {
	if _, seen := reasoningEffortUnsupported.LoadOrStore(reasoningEffortKey(deployment, effort), struct{}{}); seen {
		return
	}
	logging.Warnf("LLM: deployment %s rejected reasoning_effort=%q (api %s); sending requests without it from now on",
		deployment, effort, chat.Name)
}

// StreamDelta represents a single chunk from a streaming chat completion.
type StreamDelta struct {
	Content string // partial token text
	Done    bool   // true when the stream ended (data: [DONE])
	Err     error  // non-nil on error
}

type chatStreamRequest struct {
	Model           string          `json:"model,omitempty"`
	Messages        []Message       `json:"messages"`
	ReasoningEffort string          `json:"reasoning_effort,omitempty"`
	ResponseFormat  json.RawMessage `json:"response_format,omitempty"`
	MaxTokens       int             `json:"max_tokens,omitempty"`
	// MaxCompletionTokens: see chatRequest.
	MaxCompletionTokens int                `json:"max_completion_tokens,omitempty"`
	Stream              bool               `json:"stream"`
	StreamOptions       *streamOptionsBody `json:"stream_options,omitempty"`

	// extra: see chatRequest.
	extra map[string]any
}

type streamOptionsBody struct {
	IncludeUsage bool `json:"include_usage"`
}

type streamChunkResponse struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage `json:"usage"`
}

// chatCompletionStreamWithDeployment is the streaming implementation for one
// model.
func chatCompletionStreamWithDeployment(ctx context.Context, messages []Message, deployment string, opts ...Option) (<-chan StreamDelta, <-chan Usage) {
	deltaCh := make(chan StreamDelta, 64)
	usageCh := make(chan Usage, 1)

	go func() {
		defer logging.Recover(ctx, "llm.chatCompletionStreamWithDeployment")
		defer close(deltaCh)
		defer close(usageCh)

		url := chat.URL("chat/completions", deployment)

		baseReq := chatRequest{Messages: messages}
		if chat.ModelInBody {
			baseReq.Model = deployment
		}
		for _, opt := range opts {
			opt(&baseReq)
		}
		requested := localEffort(baseReq.ReasoningEffort)
		baseReq.MaxTokens = localMaxTokens(baseReq.MaxTokens)
		release, err := holdChat(ctx, deployment, &baseReq)
		if err != nil {
			deltaCh <- StreamDelta{Err: err}
			return
		}
		defer release()
		streamReq := chatStreamRequest{
			Model:               baseReq.Model,
			Messages:            baseReq.Messages,
			ReasoningEffort:     supportedReasoningEffort(deployment, requested),
			ResponseFormat:      baseReq.ResponseFormat,
			MaxTokens:           baseReq.MaxTokens,
			MaxCompletionTokens: baseReq.MaxCompletionTokens,
			Stream:              true,
			StreamOptions:       &streamOptionsBody{IncludeUsage: true},
			extra:               extraBodyFor(deployment),
		}
		timer := newStreamTimer(time.Now)
		resp, err := sendChat(ctx, url, streamReq)
		if err != nil {
			deltaCh <- StreamDelta{Err: err}
			return
		}
		for resp.StatusCode != http.StatusOK && (streamReq.ReasoningEffort != "" || streamReq.extra != nil) {
			respBody, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			switch {
			case streamReq.ReasoningEffort != "" && reasoningEffortRejected(resp.StatusCode, respBody):
				markReasoningEffortUnsupported(deployment, streamReq.ReasoningEffort)
				streamReq.ReasoningEffort = supportedReasoningEffort(deployment, requested)
			case streamReq.extra != nil && extraBodyRejected(resp.StatusCode, respBody, streamReq.extra):
				markExtraBodyRefused(deployment, respBody)
				streamReq.extra = nil
			default:
				deltaCh <- StreamDelta{Err: &aiprovider.StatusError{Kind: "chat", Status: resp.StatusCode, Body: string(respBody)}}
				return
			}
			timer.restart()
			resp, err = sendChat(ctx, url, streamReq)
			if err != nil {
				deltaCh <- StreamDelta{Err: err}
				return
			}
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			respBody, _ := io.ReadAll(resp.Body)
			deltaCh <- StreamDelta{Err: &aiprovider.StatusError{Kind: "chat", Status: resp.StatusCode, Body: string(respBody)}}
			return
		}

		// The provider reports usage in the stream's last chunk. A stream
		// that ends before it (the reader pressed stop, the connection
		// dropped) is still billed for what was generated, so it is charged
		// an estimate: the prompt from its size, the output from what
		// arrived. Thinking that never surfaced as text is not counted.
		// Registered after the hold's release, so it runs before it: the
		// charge is in the ledger before the hold stops counting.
		usageSeen, streamedBytes := false, 0
		defer func() {
			if usageSeen {
				return
			}
			aiusage.Record(ctx, aiusage.Event{
				Provider: chat.Name, Model: deployment,
				InputTokens:  promptTokenEstimate(&baseReq),
				OutputTokens: aiusage.EstimateTokens(streamedBytes),
				Estimated:    true,
			})
		}()

		scanner := bufio.NewScanner(resp.Body)
		// A structured completion's SSE line can exceed the default 64 KiB.
		scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			payload := strings.TrimPrefix(line, "data: ")
			if payload == "[DONE]" {
				deltaCh <- StreamDelta{Done: true}
				return
			}
			var chunk streamChunkResponse
			if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
				continue
			}
			if len(chunk.Choices) > 0 {
				// A reasoning model's thinking arrives in chunks without
				// content; its tokens count towards the speed all the same.
				timer.chunk()
			}
			if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
				streamedBytes += len(chunk.Choices[0].Delta.Content)
				deltaCh <- StreamDelta{Content: chunk.Choices[0].Delta.Content}
			}
			if chunk.Usage != nil {
				usageSeen = true
				if s, ok := timer.sample(deployment, chunk.Usage.CompletionTokens); ok {
					recordSpeed(s)
				}
				aiusage.Record(ctx, usageEvent(deployment, *chunk.Usage))
				usageCh <- *chunk.Usage
			}
		}
		if err := scanner.Err(); err != nil {
			deltaCh <- StreamDelta{Err: fmt.Errorf("reading stream: %w", err)}
		}
	}()

	return deltaCh, usageCh
}
