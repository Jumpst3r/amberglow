package aiprovider

import "testing"

func TestFromEnv(t *testing.T) {
	t.Setenv("LLM_MODEL", "")
	if _, err := FromEnv(); err == nil {
		t.Error("no LLM_MODEL accepted")
	}
	t.Setenv("LLM_MODEL", "llama3.1")
	t.Setenv("OPENAI_BASE_URL", "http://ollama:11434/v1/")
	t.Setenv("RERANK_URL", "https://api.cohere.com/v2/rerank")
	t.Setenv("EMBEDDING_DIMENSIONS", "")
	t.Setenv("LLM_CONTEXT_TOKENS", "")
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.LightModel != "llama3.1" || c.Chat.URL("chat/completions", "x") != "http://ollama:11434/v1/chat/completions" ||
		!c.Chat.ModelInBody || c.Chat.Authorize != nil {
		t.Errorf("chat config = %+v", c)
	}
	if c.Embeddings.URL("embeddings", "x") != "http://ollama:11434/v1/embeddings" || c.EmbeddingDimensions != 0 {
		t.Errorf("embeddings default to the chat server and detected (0) dimensions, got %d", c.EmbeddingDimensions)
	}
	if c.ContextTokens != 0 {
		t.Errorf("unset LLM_CONTEXT_TOKENS = %d, want 0 (unknown)", c.ContextTokens)
	}
	if c.Rerank == nil || c.Rerank.BaseURL != "https://api.cohere.com" || c.Rerank.MaxAttempts != DefaultRerankAttempts {
		t.Errorf("rerank = %+v", c.Rerank)
	}
	t.Setenv("RERANK_URL", "")
	t.Setenv("EMBEDDING_DIMENSIONS", "768")
	if c, _ := FromEnv(); c.Rerank != nil || c.EmbeddingDimensions != 768 {
		t.Errorf("no RERANK_URL should mean no reranker; dims %d", c.EmbeddingDimensions)
	}
}

func TestFromEnvOptionalNumbers(t *testing.T) {
	t.Setenv("LLM_MODEL", "llama3.1")
	t.Setenv("RERANK_URL", "")
	t.Setenv("EMBEDDING_DIMENSIONS", " ")
	t.Setenv("LLM_CONTEXT_TOKENS", " 32768 ")
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.EmbeddingDimensions != 0 || c.ContextTokens != 32768 {
		t.Errorf("dims %d, context %d; want 0 and 32768", c.EmbeddingDimensions, c.ContextTokens)
	}
	for _, bad := range []string{"0", "-1", "32k", "1.5"} {
		t.Setenv("LLM_CONTEXT_TOKENS", bad)
		if _, err := FromEnv(); err == nil {
			t.Errorf("LLM_CONTEXT_TOKENS=%q accepted", bad)
		}
		t.Setenv("LLM_CONTEXT_TOKENS", "")
		t.Setenv("EMBEDDING_DIMENSIONS", bad)
		if _, err := FromEnv(); err == nil {
			t.Errorf("EMBEDDING_DIMENSIONS=%q accepted", bad)
		}
		t.Setenv("EMBEDDING_DIMENSIONS", "")
	}
}

func TestStatusErrorMessage(t *testing.T) {
	err := &StatusError{Kind: "chat", Status: 404, Body: "nope"}
	if got := err.Error(); got != "chat API returned 404: nope" {
		t.Errorf("Error() = %q", got)
	}
}
