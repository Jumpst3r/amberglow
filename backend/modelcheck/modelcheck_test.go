package modelcheck

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/llm"
)

// fakeOllama serves Ollama's own API: version, the loaded models and show.
type fakeOllama struct {
	loaded  []map[string]any // /api/ps models
	show    map[string]any   // /api/show answer; nil for 404
	showFor []string         // models /api/show was asked about
}

func (f *fakeOllama) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "0.12.3"})
		case "/api/ps":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": f.loaded})
		case "/api/show":
			var req struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.showFor = append(f.showFor, req.Model)
			if f.show == nil {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"model not found"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(f.show)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// healthyDeps answers every model call; base is the chat and embedding API.
func healthyDeps(base string, cfg *aiprovider.Config) (Deps, *[]string) {
	var pinged []string
	return Deps{
		Config:         cfg,
		ChatBase:       base,
		EmbeddingBase:  base,
		ProbeEmbedding: func(context.Context) (int, error) { return 768, nil },
		CollectionSize: func(context.Context) (int, bool, error) { return 768, true, nil },
		PingChat: func(_ context.Context, tier string) error {
			pinged = append(pinged, tier)
			return nil
		},
		HTTP: http.DefaultClient,
	}, &pinged
}

func ollamaConfig(heavy, light string) *aiprovider.Config {
	return &aiprovider.Config{HeavyModel: heavy, LightModel: light, EmbeddingModel: "nomic-embed-text"}
}

func messages(r Result) string {
	var b strings.Builder
	for _, p := range r.Problems {
		b.WriteString(p.Component + ": " + p.Message + "\n")
	}
	return b.String()
}

func TestCheckReadsOllamaContextAndWarnsWhenSmall(t *testing.T) {
	f := &fakeOllama{loaded: []map[string]any{
		{"name": "nomic-embed-text:latest", "model": "nomic-embed-text:latest", "context_length": 2048},
		{"name": "qwen3:8b", "model": "qwen3:8b", "context_length": 4096},
	}}
	srv := f.server(t)
	d, pinged := healthyDeps(srv.URL+"/v1", ollamaConfig("qwen3:8b", "llama3.2:3b"))

	r := Check(context.Background(), d)

	if r.DetectedContextTokens != 4096 {
		t.Errorf("detected context = %d, want 4096", r.DetectedContextTokens)
	}
	if got := strings.Join(*pinged, ","); got != "heavy,light" {
		t.Errorf("pinged %q, want heavy,light", got)
	}
	want := "Ollama runs qwen3:8b with a 4096-token context; answers need at least 24576 (32768 is better)."
	if len(r.Problems) != 1 || r.Problems[0].Component != "context" || !strings.Contains(r.Problems[0].Message, want) ||
		!strings.Contains(r.Problems[0].Message, "See README: Local models") {
		t.Errorf("problems:\n%s\nwant one context problem saying %q", messages(r), want)
	}
}

func TestCheckPassesWithALargeOllamaContext(t *testing.T) {
	f := &fakeOllama{loaded: []map[string]any{{"name": "llama3.1:latest", "model": "llama3.1:latest", "context_length": 32768}}}
	srv := f.server(t)
	d, pinged := healthyDeps(srv.URL+"/v1", ollamaConfig("llama3.1", "llama3.1"))

	r := Check(context.Background(), d)
	if len(r.Problems) != 0 {
		t.Errorf("problems:\n%s", messages(r))
	}
	if r.DetectedContextTokens != 32768 {
		t.Errorf("detected context = %d, want 32768 (llama3.1 is llama3.1:latest)", r.DetectedContextTokens)
	}
	if len(*pinged) != 1 {
		t.Errorf("pinged %v: the light model is the heavy one, so once", *pinged)
	}
}

func TestOllamaContextLengthFallbacks(t *testing.T) {
	ctx := context.Background()

	// Not loaded: the window /api/show says it would load with.
	f := &fakeOllama{show: map[string]any{"parameters": "num_ctx 8192", "serving_context_length": 16384}}
	srv := f.server(t)
	if got := ollamaContextLength(ctx, http.DefaultClient, srv.URL+"/v1", "mistral"); got != 16384 {
		t.Errorf("serving_context_length: got %d, want 16384", got)
	}
	if len(f.showFor) != 1 || f.showFor[0] != "mistral" {
		t.Errorf("/api/show asked about %v, want mistral", f.showFor)
	}

	// An older Ollama: the Modelfile's num_ctx.
	f.show = map[string]any{"parameters": "stop                           \"<|eot_id|>\"\nnum_ctx                        12288\ntemperature 0.6"}
	if got := ollamaContextLength(ctx, http.DefaultClient, srv.URL+"/v1", "mistral"); got != 12288 {
		t.Errorf("num_ctx parameter: got %d, want 12288", got)
	}

	// Nothing said: unknown.
	f.show = map[string]any{"parameters": "temperature 0.6"}
	if got := ollamaContextLength(ctx, http.DefaultClient, srv.URL+"/v1", "mistral"); got != 0 {
		t.Errorf("no window: got %d, want 0", got)
	}
}

func TestCheckLeavesOtherServersAlone(t *testing.T) {
	var native int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			native++
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	d, _ := healthyDeps(srv.URL+"/v1", &aiprovider.Config{HeavyModel: "gpt-4.1", LightModel: "gpt-4.1-mini", EmbeddingModel: "text-embedding-3-large"})

	r := Check(context.Background(), d)
	if len(r.Problems) != 0 || r.DetectedContextTokens != 0 {
		t.Errorf("problems:\n%s detected %d", messages(r), r.DetectedContextTokens)
	}
	if native != 1 {
		t.Errorf("%d calls to /api/*, want only the version probe", native)
	}
}

func TestCheckEmbeddingSizes(t *testing.T) {
	cases := []struct {
		name       string
		configured int
		index      int // 0: no index yet
		want       string
	}{
		{name: "index from another model", index: 3072, want: "returns 768-dimensional vectors, but the search index holds 3072-dimensional ones"},
		{name: "configured size wrong for a new index", configured: 3072, want: "EMBEDDING_DIMENSIONS is 3072, but the embedding model nomic-embed-text returns 768-dimensional vectors"},
		{name: "nothing configured, new index", want: ""},
		{name: "matching index", configured: 768, index: 768, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ollamaConfig("m", "m")
			cfg.EmbeddingDimensions = tc.configured
			d, _ := healthyDeps("", cfg)
			d.CollectionSize = func(context.Context) (int, bool, error) { return tc.index, tc.index > 0, nil }
			r := Check(context.Background(), d)
			if tc.want == "" {
				if len(r.Problems) != 0 {
					t.Errorf("problems:\n%s", messages(r))
				}
				return
			}
			if len(r.Problems) != 1 || !strings.Contains(r.Problems[0].Message, tc.want) {
				t.Errorf("problems:\n%s\nwant %q", messages(r), tc.want)
			}
		})
	}
}

