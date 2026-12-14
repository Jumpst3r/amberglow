package modelcheck

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Ollama's own API sits at the same address as its OpenAI-compatible one,
// without the /v1:
//
//	GET  /api/version  {"version": "0.12.3"}: says the server is Ollama
//	GET  /api/ps       {"models": [{"name", "model", "context_length"}]}: the
//	                   loaded models and the window each runs with (0.10+)
//	POST /api/show     {"model": name} -> {"parameters": "num_ctx 8192\n...",
//	                   "serving_context_length": N}: a Modelfile's num_ctx,
//	                   and, in newer versions, the window it would load with
//
// Ollama's OpenAI-compatible endpoint cannot set num_ctx per request, so the
// window these report is the one answers get.

// ollamaRoot is base without a trailing /v1.
func ollamaRoot(base string) string {
	return strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1")
}

// isOllama reports whether the server at base says it is Ollama.
func isOllama(ctx context.Context, client *http.Client, base string) bool {
	if client == nil || base == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, ollamaTimeout)
	defer cancel()
	var v struct {
		Version string `json:"version"`
	}
	return ollamaCall(ctx, client, http.MethodGet, ollamaRoot(base)+"/api/version", nil, &v) == nil && v.Version != ""
}

// ollamaContextLength returns the context window Ollama runs model with, or 0
// when it does not say: the loaded model's context_length, else the window
// /api/show reports or the model's num_ctx parameter.
func ollamaContextLength(ctx context.Context, client *http.Client, base, model string) int {
	root := ollamaRoot(base)
	var ps struct {
		Models []struct {
			Name          string `json:"name"`
			Model         string `json:"model"`
			ContextLength int    `json:"context_length"`
		} `json:"models"`
	}
	if ollamaCall(ctx, client, http.MethodGet, root+"/api/ps", nil, &ps) == nil {
		want := ollamaTag(model)
		for _, m := range ps.Models {
			if (ollamaTag(m.Name) == want || ollamaTag(m.Model) == want) && m.ContextLength > 0 {
				return m.ContextLength
			}
		}
	}
	var show struct {
		Parameters           string `json:"parameters"`
		ServingContextLength int    `json:"serving_context_length"`
	}
	req, _ := json.Marshal(map[string]string{"model": model})
	if ollamaCall(ctx, client, http.MethodPost, root+"/api/show", req, &show) == nil {
		if show.ServingContextLength > 0 {
			return show.ServingContextLength
		}
		return numCtxParameter(show.Parameters)
	}
	return 0
}

// ollamaTag names a model as Ollama lists it: "llama3.1" is
// "llama3.1:latest".
func ollamaTag(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	// A tag follows the last colon, unless that colon is part of a
	// registry's host:port.
	if i := strings.LastIndex(name, ":"); i < 0 || strings.Contains(name[i:], "/") {
		name += ":latest"
	}
	return name
}

// numCtxParameter reads num_ctx from /api/show's parameters, one
// "name value" pair per line.
func numCtxParameter(params string) int {
	for _, line := range strings.Split(params, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "num_ctx" {
			if n, err := strconv.Atoi(f[1]); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

func ollamaCall(ctx context.Context, client *http.Client, method, url string, body []byte, out any) error {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &httpStatus{resp.StatusCode}
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

type httpStatus struct{ code int }

func (e *httpStatus) Error() string { return "status " + strconv.Itoa(e.code) }

// jsonErrorMessage reads an OpenAI-style error body: {"error": {"message":
// ...}} or, as Ollama's own API answers, {"error": "..."}.
func jsonErrorMessage(body string) string {
	var v struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal([]byte(body), &v) != nil || len(v.Error) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(v.Error, &s) == nil {
		return s
	}
	var o struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(v.Error, &o) == nil {
		return o.Message
	}
	return ""
}
