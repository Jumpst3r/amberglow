// Package aiprovider says which model APIs the app calls: a chat model in two
// sizes, an embedding model, and optionally a reranker.
//
// The default speaks the OpenAI API, which OpenAI, Ollama, vLLM, LiteLLM, LM
// Studio, Mistral, Together and many others serve:
//
//	OPENAI_BASE_URL       default https://api.openai.com/v1
//	OPENAI_API_KEY        sent as a Bearer token when set
//	LLM_MODEL             the model that writes answers
//	LLM_MODEL_LIGHT       for small tasks (titles, query rewriting); default LLM_MODEL
//	EMBEDDING_BASE_URL    default OPENAI_BASE_URL
//	EMBEDDING_API_KEY     default OPENAI_API_KEY
//	EMBEDDING_MODEL       default text-embedding-3-large
//	EMBEDDING_DIMENSIONS  the model's vector size; optional. Unset, it is read
//	                      from the existing index, or else asked of the model
//	LLM_CONTEXT_TOKENS    the chat model's context window in tokens; optional.
//	                      Unset, it is read from Ollama when the chat API is
//	                      Ollama, and otherwise unknown (no limit is applied)
//	RERANK_URL            a Cohere-v2-compatible rerank API (optional)
//	RERANK_MODEL
//	RERANK_API_KEY
//	RERANK_MAX_ATTEMPTS   default 6; 1 makes no retry after a failed rerank, more
//	                      allows the one retry a rerank makes (package rerank)
//
// A deployment can replace all of it (ConfigureFunc), for example with an API
// that names the model in the URL and authenticates with its own transport.
package aiprovider

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
)

// API is one model endpoint.
type API struct {
	// Name labels its calls in the usage ledger and the upstream metrics
	// ("openai" for FromEnv).
	Name string
	// URL returns the address for an operation ("chat/completions",
	// "embeddings") on a model.
	URL func(op, model string) string
	// ModelInBody puts the model in the request body, as the OpenAI API
	// wants; an API that names the model in the URL leaves it out.
	ModelInBody bool
	// Authorize adds credentials to a request; nil adds none.
	Authorize func(*http.Request)
	// WrapTransport, when set, wraps the HTTP transport (token-minting auth).
	WrapTransport func(http.RoundTripper) (http.RoundTripper, error)
	// ExtraBody holds provider-specific fields added to every chat completion
	// request, such as a prompt-caching setting. A field the request already
	// sets is left as the request has it.
	ExtraBody map[string]any
}

// Rerank is a Cohere-v2-compatible rerank API.
type Rerank struct {
	Name string
	// BaseURL is the address without the trailing /v2/rerank.
	BaseURL     string
	Model       string
	APIKey      string
	MaxAttempts uint
	// WrapTransport, when set, wraps the HTTP transport.
	WrapTransport func(http.RoundTripper) (http.RoundTripper, error)
}

// Config is the whole model setup.
type Config struct {
	Chat       API
	LightModel string
	HeavyModel string

	Embeddings     API
	EmbeddingModel string
	// EmbeddingDimensions sizes a new vector index. 0 means detect it: the
	// existing index's size, else the length of a vector the model returns.
	EmbeddingDimensions int

	// ContextTokens is the chat model's context window, prompt and answer
	// together. 0 means unknown: prompts are not fitted to a window.
	ContextTokens int

	// Rerank is nil when there is no reranker: retrieval order stands.
	Rerank *Rerank
}

// ConfigureFunc, when a deployment sets it (from an init function), returns
// the configuration instead of FromEnv.
var ConfigureFunc func() (*Config, error)

var (
	once   sync.Once
	loaded *Config
	err    error
)

// Load returns the configuration, read once.
func Load() (*Config, error) {
	once.Do(func() {
		if ConfigureFunc != nil {
			loaded, err = ConfigureFunc()
		} else {
			loaded, err = FromEnv()
		}
	})
	return loaded, err
}

