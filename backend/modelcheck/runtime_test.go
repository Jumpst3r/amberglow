package modelcheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/llm"
)

func runtimeConfig() *aiprovider.Config {
	return &aiprovider.Config{HeavyModel: "qwen3:8b", LightModel: "qwen3:8b", EmbeddingModel: "nomic-embed-text"}
}

func TestReadRuntimeDescribesTheLoadedModels(t *testing.T) {
	f := &fakeOllama{loaded: []map[string]any{
		{
			"name": "qwen3:8b", "model": "qwen3:8b", "size": 6_000_000_000, "size_vram": 3_000_000_000,
			"expires_at": "2026-12-15T10:05:00Z", "context_length": 32768,
			"details": map[string]any{"family": "qwen3", "parameter_size": "8.2B", "quantization_level": "Q4_K_M"},
		},
		{"name": "nomic-embed-text:latest", "model": "nomic-embed-text:latest", "size": 600_000_000, "size_vram": 600_000_000},
		{"name": "llama3.2:3b", "size": 3_000_000_000, "size_vram": 0},
	}}
	srv := f.server(t)
	d := Deps{Config: runtimeConfig(), ChatBase: srv.URL + "/v1", HTTP: srv.Client()}

	speeds := []llm.SpeedSample{
		{Model: "qwen3:8b", TokensPerSecond: 30, FirstTokenMs: 800},
		{Model: "other", TokensPerSecond: 99},
		{Model: "qwen3:8b", TokensPerSecond: 20, FirstTokenMs: 5000},
		{Model: "qwen3:8b", TokensPerSecond: 0}, // too short to time
	}
	rt := readRuntime(context.Background(), d, false, speeds)

	if !rt.Ollama || !rt.Reachable || rt.Version != "0.12.3" || rt.ChatModel != "qwen3:8b" {
		t.Fatalf("runtime = %+v", rt)
	}
	if len(rt.Loaded) != 3 {
		t.Fatalf("loaded %d models, want 3", len(rt.Loaded))
	}
	chat, emb, other := rt.Loaded[0], rt.Loaded[1], rt.Loaded[2]
	if chat.Role != "chat" || chat.GPUPercent != 50 || chat.ContextLength != 32768 ||
		chat.ParameterSize != "8.2B" || chat.Quantization != "Q4_K_M" || chat.Family != "qwen3" {
		t.Errorf("chat model = %+v", chat)
	}
	if chat.ExpiresAt == nil || !chat.ExpiresAt.Equal(time.Date(2026, 12, 15, 10, 5, 0, 0, time.UTC)) {
		t.Errorf("chat model expires_at = %v", chat.ExpiresAt)
	}
	// "nomic-embed-text" is configured without a tag; Ollama lists :latest.
	if emb.Role != "embedding" || emb.GPUPercent != 100 {
		t.Errorf("embedding model = %+v", emb)
	}
	if other.Role != "" || other.GPUPercent != 0 || other.ExpiresAt != nil {
		t.Errorf("unrelated model = %+v", other)
	}

	if rt.Speed == nil || rt.Speed.Model != "qwen3:8b" || rt.Speed.TokensPerSecond != 25 ||
		rt.Speed.Samples != 2 || rt.Speed.FirstTokenMs != 800 {
		t.Errorf("speed = %+v, want qwen3:8b at 25 tok/s over 2 samples, latest first token 800ms", rt.Speed)
	}
}

func TestReadRuntimeLeavesOtherServersAlone(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	d := Deps{Config: runtimeConfig(), ChatBase: srv.URL + "/v1", HTTP: srv.Client()}

	rt := readRuntime(context.Background(), d, false, []llm.SpeedSample{{Model: "qwen3:8b", TokensPerSecond: 30}})
	if rt.Ollama || rt.Reachable || rt.Speed != nil || len(rt.Loaded) != 0 {
		t.Errorf("runtime = %+v, want nothing for a server that is not Ollama", rt)
	}

	// A server that has answered as Ollama before and now does not is down.
	rt = readRuntime(context.Background(), d, true, nil)
	if !rt.Ollama || rt.Reachable || rt.ChatModel != "qwen3:8b" {
		t.Errorf("runtime = %+v, want an unreachable Ollama", rt)
	}
}

func TestCurrentRuntimeWithoutAnEnvSetup(t *testing.T) {
	mu.Lock()
	prev := deps
	deps = nil
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); deps = prev; mu.Unlock() })

	if rt := CurrentRuntime(context.Background()); rt.Ollama || rt.Loaded == nil {
		t.Errorf("runtime = %+v, want not Ollama with an empty list", rt)
	}
}

func TestGPUPercent(t *testing.T) {
	for _, c := range []struct {
		vram, size int64
		want       int
	}{
		{0, 0, 0}, {0, 100, 0}, {100, 100, 100}, {999, 1000, 99}, {480, 1000, 48}, {200, 100, 100},
	} {
		if got := gpuPercent(c.vram, c.size); got != c.want {
			t.Errorf("gpuPercent(%d, %d) = %d, want %d", c.vram, c.size, got, c.want)
		}
	}
}

func TestRecentSpeedFallsBackToTheLatestModel(t *testing.T) {
	if s := recentSpeed(nil, "qwen3:8b"); s != nil {
		t.Errorf("speed = %+v, want none", s)
	}
	s := recentSpeed([]llm.SpeedSample{{Model: "llama3.1", FirstTokenMs: 300}}, "qwen3:8b")
	if s == nil || s.Model != "llama3.1" || s.Samples != 0 || s.TokensPerSecond != 0 || s.FirstTokenMs != 300 {
		t.Errorf("speed = %+v", s)
	}
}