func TestCheckSkipsContextWhenTheModelDoesNotAnswer(t *testing.T) {
	f := &fakeOllama{loaded: []map[string]any{{"name": "llama3.1:latest", "context_length": 4096}}}
	srv := f.server(t)
	d, _ := healthyDeps(srv.URL+"/v1", ollamaConfig("llama3.1", "llama3.1"))
	d.PingChat = func(context.Context, string) error {
		return &aiprovider.StatusError{Kind: "chat", Status: 404, Body: `{"error":{"message":"model \"llama3.1\" not found, try pulling it first","type":"api_error"}}`}
	}

	r := Check(context.Background(), d)
	if r.DetectedContextTokens != 0 {
		t.Errorf("detected context = %d for a model that is not there", r.DetectedContextTokens)
	}
	if len(r.Problems) != 1 || r.Problems[0].Message != "Ollama has no model llama3.1: run `ollama pull llama3.1`." {
		t.Errorf("problems:\n%s", messages(r))
	}
}

func TestDescribeMessages(t *testing.T) {
	openai := target{what: "chat model", kind: "chat", model: "gpt-4.1", modelEnv: "LLM_MODEL",
		base: "https://api.openai.com/v1", baseEnv: "OPENAI_BASE_URL", keyEnv: "OPENAI_API_KEY", hasKey: true}
	ollama := target{what: "chat model", kind: "chat", model: "llama3.1", modelEnv: "LLM_MODEL",
		base: "http://host.docker.internal:11434/v1", baseEnv: "OPENAI_BASE_URL", keyEnv: "OPENAI_API_KEY", ollama: true}
	vllm := target{what: "embedding model", kind: "embedding", model: "bge-m3", modelEnv: "EMBEDDING_MODEL",
		base: "http://vllm:8000/v1", baseEnv: "EMBEDDING_BASE_URL", keyEnv: "EMBEDDING_API_KEY", hasKey: true}
	refused := &url.Error{Op: "Post", URL: "http://host.docker.internal:11434/v1/chat/completions", Err: errors.New("dial tcp: connect: connection refused")}

	noKey := openai
	noKey.hasKey = false
	local := ollama
	local.base = "http://localhost:11434/v1"
	derived := ollama
	derived.model = "amberglow-llama3.1:8b"

	cases := []struct {
		name string
		t    target
		err  error
		want string
	}{
		{"401 from OpenAI", openai, &aiprovider.StatusError{Kind: "chat", Status: 401, Body: `{"error":{"message":"Incorrect API key provided"}}`},
			"OpenAI rejected the API key (401). Check OPENAI_API_KEY."},
		{"401 without a key", noKey, &aiprovider.StatusError{Kind: "chat", Status: 401, Body: `{}`},
			"OpenAI wants an API key (401): set OPENAI_API_KEY."},
		{"model missing on Ollama", ollama, &aiprovider.StatusError{Kind: "chat", Status: 404, Body: `{"error":{"message":"model \"llama3.1\" not found, try pulling it first"}}`},
			"Ollama has no model llama3.1: run `ollama pull llama3.1`."},
		{"copy with a larger context missing on Ollama", derived, &aiprovider.StatusError{Kind: "chat", Status: 404, Body: `{"error":{"message":"model \"amberglow-llama3.1:8b\" not found, try pulling it first"}}`},
			"Ollama has no model amberglow-llama3.1:8b, the copy of llama3.1:8b with a larger context window: run scripts/pick-local-model.sh"},
		{"model missing on OpenAI", openai, &aiprovider.StatusError{Kind: "chat", Status: 404, Body: `{"error":{"message":"The model ` + "`gpt-4.1x`" + ` does not exist or you do not have access to it.","code":"model_not_found"}}`},
			"OpenAI has no model gpt-4.1"},
		{"wrong path", vllm, &aiprovider.StatusError{Kind: "embedding", Status: 404, Body: `404 page not found`},
			"The embedding API at http://vllm:8000/v1 has no /embeddings endpoint (404): check EMBEDDING_BASE_URL"},
		{"Ollama not running", ollama, refused,
			"Ollama isn't reachable at http://host.docker.internal:11434 — is it running?"},
		{"Ollama on localhost from Docker", local, refused,
			"If Amberglow runs in Docker, localhost is the container itself: set OPENAI_BASE_URL to http://host.docker.internal:11434/v1."},
		{"other server unreachable", vllm, &url.Error{Op: "Post", URL: "http://vllm:8000/v1/embeddings", Err: errors.New("dial tcp: lookup vllm: no such host")},
			"Can't reach the embedding API at http://vllm:8000/v1 (dial tcp: lookup vllm: no such host). Check EMBEDDING_BASE_URL."},
		{"timeout", ollama, context.DeadlineExceeded,
			"The chat model llama3.1 at http://host.docker.internal:11434/v1 didn't answer in time."},
		{"server error", vllm, &aiprovider.StatusError{Kind: "embedding", Status: 500, Body: `{"error":{"message":"CUDA out of memory"}}`},
			"The embedding model bge-m3 at http://vllm:8000/v1 failed (500): CUDA out of memory"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := describe(tc.t, tc.err); !strings.Contains(got, tc.want) {
				t.Errorf("describe = %q\nwant it to contain %q", got, tc.want)
			}
		})
	}
}

