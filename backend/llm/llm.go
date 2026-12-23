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
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	oteltrace "go.opentelemetry.io/otel/trace"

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
	status, body, _, _, err := postChatHeader(ctx, url, req)
	if err == nil && status == http.StatusBadRequest && strings.Contains(string(body), "max_tokens") {
		req.MaxTokens = 0
		status, body, _, _, err = postChatHeader(ctx, url, req)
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
	// Images follow the text (images.go). They are left out for a model
	// that does not take them.
	Images []Image `json:"-"`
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

// WithReasoningEffort sets the reasoning_effort parameter (e.g. "none", "minimal", "low", "medium", "high").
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
	if !takesImages(deployment) {
		chatReq.Messages = withoutImages(chatReq.Messages)
	}

	requested := localEffort(chatReq.ReasoningEffort)
	chatReq.ReasoningEffort = supportedReasoningEffort(deployment, requested)
	chatReq.MaxTokens = localMaxTokens(chatReq.MaxTokens)

	release, err := holdChat(ctx, deployment, &chatReq)
	if err != nil {
		return "", Usage{}, err
	}
	chatReq.extra = extraBodyFor(deployment)

	// The call runs detached from ctx's cancellation (bounded by
	// detachedCallTimeout instead), so a caller that gives up — the reader
	// pressed stop, closed the page, or a deadline passed — still has the
	// completion it started read to the end and its real usage recorded,
	// with the hold kept until then. The provider bills a completion whether
	// or not anyone reads it; cancelling the request would only lose the
	// count. The caller itself returns as soon as ctx is done.
	type result struct {
		content string
		usage   Usage
		err     error
	}
	done := make(chan result, 1)
	callCtx, cancelCall := context.WithTimeout(context.WithoutCancel(ctx), detachedCallTimeout)
	go func() {
		defer logging.Recover(ctx, "llm.chatCompletionWithDeployment")
		defer cancelCall()
		content, usage, err := completeChat(callCtx, ctx, url, deployment, chatReq, requested)
		// Released once the usage is in the ledger, and before the caller
		// hears back, so its next call sees the allowance as it now is.
		release()
		done <- result{content, usage, err}
	}()
	select {
	case r := <-done:
		return r.content, r.usage, r.err
	case <-ctx.Done():
		return "", Usage{}, fmt.Errorf("chat completion: %w", ctx.Err())
	}
}

// detachedCallTimeout bounds a completion that runs on after its caller has
// given up on it (see chatCompletionWithDeployment): longer than any answer
// takes, well inside the hold's lifetime.
const detachedCallTimeout = 10 * time.Minute

// completeChat makes the completion on callCtx and records its usage. stop is
// the caller's own context: once it is done, a failed attempt is not tried
// again, since nobody is waiting for the answer.
//
// Every request the provider received is recorded: from the usage it
// reports, or, when the response was lost after the request went out (a
// dropped connection, a timeout, a body that would not parse), as an
// estimate of what the hold assumed, the prompt from its size and the most
// output the call could make (see recordLostCall). A request refused with a
// status is not billed and records nothing.
func completeChat(callCtx, stop context.Context, url, deployment string, chatReq chatRequest, requested string) (string, Usage, error) {
	lost := func() { recordLostCall(callCtx, deployment, &chatReq) }
	status, respBody, err := postChatRetrying(callCtx, stop, url, chatReq, lost)
	if err != nil {
		return "", Usage{}, err
	}
	// A refused effort is retried with the next one in its fallback chain
	// (see effortFallbacks), and finally without the field; refused provider
	// fields or images, without them.
resend:
	for {
		switch {
		case chatReq.ReasoningEffort != "" && reasoningEffortRejected(status, respBody):
			markReasoningEffortUnsupported(deployment, chatReq.ReasoningEffort)
			chatReq.ReasoningEffort = supportedReasoningEffort(deployment, requested)
		case chatReq.extra != nil && extraBodyRejected(status, respBody, chatReq.extra):
			markExtraBodyRefused(deployment, respBody)
			chatReq.extra = nil
		case hasImages(chatReq.Messages) && imagesRejected(status, respBody):
			markImagesRefused(deployment, status, respBody)
			chatReq.Messages = withoutImages(chatReq.Messages)
		default:
			break resend
		}
		if stop.Err() != nil {
			return "", Usage{}, stop.Err()
		}
		status, respBody, err = postChatRetrying(callCtx, stop, url, chatReq, lost)
		if err != nil {
			return "", Usage{}, err
		}
	}

	if status != http.StatusOK {
		return "", Usage{}, &aiprovider.StatusError{Kind: "chat", Status: status, Body: string(respBody)}
	}

	var result chatResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		lost()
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
	if usage.PromptTokens+usage.CompletionTokens+usage.TotalTokens > 0 {
		aiusage.Record(callCtx, usageEvent(deployment, usage))
	} else {
		// Answered without a usage report: counted from what was sent and
		// what came back.
		aiusage.Record(callCtx, aiusage.Event{
			Provider: chat.Name, Model: deployment,
			InputTokens:  promptTokenEstimate(&chatReq),
			OutputTokens: aiusage.EstimateTokens(len(result.Choices[0].Message.Content)),
			Estimated:    true,
		})
	}

	// An answer cut off at the token limit is not the JSON the schema asked
	// for; say so rather than leave the caller a parse error to puzzle over.
	if len(chatReq.ResponseFormat) > 0 && result.Choices[0].FinishReason == "length" {
		return "", usage, ErrTruncated
	}

	return result.Choices[0].Message.Content, usage, nil
}

