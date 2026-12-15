package modelcheck

import (
	"context"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/llm"
)

// The runtime view: what a local Ollama is doing right now, for the model
// indicator an admin sees in the app (GET /api/admin/model-runtime).
//
// Only Ollama says which models it has loaded and where, so any other chat
// API answers {ollama: false} and the app shows nothing. GET /api/ps gives,
// per loaded model:
//
//	{"name", "model", "size", "size_vram", "expires_at", "context_length",
//	 "details": {"family", "parameter_size", "quantization_level"}}
//
// size_vram/size is the share of the model on the GPU, which `ollama ps`
// shows as "100% GPU" or "48%/52% CPU/GPU": the usual reason a local model is
// slow. Ollama has no endpoint for the hardware itself.

// runtimeTTL is how long one reading of Ollama serves: every admin tab polls,
// and the answer changes only when a model loads or unloads.
const runtimeTTL = 5 * time.Second

// runtimeTimeout bounds one reading: an indicator should not wait on a busy
// server.
const runtimeTimeout = 3 * time.Second

// RuntimeModel is one model Ollama has loaded.
type RuntimeModel struct {
	Name string `json:"name"`
	// Role is what the app uses it for: "chat", "light", "embedding", or ""
	// for a model loaded by something else.
	Role          string `json:"role,omitempty"`
	Family        string `json:"family,omitempty"`
	ParameterSize string `json:"parameter_size,omitempty"`
	Quantization  string `json:"quantization,omitempty"`
	ContextLength int    `json:"context_length,omitempty"`
	SizeBytes     int64  `json:"size_bytes"`
	VRAMBytes     int64  `json:"vram_bytes"`
	// GPUPercent is the share of the model in GPU memory, 0-100.
	GPUPercent int `json:"gpu_percent"`
	// ExpiresAt is when Ollama unloads it if unused (keep_alive).
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// Speed is how fast the answer model has been generating lately, timed by
// package llm.
type Speed struct {
	Model string `json:"model"`
	// TokensPerSecond is the mean over the recent timed completions.
	TokensPerSecond float64 `json:"tokens_per_second"`
	// FirstTokenMs is the latest completion's wait for its first token.
	FirstTokenMs int64     `json:"first_token_ms"`
	Samples      int       `json:"samples"`
	LastAt       time.Time `json:"last_at"`
}

// Runtime is the chat API's state as Ollama reports it.
type Runtime struct {
	// Ollama is false when the chat API is not Ollama: nothing else is set.
	Ollama bool `json:"ollama"`
	// Reachable is false when Ollama did not answer this time.
	Reachable bool   `json:"reachable"`
	Version   string `json:"version,omitempty"`
	// ChatModel is the configured answer model (LLM_MODEL).
	ChatModel string         `json:"chat_model,omitempty"`
	Loaded    []RuntimeModel `json:"loaded"`
	Speed     *Speed         `json:"speed,omitempty"`
}

var (
	runtimeMu   sync.Mutex
	runtimeAt   time.Time
	runtimeLast Runtime
	// seenOllama is set once the chat API has said it is Ollama, so a server
	// that stops answering shows as unreachable rather than as no Ollama.
	seenOllama bool
)

// CurrentRuntime reads Ollama's state, at most once per runtimeTTL.
func CurrentRuntime(ctx context.Context) Runtime {
	mu.Lock()
	d := deps
	mu.Unlock()
	if d == nil {
		// A deployment's own model setup, or none: not a local Ollama.
		return Runtime{Loaded: []RuntimeModel{}}
	}

	runtimeMu.Lock()
	defer runtimeMu.Unlock()
	if !runtimeAt.IsZero() && time.Since(runtimeAt) < runtimeTTL {
		return runtimeLast
	}
	ctx, cancel := context.WithTimeout(ctx, runtimeTimeout)
	defer cancel()
	rt := readRuntime(ctx, *d, seenOllama, llm.RecentSpeeds())
	seenOllama = seenOllama || rt.Reachable
	runtimeAt, runtimeLast = time.Now(), rt
	return rt
}

// readRuntime asks Ollama at d.ChatBase what it has loaded. known says the
// server has answered as Ollama before.
func readRuntime(ctx context.Context, d Deps, known bool, speeds []llm.SpeedSample) Runtime {
	rt := Runtime{Loaded: []RuntimeModel{}}
	if d.HTTP == nil || d.ChatBase == "" || d.Config == nil {
		return rt
	}
	root := ollamaRoot(d.ChatBase)

	var v struct {
		Version string `json:"version"`
	}
	if err := ollamaCall(ctx, d.HTTP, http.MethodGet, root+"/api/version", nil, &v); err != nil || v.Version == "" {
		if known {
			rt.Ollama, rt.ChatModel = true, d.Config.HeavyModel
		}
		return rt
	}
	rt.Ollama, rt.Reachable, rt.Version, rt.ChatModel = true, true, v.Version, d.Config.HeavyModel
	rt.Speed = recentSpeed(speeds, d.Config.HeavyModel)

	var ps struct {
		Models []struct {
			Name          string    `json:"name"`
			Model         string    `json:"model"`
			Size          int64     `json:"size"`
			SizeVRAM      int64     `json:"size_vram"`
			ExpiresAt     time.Time `json:"expires_at"`
			ContextLength int       `json:"context_length"`
			Details       struct {
				Family            string `json:"family"`
				ParameterSize     string `json:"parameter_size"`
				QuantizationLevel string `json:"quantization_level"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := ollamaCall(ctx, d.HTTP, http.MethodGet, root+"/api/ps", nil, &ps); err != nil {
		rt.Reachable = false
		return rt
	}
	roles := map[string]string{}
	// Later roles win, so a light model that is also the answer model is
	// shown as the answer model.
	for _, r := range [...]struct{ model, role string }{
		{d.Config.EmbeddingModel, "embedding"},
		{d.Config.LightModel, "light"},
		{d.Config.HeavyModel, "chat"},
	} {
		if t := ollamaTag(r.model); t != "" {
			roles[t] = r.role
		}
	}
	for _, m := range ps.Models {
		name := m.Name
		if name == "" {
			name = m.Model
		}
		rm := RuntimeModel{
			Name:          name,
			Role:          roles[ollamaTag(name)],
			Family:        m.Details.Family,
			ParameterSize: m.Details.ParameterSize,
			Quantization:  m.Details.QuantizationLevel,
			ContextLength: m.ContextLength,
			SizeBytes:     m.Size,
			VRAMBytes:     m.SizeVRAM,
			GPUPercent:    gpuPercent(m.SizeVRAM, m.Size),
		}
		if rm.Role == "" {
			rm.Role = roles[ollamaTag(m.Model)]
		}
		if !m.ExpiresAt.IsZero() {
			at := m.ExpiresAt.UTC()
			rm.ExpiresAt = &at
		}
		rt.Loaded = append(rt.Loaded, rm)
	}
	return rt
}

// gpuPercent is the share of size in VRAM, rounded down so that a model
// partly on the CPU never shows as 100%.
func gpuPercent(vram, size int64) int {
	if size <= 0 || vram <= 0 {
		return 0
	}
	return int(min(100, math.Floor(float64(vram)*100/float64(size))))
}

// recentSpeed sums up the timed completions of the answer model, or of
// whichever model streamed last when the answer model has not.
func recentSpeed(speeds []llm.SpeedSample, chatModel string) *Speed {
	model := ""
	want := ollamaTag(chatModel)
	for _, s := range speeds {
		if ollamaTag(s.Model) == want {
			model = s.Model
			break
		}
	}
	if model == "" && len(speeds) > 0 {
		model = speeds[0].Model
	}
	var out *Speed
	var sum float64
	for _, s := range speeds { // newest first
		if s.Model != model {
			continue
		}
		if out == nil {
			out = &Speed{Model: s.Model, FirstTokenMs: s.FirstTokenMs, LastAt: s.At}
		}
		if s.TokensPerSecond > 0 {
			sum += s.TokensPerSecond
			out.Samples++
		}
	}
	if out != nil && out.Samples > 0 {
		out.TokensPerSecond = math.Round(sum/float64(out.Samples)*10) / 10
	}
	return out
}
