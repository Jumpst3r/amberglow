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
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.LightModel != "llama3.1" || c.Chat.URL("chat/completions", "x") != "http://ollama:11434/v1/chat/completions" ||
		!c.Chat.ModelInBody || c.Chat.Authorize != nil {
		t.Errorf("chat config = %+v", c)
	}
	if c.Embeddings.URL("embeddings", "x") != "http://ollama:11434/v1/embeddings" || c.EmbeddingDimensions != 3072 {
		t.Errorf("embeddings default to the chat server and 3072 dimensions")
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