func TestDescribeARealConnectionFailure(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL + "/v1"
	srv.Close()
	_, err := http.Post(base+"/chat/completions", "application/json", nil)
	if err == nil {
		t.Fatal("closed server answered")
	}
	got := describe(target{what: "chat model", kind: "chat", model: "m", base: base, baseEnv: "OPENAI_BASE_URL"}, err)
	if !strings.HasPrefix(got, "Can't reach the chat API at "+base) {
		t.Errorf("describe = %q", got)
	}
}

func TestContextProblems(t *testing.T) {
	cases := []struct {
		configured, detected int
		want                 []string
	}{
		{0, 0, nil},
		{0, 32768, nil},
		{32768, 0, nil},
		{0, 4096, []string{"Ollama runs m with a 4096-token context"}},
		{8192, 0, []string{"LLM_CONTEXT_TOKENS is 8192; answers need at least 24576 tokens of context (32768 is better)"}},
		{32768, 8192, []string{"Ollama runs m with a 8192-token context"}},
		{65536, 32768, []string{"lower LLM_CONTEXT_TOKENS to 32768"}},
	}
	for _, tc := range cases {
		got := contextProblems(tc.configured, tc.detected, "m")
		if len(got) != len(tc.want) {
			t.Errorf("configured %d, detected %d: %q, want %d problems", tc.configured, tc.detected, got, len(tc.want))
			continue
		}
		for i, w := range tc.want {
			if !strings.Contains(got[i], w) {
				t.Errorf("configured %d, detected %d: %q lacks %q", tc.configured, tc.detected, got[i], w)
			}
		}
	}
}

