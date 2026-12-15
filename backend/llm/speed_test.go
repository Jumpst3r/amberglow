package llm

import (
	"context"
	"io"
	"math"
	"net/http"
	"testing"
	"time"
)

func resetSpeeds() {
	speedMu.Lock()
	speedLog = nil
	speedMu.Unlock()
}

// fakeClock returns the times it is given, one per call.
func fakeClock(t *testing.T, at ...time.Duration) func() time.Time {
	base := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	i := 0
	return func() time.Time {
		if i >= len(at) {
			t.Fatalf("clock read %d times, want %d", i+1, len(at))
		}
		d := at[i]
		i++
		return base.Add(d)
	}
}

func TestStreamTimerTimesTheTokensAfterTheFirst(t *testing.T) {
	// Sent at 0, first chunk at 1.5s, last at 3.5s: 41 tokens, 40 of them
	// in the last 2s.
	tm := newStreamTimer(fakeClock(t, 0, 1500*time.Millisecond, 2*time.Second, 3500*time.Millisecond))
	tm.chunk()
	tm.chunk()
	tm.chunk()
	s, ok := tm.sample("qwen3:8b", 41)
	if !ok {
		t.Fatal("no sample")
	}
	if s.FirstTokenMs != 1500 {
		t.Errorf("FirstTokenMs = %d, want 1500", s.FirstTokenMs)
	}
	if math.Abs(s.TokensPerSecond-20) > 1e-9 {
		t.Errorf("TokensPerSecond = %v, want 20", s.TokensPerSecond)
	}
	if s.Model != "qwen3:8b" || s.CompletionTokens != 41 {
		t.Errorf("sample = %+v", s)
	}
}

func TestStreamTimerLeavesShortCompletionsUntimed(t *testing.T) {
	tm := newStreamTimer(fakeClock(t, 0, time.Second, 2*time.Second))
	tm.chunk()
	tm.chunk()
	s, ok := tm.sample("m", minTimedTokens-1)
	if !ok || s.TokensPerSecond != 0 || s.FirstTokenMs != 1000 {
		t.Errorf("sample = %+v, %v; want untimed rate, first token at 1000ms", s, ok)
	}

	// No chunk carried the completion: nothing to report.
	if _, ok := newStreamTimer(fakeClock(t, 0)).sample("m", 0); ok {
		t.Error("a stream without chunks gave a sample")
	}
}

func TestStreamTimerRestartForgetsTheRefusedRequest(t *testing.T) {
	tm := newStreamTimer(fakeClock(t, 0, 5*time.Second, 6*time.Second, 7*time.Second))
	tm.restart() // the request is sent again at 5s
	tm.chunk()
	tm.chunk()
	s, _ := tm.sample("m", 11)
	if s.FirstTokenMs != 1000 || math.Abs(s.TokensPerSecond-10) > 1e-9 {
		t.Errorf("sample = %+v, want first token at 1000ms and 10 tok/s", s)
	}
}

func TestRecentSpeedsKeepsTheNewest(t *testing.T) {
	resetSpeeds()
	t.Cleanup(resetSpeeds)
	for i := range speedSamples + 3 {
		recordSpeed(SpeedSample{CompletionTokens: i})
	}
	got := RecentSpeeds()
	if len(got) != speedSamples {
		t.Fatalf("kept %d samples, want %d", len(got), speedSamples)
	}
	if got[0].CompletionTokens != speedSamples+2 || got[len(got)-1].CompletionTokens != 3 {
		t.Errorf("newest %d, oldest %d; want %d and 3", got[0].CompletionTokens, got[len(got)-1].CompletionTokens, speedSamples+2)
	}
}

func TestStreamedCompletionRecordsItsSpeed(t *testing.T) {
	resetSpeeds()
	t.Cleanup(resetSpeeds)
	newTestServer(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		// Thinking first, in chunks without content, then the answer, then
		// the usage in a chunk of its own, as Ollama sends it.
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning\":\"hmm\"}}]}\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":12}}\n")
		_, _ = io.WriteString(w, "data: [DONE]\n")
	})
	deltaCh, usageCh := chatCompletionStreamWithDeployment(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, "qwen3:8b")
	for d := range deltaCh {
		if d.Err != nil {
			t.Fatalf("stream error: %v", d.Err)
		}
	}
	<-usageCh

	got := RecentSpeeds()
	if len(got) != 1 {
		t.Fatalf("recorded %d samples, want 1", len(got))
	}
	if got[0].Model != "qwen3:8b" || got[0].CompletionTokens != 12 || got[0].FirstTokenMs < 0 {
		t.Errorf("sample = %+v", got[0])
	}
}
