package modelcheck

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
)

// contextModelPrefix names the models scripts/pick-local-model.sh creates:
// amberglow-<model> is <model> with a larger context window.
const contextModelPrefix = "amberglow-"

// Deps is what Check talks to; tests replace the model calls.
type Deps struct {
	Config *aiprovider.Config
	// ChatBase and EmbeddingBase are the configured base URLs (".../v1").
	ChatBase, EmbeddingBase string

	// ProbeEmbedding embeds one string and returns the vector's length.
	ProbeEmbedding func(context.Context) (int, error)
	// CollectionSize returns the search index's vector size and whether the
	// index exists yet.
	CollectionSize func(context.Context) (size int, exists bool, err error)
	// PingChat asks a model tier ("heavy" or "light") for a tiny completion.
	PingChat func(ctx context.Context, tier string) error
	// HTTP calls Ollama's own API.
	HTTP *http.Client
}

// Result is one check's findings.
type Result struct {
	Problems []Problem
	// DetectedContextTokens is the context window Ollama runs the answer
	// model with, 0 when the chat API is not Ollama or did not say.
	DetectedContextTokens int
	// ChatOllama is set when the chat API said it is Ollama.
	ChatOllama bool
}

// add records a problem, once: the light model on the same server as the
// answer model fails the same way.
func (r *Result) add(component, message string) {
	for _, p := range r.Problems {
		if p.Message == message {
			return
		}
	}
	r.Problems = append(r.Problems, Problem{Component: component, Message: message})
}

// target describes one model for the messages: what it is, where it is
// served, and the settings that fix it.
type target struct {
	what     string // "embedding model", "chat model", "light chat model"
	kind     string // "embedding" or "chat", as in "the chat API at ..."
	model    string
	modelEnv string
	base     string
	baseEnv  string
	keyEnv   string
	hasKey   bool
	ollama   bool
}

// Check runs every check once. It never fails: what goes wrong is a Problem.
func Check(ctx context.Context, d Deps) Result {
	var r Result
	cfg := d.Config

	chatOllama := isOllama(ctx, d.HTTP, d.ChatBase)
	r.ChatOllama = chatOllama
	embOllama := chatOllama
	baseEnv, keyEnv := "OPENAI_BASE_URL", "OPENAI_API_KEY"
	if ollamaRoot(d.EmbeddingBase) != ollamaRoot(d.ChatBase) {
		embOllama = isOllama(ctx, d.HTTP, d.EmbeddingBase)
		baseEnv, keyEnv = "EMBEDDING_BASE_URL", "EMBEDDING_API_KEY"
	}

	// The embedding model, and whether its vectors fit the index.
	emb := target{
		what: "embedding model", kind: "embedding", model: cfg.EmbeddingModel, modelEnv: "EMBEDDING_MODEL",
		base: d.EmbeddingBase, baseEnv: baseEnv, keyEnv: keyEnv, hasKey: cfg.Embeddings.Authorize != nil,
		ollama: embOllama || likelyOllama(d.EmbeddingBase),
	}
	ectx, cancel := context.WithTimeout(ctx, embedTimeout)
	dims, err := d.ProbeEmbedding(ectx)
	cancel()
	if err != nil {
		r.add("embedding", describe(emb, err))
	} else {
		size, exists, err := d.CollectionSize(ctx)
		switch {
		case err != nil:
			r.add("vector store", fmt.Sprintf("Can't read the search index in Qdrant (%v). Is Qdrant running, and are QDRANT_HOST and QDRANT_PORT right?", err))
		case exists && size != dims:
			r.add("embedding", fmt.Sprintf("The embedding model %s returns %d-dimensional vectors, but the search index holds %d-dimensional ones, so every upload will fail. "+
				"Set EMBEDDING_MODEL back to the model that built the index, or re-index the library with this one (Admin > Maintenance > Re-embed all).",
				cfg.EmbeddingModel, dims, size))
		case cfg.EmbeddingDimensions > 0 && cfg.EmbeddingDimensions != dims:
			r.add("embedding", fmt.Sprintf("EMBEDDING_DIMENSIONS is %d, but the embedding model %s returns %d-dimensional vectors, so a new search index would be the wrong size. "+
				"Remove EMBEDDING_DIMENSIONS (the size is detected) or set it to %d.",
				cfg.EmbeddingDimensions, cfg.EmbeddingModel, dims, dims))
		}
	}

	// The chat models.
	chat := target{
		what: "chat model", kind: "chat", model: cfg.HeavyModel, modelEnv: "LLM_MODEL",
		base: d.ChatBase, baseEnv: "OPENAI_BASE_URL", keyEnv: "OPENAI_API_KEY", hasKey: cfg.Chat.Authorize != nil,
		ollama: chatOllama || likelyOllama(d.ChatBase),
	}
	heavyOK := ping(ctx, d, &r, chat, "heavy")
	if cfg.LightModel != "" && cfg.LightModel != cfg.HeavyModel {
		light := chat
		light.what, light.model, light.modelEnv = "light chat model", cfg.LightModel, "LLM_MODEL_LIGHT"
		ping(ctx, d, &r, light, "light")
	}

	// The context window answers get. The ping has just loaded the model, so
	// Ollama reports the window it actually runs with.
	if chatOllama && heavyOK {
		octx, cancel := context.WithTimeout(ctx, 2*ollamaTimeout)
		r.DetectedContextTokens = ollamaContextLength(octx, d.HTTP, d.ChatBase, cfg.HeavyModel)
		cancel()
	}
	for _, msg := range contextProblems(cfg.ContextTokens, r.DetectedContextTokens, cfg.HeavyModel) {
		r.add("context", msg)
	}
	return r
}