// FromEnv reads the OpenAI-compatible configuration (see the package
// comment).
func FromEnv() (*Config, error) {
	base := strings.TrimRight(envOr("OPENAI_BASE_URL", "https://api.openai.com/v1"), "/")
	key := os.Getenv("OPENAI_API_KEY")
	heavy := strings.TrimSpace(os.Getenv("LLM_MODEL"))
	if heavy == "" {
		return nil, fmt.Errorf("LLM_MODEL is not set: name the chat model to use (e.g. gpt-4.1, or llama3.1 on Ollama)")
	}
	light := envOr("LLM_MODEL_LIGHT", heavy)

	embBase := strings.TrimRight(envOr("EMBEDDING_BASE_URL", base), "/")
	embKey := envOr("EMBEDDING_API_KEY", key)
	dims, err := optionalPositive("EMBEDDING_DIMENSIONS")
	if err != nil {
		return nil, err
	}
	contextTokens, err := optionalPositive("LLM_CONTEXT_TOKENS")
	if err != nil {
		return nil, err
	}

	c := &Config{
		Chat:                OpenAI(base, key),
		LightModel:          light,
		HeavyModel:          heavy,
		Embeddings:          OpenAI(embBase, embKey),
		EmbeddingModel:      envOr("EMBEDDING_MODEL", "text-embedding-3-large"),
		EmbeddingDimensions: dims,
		ContextTokens:       contextTokens,
	}
	if u := strings.TrimSpace(os.Getenv("RERANK_URL")); u != "" {
		attempts, err := MaxAttempts("RERANK_MAX_ATTEMPTS")
		if err != nil {
			return nil, err
		}
		c.Rerank = &Rerank{
			Name:        "rerank",
			BaseURL:     strings.TrimRight(strings.TrimSuffix(strings.TrimRight(u, "/"), "/v2/rerank"), "/"),
			Model:       os.Getenv("RERANK_MODEL"),
			APIKey:      os.Getenv("RERANK_API_KEY"),
			MaxAttempts: attempts,
		}
	}
	return c, nil
}

// OpenAI is an OpenAI-API endpoint at base (".../v1"), authorized with key
// when there is one.
func OpenAI(base, key string) API {
	a := API{
		Name:        "openai",
		URL:         func(op, _ string) string { return base + "/" + op },
		ModelInBody: true,
	}
	if key != "" {
		a.Authorize = func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) }
	}
	return a
}

// DefaultRerankAttempts is the total number of rerank attempts (initial +
// retries) on retryable failures. Package rerank retries once at most, so
// any value above 1 allows that retry and 1 turns it off.
const DefaultRerankAttempts = 6

// MaxAttempts reads a rerank attempt count from env, DefaultRerankAttempts
// when unset.
func MaxAttempts(env string) (uint, error) {
	v := strings.TrimSpace(os.Getenv(env))
	if v == "" {
		return DefaultRerankAttempts, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s=%q: want a positive number", env, v)
	}
	return uint(n), nil
}

// optionalPositive reads a positive number from env, 0 when it is unset.
func optionalPositive(env string) (int, error) {
	v := strings.TrimSpace(os.Getenv(env))
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s=%q: want a positive number", env, v)
	}
	return n, nil
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// SetForTest replaces the configuration for one test; the returned function
// forgets it, so the next Load reads afresh. Tests only.
func SetForTest(c *Config) func() {
	once = sync.Once{}
	once.Do(func() { loaded, err = c, nil })
	return func() {
		once = sync.Once{}
		loaded, err = nil, nil
	}
}

// StatusError is a model API's answer other than 200. Its message is the one
// the chat and embedding clients have always returned ("chat API returned
// 404: ..."), so the startup check (package modelcheck) can tell a rejected
// key from a missing model without parsing it.
type StatusError struct {
	// Kind is "chat" or "embedding".
	Kind   string
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s API returned %d: %s", e.Kind, e.Status, e.Body)
}

// System is the gen_ai.system trace attribute for chat calls: the configured
// chat API's name with "-" as "_" ("openai", "azure_openai").
func System() string {
	c, err := Load()
	if err != nil || c == nil || c.Chat.Name == "" {
		return "openai"
	}
	return strings.ReplaceAll(c.Chat.Name, "-", "_")
}
