package llm

import "sync/atomic"

// Tuning for a local model server (Ollama).
//
// Hosted APIs read reasoning_effort as a budget: "minimal" is next to no
// reasoning. Ollama reads it as a switch for models that only think on or
// off: "none" turns thinking off and any other value turns it on in full, so
// the answer's "minimal" set a local reasoning model thinking for thousands
// of tokens before its first visible one, at the speed of the user's own
// hardware. And with no output limit, a model that loses its way generates
// until the context window is full, minutes on a consumer GPU.
//
// Both are corrected here, only once the startup check has seen that the
// chat API is Ollama (SetOllama); requests to any other API are unchanged.

var ollamaChat atomic.Bool

// SetOllama records whether the chat API is Ollama.
func SetOllama(on bool) { ollamaChat.Store(on) }

// IsOllama reports whether the chat API is known to be Ollama.
func IsOllama() bool { return ollamaChat.Load() }

// localEffort is the reasoning_effort to send to the chat API in place of
// effort.
func localEffort(effort string) string {
	if effort == "minimal" && IsOllama() {
		return "none"
	}
	return effort
}

// Output limits on a local server. A completion is allowed a quarter of the
// context window, within these bounds: an answer runs to a few thousand
// tokens at most, so the cap is only reached by a model that thinks or
// repeats itself without end, and stopping it there turns minutes of waiting
// into a cut-off answer.
const (
	localMaxTokensMin     = 2048
	localMaxTokensMax     = 8192
	localMaxTokensUnknown = 8192
)

// localMaxTokens is the max_tokens to send, 0 for none: a caller's own limit
// is kept, and only Ollama gets one by default.
func localMaxTokens(requested int) int {
	if requested > 0 || !IsOllama() {
		return requested
	}
	n := ContextTokens()
	if n <= 0 {
		return localMaxTokensUnknown
	}
	return min(max(n/4, localMaxTokensMin), localMaxTokensMax)
}