// outputBound is the most output, reasoning included, a request can make:
// the bound it was sent with (see holdChat), else the bound a limited
// account's calls get, which is what an unbounded call is assumed to have
// made when its response is lost.
func outputBound(maxTokens, maxCompletionTokens int) int64 {
	switch {
	case maxTokens > 0:
		return int64(maxTokens)
	case maxCompletionTokens > 0:
		return int64(maxCompletionTokens)
	}
	return int64(aiusage.MaxOutputTokens())
}

// recordLostCall charges a request the provider received but whose response
// never arrived whole: what its hold assumed, the prompt estimated from its
// size and the most output it could make. Never nothing, since the provider
// bills the completion all the same.
func recordLostCall(ctx context.Context, deployment string, req *chatRequest) {
	aiusage.Record(ctx, aiusage.Event{
		Provider: chat.Name, Model: deployment,
		InputTokens:  promptTokenEstimate(req),
		OutputTokens: outputBound(req.MaxTokens, req.MaxCompletionTokens),
		Estimated:    true,
	})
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
	images := int64(0)
	for _, m := range req.Messages {
		n += len(m.Role) + len(m.Content) + 16
		for _, img := range m.Images {
			images += imageTokenEstimate(img)
		}
	}
	return aiusage.EstimateTokens(n) + images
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
// times as the request's WithRetries allows, and not once stop is done.
// lost is called for every attempt the provider received whose response was
// lost (see postChatHeader), so each is charged.
func postChatRetrying(ctx, stop context.Context, url string, req chatRequest, lost func()) (int, []byte, error) {
	for attempt := 0; ; attempt++ {
		status, body, header, sent, err := postChatHeader(ctx, url, req)
		if err != nil && sent && lost != nil {
			lost()
		}
		retryable := (err != nil && ctx.Err() == nil) || (err == nil && retryableStatus(status))
		if !retryable || attempt >= req.retries || stop.Err() != nil {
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
		case <-stop.Done():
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
// connection. sent reports, for a call that failed, whether the request had
// been written out in full first: one the provider may have answered, and
// billed, though its answer never arrived.
func postChatHeader(ctx context.Context, url string, payload any) (status int, body []byte, header http.Header, sent bool, err error) {
	var wrote atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				wrote.Store(true)
			}
		},
	})
	resp, err := sendChat(ctx, url, payload)
	if err != nil {
		return 0, nil, nil, wrote.Load(), err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		// A 200 whose body was cut off is a completion made and lost; an
		// error status's body is not billed.
		return 0, nil, resp.Header, resp.StatusCode == http.StatusOK, fmt.Errorf("read response: %w", err)
	}
	return resp.StatusCode, respBody, resp.Header, false, nil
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
	logging.Warnf("LLM: deployment %s rejected reasoning_effort=%q (api %s); from now on requests for it send the next setting in its fallback chain this deployment has not refused, and omit the field only when it has refused them all",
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
			// Thinking, where the server streams it (vLLM, DeepSeek and
			// Ollama use one name or the other); never shown, but counted
			// when the stream stops before its usage report.
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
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
		if !takesImages(deployment) {
			baseReq.Messages = withoutImages(baseReq.Messages)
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
		bound := outputBound(streamReq.MaxTokens, streamReq.MaxCompletionTokens)
		// lostBeforeHeaders charges a request the provider received whose
		// response never started: the reader stopped while the model was
		// still reading the prompt or thinking, which a provider that sends
		// its headers with the first token bills all the same.
		lostBeforeHeaders := func() {
			aiusage.Record(ctx, aiusage.Event{
				Provider: chat.Name, Model: deployment,
				InputTokens:  promptTokenEstimate(&baseReq),
				OutputTokens: reasoningEstimate(streamReq.ReasoningEffort, time.Since(timer.start), 0, 0, bound),
				Estimated:    true,
			})
		}
		resp, sent, err := sendChatTraced(ctx, url, streamReq)
		if err != nil {
			if sent {
				lostBeforeHeaders()
			}
			deltaCh <- StreamDelta{Err: err}
			return
		}
		for resp.StatusCode != http.StatusOK && (streamReq.ReasoningEffort != "" || streamReq.extra != nil || hasImages(streamReq.Messages)) {
			respBody, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			switch {
			case streamReq.ReasoningEffort != "" && reasoningEffortRejected(resp.StatusCode, respBody):
				markReasoningEffortUnsupported(deployment, streamReq.ReasoningEffort)
				streamReq.ReasoningEffort = supportedReasoningEffort(deployment, requested)
			case streamReq.extra != nil && extraBodyRejected(resp.StatusCode, respBody, streamReq.extra):
				markExtraBodyRefused(deployment, respBody)
				streamReq.extra = nil
			case hasImages(streamReq.Messages) && imagesRejected(resp.StatusCode, respBody):
				markImagesRefused(deployment, resp.StatusCode, respBody)
				baseReq.Messages = withoutImages(baseReq.Messages)
				streamReq.Messages = baseReq.Messages
			default:
				deltaCh <- StreamDelta{Err: &aiprovider.StatusError{Kind: "chat", Status: resp.StatusCode, Body: string(respBody)}}
				return
			}
			timer.restart()
			resp, sent, err = sendChatTraced(ctx, url, streamReq)
			if err != nil {
				if sent {
					lostBeforeHeaders()
				}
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
		// arrived, and the thinking before it (see reasoningEstimate), all
		// within the output bound the hold assumed. Registered after the
		// hold's release, so it runs before it: the charge is in the ledger
		// before the hold stops counting.
		usageSeen, streamedBytes, reasoningBytes, emptyChunks := false, 0, 0, 0
		var firstContent time.Time
		defer func() {
			if usageSeen {
				return
			}
			visible := int64(0)
			if streamedBytes > 0 {
				visible = aiusage.EstimateTokens(streamedBytes)
			}
			thinking := time.Since(timer.start)
			if !firstContent.IsZero() {
				thinking = firstContent.Sub(timer.start)
			}
			out := visible + reasoningEstimate(streamReq.ReasoningEffort, thinking, reasoningBytes, emptyChunks, max(bound-visible, 0))
			aiusage.Record(ctx, aiusage.Event{
				Provider: chat.Name, Model: deployment,
				InputTokens:  promptTokenEstimate(&baseReq),
				OutputTokens: max(out, 1),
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
				d := chunk.Choices[0].Delta
				reasoningBytes += len(d.ReasoningContent) + len(d.Reasoning)
				if d.Content == "" && firstContent.IsZero() {
					emptyChunks++
				}
			}
			if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
				if firstContent.IsZero() {
					firstContent = time.Now()
				}
				streamedBytes += len(chunk.Choices[0].Delta.Content)
				deltaCh <- StreamDelta{Content: chunk.Choices[0].Delta.Content}
			}
			if chunk.Usage != nil {
				usageSeen = true
				if s, ok := timer.sample(deployment, chunk.Usage.CompletionTokens); ok {
					recordSpeed(s)
				}
				aiusage.Record(ctx, usageEvent(deployment, *chunk.Usage))
				recordStreamUsage(ctx, *chunk.Usage)
				usageCh <- *chunk.Usage
			}
		}
		if err := scanner.Err(); err != nil {
			deltaCh <- StreamDelta{Err: fmt.Errorf("reading stream: %w", err)}
		}
	}()

	return deltaCh, usageCh
}

// recordStreamUsage puts a streamed completion's token usage on the caller's
// span. The traced HTTP client's own span cannot read it, since it arrives in
// the stream's last chunk, so without this every streamed answer reads as 0
// tokens in traces.
func recordStreamUsage(ctx context.Context, u Usage) {
	span := oteltrace.SpanFromContext(ctx)
	if !span.IsRecording() {
		return
	}
	span.SetAttributes(
		attribute.Int("gen_ai.usage.input_tokens", u.PromptTokens),
		attribute.Int("gen_ai.usage.output_tokens", u.CompletionTokens),
	)
}

// sendChatTraced is sendChat reporting, for a call that failed, whether the
// request had been written out in full first (see postChatHeader).
func sendChatTraced(ctx context.Context, url string, payload any) (*http.Response, bool, error) {
	var wrote atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				wrote.Store(true)
			}
		},
	})
	resp, err := sendChat(ctx, url, payload)
	return resp, wrote.Load(), err
}

// reasoningTokensPerSecond bounds how fast a model can think, generously:
// hosted models decode at tens to a little over a hundred tokens a second.
// It turns the time a stream spent before its first visible token into the
// most thinking it can have billed.
const reasoningTokensPerSecond = 200

// reasoningEstimate bounds the thinking tokens of a stream that stopped
// before its usage report: the most of the time-based bound (the wait for
// the first visible token at reasoningTokensPerSecond, which also covers the
// prompt being read, so it errs high), the thinking text the server streamed,
// and the content-less chunks before the answer (a token each), never more
// than bound. A request sent with reasoning_effort "none" does not think.
func reasoningEstimate(effort string, thinking time.Duration, reasoningBytes, emptyChunks int, bound int64) int64 {
	if effort == "none" || bound <= 0 {
		return 0
	}
	n := int64(thinking.Seconds() * reasoningTokensPerSecond)
	if reasoningBytes > 0 {
		n = max(n, aiusage.EstimateTokens(reasoningBytes))
	}
	n = max(n, int64(emptyChunks))
	return min(n, bound)
}
