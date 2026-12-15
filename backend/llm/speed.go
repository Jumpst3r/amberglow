package llm

import (
	"sync"
	"time"
)

// Generation speed, measured on streamed completions.
//
// The OpenAI-compatible API reports how many tokens a completion took but not
// how long they took to make, so the speed is timed here: the time to the
// first chunk (the prompt read, and on Ollama a model load) and the rate of
// the tokens after it. That is the model server's decode speed plus a little
// network time, which on a local server is close enough to what Ollama itself
// would report.

// SpeedSample is one streamed completion's timing.
type SpeedSample struct {
	Model string `json:"model"`
	// CompletionTokens is the API's count, reasoning tokens included.
	CompletionTokens int `json:"completion_tokens"`
	// TokensPerSecond is the rate after the first token, 0 when the
	// completion was too short to time.
	TokensPerSecond float64 `json:"tokens_per_second"`
	// FirstTokenMs is the time from sending the request to its first chunk.
	FirstTokenMs int64     `json:"first_token_ms"`
	At           time.Time `json:"at"`
}

// speedSamples is how many recent completions are kept.
const speedSamples = 16

// minTimedTokens is the shortest completion whose rate is timed: over a
// handful of tokens the chunks' arrival times say more about the network
// than about the model.
const minTimedTokens = 8

var (
	speedMu  sync.Mutex
	speedLog []SpeedSample // oldest first, at most speedSamples
)

// streamTimer times one streamed completion.
type streamTimer struct {
	start, first, last time.Time
	now                func() time.Time
}

func newStreamTimer(now func() time.Time) *streamTimer {
	return &streamTimer{start: now(), now: now}
}

// restart begins timing again, for a request sent once more.
func (t *streamTimer) restart() {
	t.start, t.first, t.last = t.now(), time.Time{}, time.Time{}
}

// chunk notes a chunk that carried part of the completion.
func (t *streamTimer) chunk() {
	at := t.now()
	if t.first.IsZero() {
		t.first = at
	}
	t.last = at
}

// sample is the completion's timing, given the tokens the API counted; false
// when no chunk carried any of it.
func (t *streamTimer) sample(model string, tokens int) (SpeedSample, bool) {
	if t.first.IsZero() {
		return SpeedSample{}, false
	}
	s := SpeedSample{
		Model:            model,
		CompletionTokens: tokens,
		FirstTokenMs:     t.first.Sub(t.start).Milliseconds(),
		At:               t.last.UTC(),
	}
	// The first token arrives with the first chunk; the rest take the time
	// between it and the last.
	if d := t.last.Sub(t.first); tokens >= minTimedTokens && d > 0 {
		s.TokensPerSecond = float64(tokens-1) / d.Seconds()
	}
	return s, true
}

func recordSpeed(s SpeedSample) {
	speedMu.Lock()
	defer speedMu.Unlock()
	speedLog = append(speedLog, s)
	if len(speedLog) > speedSamples {
		speedLog = append(speedLog[:0:0], speedLog[len(speedLog)-speedSamples:]...)
	}
}

// RecentSpeeds returns the recent streamed completions' timings, newest
// first.
func RecentSpeeds() []SpeedSample {
	speedMu.Lock()
	defer speedMu.Unlock()
	out := make([]SpeedSample, len(speedLog))
	for i, s := range speedLog {
		out[len(speedLog)-1-i] = s
	}
	return out
}
