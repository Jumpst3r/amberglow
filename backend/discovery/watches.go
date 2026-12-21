package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// ── Suggested topic watches ─────────────────────────────────────────────────
//
// A reader starting a new topic often cannot name the query that would find
// its literature. The light model can, from the collection's key papers: it is
// asked for a few short search queries, which the reader edits or accepts.
// Nothing is watched until they do.

const (
	// MaxWatchSuggestions is how many queries one suggestion offers.
	MaxWatchSuggestions = 3
	// WatchQueryMin and WatchQueryMax bound a watch query, in characters.
	WatchQueryMin = 3
	WatchQueryMax = 200
)

var watchSuggestionSchema = json.RawMessage(`{
  "type": "json_schema",
  "json_schema": {
    "name": "discovery_watch_suggestions",
    "strict": true,
    "schema": {
      "type": "object",
      "properties": {
        "queries": {"type": "array", "items": {"type": "string"}}
      },
      "required": ["queries"],
      "additionalProperties": false
    }
  }
}`)

const watchSuggestionPrompt = `You help a researcher keep up with the literature on one themed reading collection.
From the collection's papers, propose short search queries (2 to 6 words each) that would find NEW work on exactly what this collection is about, in a full-text search over scholarly papers.
Each query names a specific research problem or method, not a broad field ("open-vocabulary 3D segmentation", not "computer vision").
Queries must differ from each other: cover the collection's distinct threads rather than rephrasing one.
Use the field's own terminology. No quotation marks, boolean operators, years, author names or venue names.`

// SuggestWatchQueries asks the light model for up to MaxWatchSuggestions
// search queries describing the collection, from its key papers and titles.
// It returns an error when the profile has nothing to go on.
func SuggestWatchQueries(ctx context.Context, p Profile) ([]string, error) {
	prompt := watchSuggestionInput(p)
	if prompt == "" {
		return nil, fmt.Errorf("discovery: the collection has no titles to suggest watches from")
	}
	ctx, span := tracing.Tracer().Start(ctx, "discovery.watch_suggestions", oteltrace.WithAttributes(
		attribute.String("feature", "watch_suggestions"),
	))
	defer span.End()
	content, _, err := llm.ChatCompletionWithModel(ctx, []llm.Message{
		{Role: "system", Content: watchSuggestionPrompt},
		{Role: "user", Content: prompt},
	}, "light", llm.WithResponseFormat(watchSuggestionSchema))
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("discovery: suggestion call: %w", err)
	}
	return ParseWatchSuggestions(content)
}

// watchSuggestionInput describes the collection for the suggestion prompt.
func watchSuggestionInput(p Profile) string {
	var sb strings.Builder
	for _, kp := range p.KeyPapers[:min(len(p.KeyPapers), maxKeyPapers)] {
		sb.WriteString("- " + clip(kp.Title, promptTitleLimit) + "\n")
		if a := strings.TrimSpace(kp.Abstract); a != "" {
			sb.WriteString("  abstract: " + clip(a, keyPaperAbstractLimit) + "\n")
		}
	}
	seen := map[string]bool{}
	for _, kp := range p.KeyPapers {
		seen[strings.TrimSpace(kp.Title)] = true
	}
	var more []string
	for _, t := range append(append([]string{}, p.TopTitles...), p.RecentTitles...) {
		if t = strings.TrimSpace(t); t != "" && !seen[t] {
			seen[t] = true
			more = append(more, t)
		}
	}
	for _, t := range truncateList(more, 12) {
		sb.WriteString("- " + clip(t, promptTitleLimit) + "\n")
	}
	if sb.Len() == 0 {
		return ""
	}
	name := strings.TrimSpace(p.Collection)
	if name == "" {
		name = "Unfiled papers"
	}
	head := "COLLECTION: " + name + "\n"
	if p.Field != "" {
		head += "The researcher works in: " + p.Field
		if p.Subcategory != "" {
			head += " — " + p.Subcategory
		}
		head += "\n"
	}
	return head + "\nIts papers:\n" + sb.String() +
		"\nPropose up to " + fmt.Sprint(MaxWatchSuggestions) + " search queries."
}

// ParseWatchSuggestions reads the model's answer into clean, distinct queries.
func ParseWatchSuggestions(content string) ([]string, error) {
	var raw struct {
		Queries []string `json:"queries"`
	}
	if err := json.Unmarshal([]byte(content), &raw); err != nil {
		return nil, fmt.Errorf("discovery: parsing suggestions: %w", err)
	}
	out := []string{}
	seen := map[string]bool{}
	for _, q := range raw.Queries {
		q = CleanWatchQuery(q)
		if q == "" || seen[strings.ToLower(q)] {
			continue
		}
		seen[strings.ToLower(q)] = true
		out = append(out, q)
		if len(out) == MaxWatchSuggestions {
			break
		}
	}
	return out, nil
}

// CleanWatchQuery normalises a watch query (whitespace collapsed, surrounding
// quotes dropped), returning "" when it is too short or too long to keep.
func CleanWatchQuery(q string) string {
	q = strings.Join(strings.Fields(q), " ")
	q = strings.Trim(q, "\"'“”‘’")
	q = strings.TrimSpace(q)
	if n := utf8.RuneCountInString(q); n < WatchQueryMin || n > WatchQueryMax {
		return ""
	}
	return q
}