func TestOllamaTag(t *testing.T) {
	for in, want := range map[string]string{
		"llama3.1":                     "llama3.1:latest",
		"qwen3:8b":                     "qwen3:8b",
		"hf.co/bartowski/Llama:Q4_K_M": "hf.co/bartowski/Llama:Q4_K_M",
		"registry:5000/team/model":     "registry:5000/team/model:latest",
	} {
		if got := ollamaTag(in); got != want {
			t.Errorf("ollamaTag(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRunStoresTheOutcome(t *testing.T) {
	t.Cleanup(func() {
		llm.SetDetectedContextTokens(0)
		mu.Lock()
		current = Status{OK: true, Problems: []Problem{}}
		mu.Unlock()
	})
	f := &fakeOllama{loaded: []map[string]any{{"name": "llama3.1:latest", "context_length": 8192}}}
	srv := f.server(t)
	d, _ := healthyDeps(srv.URL+"/v1", ollamaConfig("llama3.1", "llama3.1"))

	st := run(context.Background(), d)
	if st.OK || st.CheckedAt == nil || len(st.Problems) != 1 || st.ContextTokens != 8192 {
		t.Errorf("status = %+v", st)
	}
	if llm.ContextTokens() != 8192 {
		t.Errorf("llm.ContextTokens() = %d, want the detected 8192", llm.ContextTokens())
	}
	if got := Current(); got.CheckedAt == nil || got.OK {
		t.Errorf("Current() = %+v, want the stored failure", got)
	}
}

func TestStartSkipsADeploymentsOwnSetup(t *testing.T) {
	prev := aiprovider.ConfigureFunc
	aiprovider.ConfigureFunc = func() (*aiprovider.Config, error) { return &aiprovider.Config{}, nil }
	t.Cleanup(func() {
		aiprovider.ConfigureFunc = prev
		mu.Lock()
		current, deps = Status{OK: true, Problems: []Problem{}}, nil
		mu.Unlock()
	})

	Start()
	st := Current()
	if !st.OK || !st.Skipped || looping.Load() {
		t.Errorf("status = %+v, looping %t; want skipped with no check running", st, looping.Load())
	}
	if got := RecheckNow(context.Background()); !got.Skipped {
		t.Errorf("RecheckNow = %+v, want the skipped status", got)
	}
}

func TestResultAddsAMessageOnce(t *testing.T) {
	var r Result
	r.add("chat", "Ollama isn't reachable")
	r.add("chat", "Ollama isn't reachable")
	r.add("embedding", "something else")
	if len(r.Problems) != 2 {
		t.Errorf("got %d problems, want 2: %+v", len(r.Problems), r.Problems)
	}
}