// ping asks one chat model to answer and records a problem when it does not.
func ping(ctx context.Context, d Deps, r *Result, t target, tier string) bool {
	cctx, cancel := context.WithTimeout(ctx, chatTimeout)
	defer cancel()
	if err := d.PingChat(cctx, tier); err != nil {
		r.add("chat", describe(t, err))
		return false
	}
	return true
}

// contextProblems says what is wrong with the context window answers get:
// configured is LLM_CONTEXT_TOKENS, detected what Ollama runs model with
// (each 0 when unknown).
func contextProblems(configured, detected int, model string) []string {
	var out []string
	if detected > 0 && detected < MinContextTokens {
		out = append(out, fmt.Sprintf("Ollama runs %s with a %d-token context; answers need at least %d (%d is better). "+
			"Longer prompts are cut off without warning, so answers miss most of their sources. See README: Local models.",
			model, detected, MinContextTokens, RecommendedContextTokens))
	}
	if configured > 0 && configured < MinContextTokens && (detected == 0 || detected >= MinContextTokens) {
		out = append(out, fmt.Sprintf("LLM_CONTEXT_TOKENS is %d; answers need at least %d tokens of context (%d is better). "+
			"Use a model with a larger context window (see README: Local models).", configured, MinContextTokens, RecommendedContextTokens))
	}
	// Lowering the setting only helps when the window Ollama runs is enough.
	if configured > 0 && detected >= MinContextTokens && configured > detected {
		out = append(out, fmt.Sprintf("LLM_CONTEXT_TOKENS is %d, but Ollama runs %s with a %d-token context, so longer prompts are cut off. "+
			"Raise Ollama's context length (see README: Local models) or lower LLM_CONTEXT_TOKENS to %d.",
			configured, model, detected, detected))
	}
	return out
}

// describe turns a failed model call into a message that says what to do.
func describe(t target, err error) string {
	var se *aiprovider.StatusError
	if errors.As(err, &se) {
		return describeStatus(t, se.Status, se.Body)
	}
	var ue *url.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ue) && ue.Timeout()):
		return fmt.Sprintf("The %s %s at %s didn't answer in time. If it is still loading, this check runs again in a minute.",
			t.what, t.model, t.base)
	case errors.As(err, &ue):
		if t.ollama {
			msg := fmt.Sprintf("Ollama isn't reachable at %s — is it running?", ollamaRoot(t.base))
			if isLoopback(t.base) {
				msg += fmt.Sprintf(" If Amberglow runs in Docker, localhost is the container itself: set %s to http://host.docker.internal:11434/v1.", t.baseEnv)
			}
			return msg
		}
		return fmt.Sprintf("Can't reach the %s API at %s (%v). Check %s.", t.kind, t.base, ue.Err, t.baseEnv)
	}
	return fmt.Sprintf("The %s %s at %s failed: %v", t.what, t.model, t.base, err)
}

func describeStatus(t target, status int, body string) string {
	msg := apiErrorMessage(body)
	lower := strings.ToLower(msg)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		if !t.hasKey {
			return fmt.Sprintf("%s wants an API key (%d): set %s.", provider(t), status, t.keyEnv)
		}
		return fmt.Sprintf("%s rejected the API key (%d). Check %s.", provider(t), status, t.keyEnv)
	case status == http.StatusNotFound:
		modelMissing := strings.Contains(lower, "model") &&
			(strings.Contains(lower, "not found") || strings.Contains(lower, "does not exist") || strings.Contains(lower, "not_found"))
		switch {
		case t.ollama && modelMissing:
			if base, ok := strings.CutPrefix(t.model, contextModelPrefix); ok {
				// scripts/pick-local-model.sh makes these from a pulled model
				// with a larger context window: there is nothing to pull.
				return fmt.Sprintf("Ollama has no model %s, the copy of %s with a larger context window: "+
					"run scripts/pick-local-model.sh --pull --write .env, or create it as README: Local models shows.", t.model, base)
			}
			return fmt.Sprintf("Ollama has no model %s: run `ollama pull %s`.", t.model, t.model)
		case modelMissing:
			return fmt.Sprintf("%s has no model %s (%s). Check %s.", provider(t), t.model, msg, t.modelEnv)
		default:
			op := "chat/completions"
			if t.kind == "embedding" {
				op = "embeddings"
			}
			return fmt.Sprintf("%s has no /%s endpoint (404): check %s (an OpenAI-compatible API's address usually ends in /v1).",
				provider(t), op, t.baseEnv)
		}
	case status == http.StatusTooManyRequests:
		return fmt.Sprintf("%s is rate-limiting the %s %s or is out of quota (429): %s", provider(t), t.what, t.model, msg)
	}
	return fmt.Sprintf("The %s %s at %s failed (%d): %s", t.what, t.model, t.base, status, msg)
}

// provider names who answered: OpenAI, Ollama, or the API at its address.
func provider(t target) string {
	switch {
	case hostOf(t.base) == "api.openai.com":
		return "OpenAI"
	case t.ollama:
		return "Ollama"
	}
	return fmt.Sprintf("The %s API at %s", t.kind, t.base)
}

// apiErrorMessage pulls the message out of an error body ({"error":
// {"message": ...}} or {"error": "..."}), else returns the body, shortened.
func apiErrorMessage(body string) string {
	if m := jsonErrorMessage(body); m != "" {
		return truncate(m, 300)
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return "no details"
	}
	return truncate(body, 300)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func hostOf(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func isLoopback(base string) bool {
	switch hostOf(base) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// likelyOllama guesses Ollama from an address alone (its port, or a host
// named for it), for when it does not answer to say so itself.
func likelyOllama(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	return u.Port() == "11434" || strings.Contains(strings.ToLower(u.Hostname()), "ollama")
}
