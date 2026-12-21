package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

const (
	// rerankWindow is how many top-scored candidates are shown to the model.
	// The deterministic pass is good at ordering by signal strength and bad at
	// judging topical fit, so the window only needs to be wide enough to
	// contain the papers worth arguing about.
	rerankWindow = 40

	// maxPicks is how many recommendations the model is asked to justify.
	maxPicks = 12

	// seedTitlesPerCandidate caps how many "builds on" titles go into the
	// prompt per candidate, keeping the prompt roughly linear in candidates.
	seedTitlesPerCandidate = 2

	// promptTitleLimit truncates long titles so one pathological entry cannot
	// dominate the context window.
	promptTitleLimit = 160

	// candidateAbstractLimit and keyPaperAbstractLimit clip abstracts in the
	// prompt. The opening of an abstract states the problem and the approach,
	// which is what fit is judged on; the results paragraph is not needed.
	// Forty candidates at this length is a few thousand tokens.
	candidateAbstractLimit = 420
	keyPaperAbstractLimit  = 360
	maxKeyPapers           = 5

	// blendLLM is how much of a picked paper's final score comes from the
	// model's own relevance rating, the rest from the deterministic score.
	// The model leads — topical fit is the judgement the deterministic pass
	// cannot make — but it is anchored, so a confident rating on a paper with
	// no real citation overlap still cannot reach the top of the feed.
	blendLLM = 0.6

	// unpickedScale demotes every paper the model did not pick. Declining a
	// paper is a verdict too, and applying the same factor to all of them keeps
	// their order among themselves exactly as the deterministic pass left it.
	unpickedScale = 0.7
)

// Profile is the description of ONE collection that the ranking prompt is
// grounded in. Every field is optional: a user who skipped onboarding still
// gets a useful ranking from the collection's own papers.
//
// It deliberately says nothing about the rest of the library. The model is
// judging fit with this collection's subject; the names and papers of
// neighbouring collections would only invite it to recommend across the
// thematic line the user drew.
type Profile struct {
	// Collection is the collection's name, which reads as its topic label.
	Collection string
	// Field and Subcategory come from onboarding and describe the researcher,
	// not another collection, so they sharpen the judgement without crossing
	// the line: e.g. "Computer Science — Machine Learning".
	Field       string
	Subcategory string
	// Venues the user follows.
	Venues []string
	// RecentTitles are the papers most recently added to *this* collection.
	RecentTitles []string
	// TopTitles are the most-cited papers in *this* collection.
	TopTitles []string
	// KeyPapers are a few of this collection's papers with their abstracts,
	// which say what the collection is about far better than titles do.
	KeyPapers []ProfilePaper
	// SavedTitles and HiddenTitles are recent recommendations the reader sent
	// to their library or hid from this collection's feed: examples of what
	// they do and do not want here.
	SavedTitles  []string
	HiddenTitles []string
}

// ProfilePaper is one of the collection's papers as the prompt describes it.
type ProfilePaper struct {
	Title    string
	Abstract string
}

// Pick is the model's verdict on a single candidate.
type Pick struct {
	// Relevance is a 0-100 rating of fit with the collection.
	Relevance int `json:"relevance"`
	// Reason is one sentence, addressed to the user, on why this paper is
	// worth their time given what the collection already holds.
	Reason string `json:"reason"`
}

// Ranking is a complete LLM pass over one collection's candidate window.
//
// It carries per-paper verdicts and the window they were made over, and nothing
// else: general commentary on where the field is heading would be ungrounded
// and compete for attention with the recommendations.
type Ranking struct {
	// Picks maps a lower-cased DOI to the model's verdict on it.
	Picks map[string]Pick `json:"picks"`
	// Window is every lower-cased DOI the model was shown, picked or not.
	// Declining a paper is a verdict too, and a cache that only remembered the
	// picks could not tell "the model saw this and passed" from "the model has
	// never seen this".
	Window []string `json:"window"`
	// Model names the model that produced the ranking.
	Model string `json:"model"`
}

// coverageFloor is how much of the current window a cached ranking must already
// have judged for the cache to be reused.
//
// Reuse depends on what the model has *seen*, not on the candidate set being
// identical. Papers leave a feed constantly (the reader hides one, imports
// one, a collaborator files one into the library), and a departure cannot
// change the model's verdict on the papers that remain. It can only pull a
// paper the model never saw up into the window from below, so that is what is
// measured. A few of those are not worth a pass; a window that has
// substantially turned over is.
const coverageFloor = 0.9

// Coverage is the fraction of the current window this ranking has already
// judged. An empty window is fully covered — there is nothing left to say
// about it.
func (r *Ranking) Coverage(items []Item) float64 {
	if r == nil {
		return 0
	}
	win := window(items)
	if len(win) == 0 {
		return 1
	}
	seen := make(map[string]struct{}, len(r.Window))
	for _, doi := range r.Window {
		seen[strings.ToLower(doi)] = struct{}{}
	}
	var n int
	for _, it := range win {
		if _, ok := seen[strings.ToLower(it.DOI)]; ok {
			n++
		}
	}
	return float64(n) / float64(len(win))
}

// Covers reports whether this ranking still speaks for the current window well
// enough to be served instead of a fresh pass.
func (r *Ranking) Covers(items []Item) bool {
	return r.Coverage(items) >= coverageFloor
}

// RerankWindow is how many of the top of a feed a ranking pass shows the
// model, for callers preparing those papers (looking up abstracts).
const RerankWindow = rerankWindow

// window is the slice of the feed shown to the model.
func window(items []Item) []Item {
	if len(items) > rerankWindow {
		return items[:rerankWindow]
	}
	return items
}

// rankingSchema constrains the model to the shape Apply expects. Candidates are
// referenced by their 1-based position in the prompt list rather than by DOI:
// a DOI echoed back by a model is a string it can get subtly wrong, an index is
// not, and it costs a fraction of the tokens.
var rankingSchema = json.RawMessage(`{
  "type": "json_schema",
  "json_schema": {
    "name": "discovery_ranking",
    "strict": true,
    "schema": {
      "type": "object",
      "properties": {
        "picks": {
          "type": "array",
          "items": {
            "type": "object",
            "properties": {
              "ref":       {"type": "integer"},
              "relevance": {"type": "integer"},
              "reason":    {"type": "string"}
            },
            "required": ["ref","relevance","reason"],
            "additionalProperties": false
          }
        }
      },
      "required": ["picks"],
      "additionalProperties": false
    }
  }
}`)

// rawRanking is the model's response before it is mapped back onto candidates.
type rawRanking struct {
	Picks []struct {
		Ref       int    `json:"ref"`
		Relevance int    `json:"relevance"`
		Reason    string `json:"reason"`
	} `json:"picks"`
}

// GenerateRanking asks the light model to rerank the top of one collection's
// feed and to write the one-line case for each paper it picks. The caller
// decides whether to use the result — on any error the deterministic feed is
// still valid, so this returns an error rather than a partial ranking.
func GenerateRanking(ctx context.Context, profile Profile, items []Item) (*Ranking, error) {
	win := window(items)
	if len(win) == 0 {
		return nil, fmt.Errorf("discovery: no candidates to rank")
	}

	messages := []llm.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: buildPrompt(profile, win)},
	}

	// A named parent span, so the call reads as the library picks in traces
	// rather than as an anonymous completion at the top level.
	ctx, span := tracing.Tracer().Start(ctx, "discovery.ranking", oteltrace.WithAttributes(
		attribute.String("feature", "library_picks"),
		attribute.Int("discovery.candidates", len(win)),
	))
	defer span.End()
	content, _, err := llm.ChatCompletionWithModel(ctx, messages, "light", llm.WithResponseFormat(rankingSchema))
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("discovery: ranking call: %w", err)
	}

	var raw rawRanking
	if err := json.Unmarshal([]byte(content), &raw); err != nil {
		return nil, fmt.Errorf("discovery: parsing ranking: %w", err)
	}

	r := &Ranking{
		Picks:  map[string]Pick{},
		Window: make([]string, 0, len(win)),
		Model:  llm.DeploymentName("light"),
	}
	for _, it := range win {
		if doi := strings.ToLower(strings.TrimSpace(it.DOI)); doi != "" {
			r.Window = append(r.Window, doi)
		}
	}
	for _, p := range raw.Picks {
		// Refs are 1-based positions in the prompt list. Anything outside it is
		// a hallucinated reference and is dropped rather than guessed at.
		if p.Ref < 1 || p.Ref > len(win) {
			continue
		}
		doi := strings.ToLower(win[p.Ref-1].DOI)
		if doi == "" {
			continue
		}
		rel := p.Relevance
		if rel < 0 {
			rel = 0
		}
		if rel > 100 {
			rel = 100
		}
		r.Picks[doi] = Pick{
			Relevance: rel,
			Reason:    strings.TrimSpace(p.Reason),
		}
	}
	return r, nil
}

const systemPrompt = `You are a research librarian looking after one themed reading collection for one researcher.
You are given papers tied to that collection that are not in the researcher's library yet, and you decide which are worth their time.
Each candidate says how it is tied: it cites the collection's papers, is cited by several of them, shares references with them, is listed as related to them, is new work by an author the researcher follows, or matches a topic the researcher asked to watch for this collection. Citing or being cited by the collection is the most direct tie; the others need a closer topical fit to rate high, and a topic-watch match needs the closest of all, since a search query is its only tie.
Judge fit with THIS collection's subject, not popularity: a paper extending exactly what the collection is about beats a famous paper from a neighbouring field.
Papers that only glance at the collection's topic belong in someone else's reading list — rate them low.
Where a candidate has an abstract, judge fit from it rather than from the title alone: a title can echo the collection's vocabulary while the work is about something else.
Each candidate lists its citation impact and venue. Use them as evidence of quality, never as a substitute for fit:
- A heavily cited paper that only glances at the collection's subject still rates low.
- Judge young papers by citations per year, not totals: a recent paper with few citations that directly extends the collection can rate high.
- A peer-reviewed venue, especially one the collection's own papers or the researcher's followed venues share, is a positive sign. A preprint is not a negative on its own, but between two equally fitting papers prefer the one with more independent validation (peer review, citations).
- Citing the collection's most famous papers is weak evidence: much of the field cites them. A candidate whose only tie is citing widely cited papers listed here needs a close topical fit to rate high; citing a lesser-known paper from the collection is a much stronger sign.
- When a reason leans on impact or venue, say so concretely (e.g. "widely cited follow-up in CVPR"), still naming the collection paper it builds on.
Every reason must be specific — name the connection to a paper listed from this collection, the followed author, or the watched topic. Never write generic praise.
Reasons are one sentence, under 30 words, no marketing language, no "this paper".
Do not comment on where the field is heading, on trends, or on the collection as a whole. Judge one paper at a time.
Only reference papers by the numbers given. Never invent papers.`

// buildPrompt renders the collection profile and the candidate window into the
// user turn. Candidates are numbered so the model can reference them by index.
func buildPrompt(p Profile, win []Item) string {
	var sb strings.Builder

	name := strings.TrimSpace(p.Collection)
	if name == "" {
		name = "Unfiled papers"
	}
	sb.WriteString("COLLECTION: " + name + "\n")
	if p.Field != "" {
		sb.WriteString("The researcher works in: " + p.Field)
		if p.Subcategory != "" {
			sb.WriteString(" — " + p.Subcategory)
		}
		sb.WriteString("\n")
	}
	if len(p.Venues) > 0 {
		sb.WriteString("Venues they follow: " + strings.Join(truncateList(p.Venues, 12), ", ") + "\n")
	}
	if len(p.KeyPapers) > 0 {
		sb.WriteString("\nWhat this collection is about, from its own papers:\n")
		for _, kp := range p.KeyPapers[:min(len(p.KeyPapers), maxKeyPapers)] {
			sb.WriteString("- " + clip(kp.Title, promptTitleLimit) + "\n")
			if a := strings.TrimSpace(kp.Abstract); a != "" {
				sb.WriteString("  abstract: " + clip(a, keyPaperAbstractLimit) + "\n")
			}
		}
	}
	if len(p.TopTitles) > 0 {
		sb.WriteString("\nMost-cited papers in this collection:\n")
		for _, t := range truncateList(p.TopTitles, 10) {
			sb.WriteString("- " + clip(t, promptTitleLimit) + "\n")
		}
	}
	if len(p.RecentTitles) > 0 {
		sb.WriteString("\nMost recently added to this collection:\n")
		for _, t := range truncateList(p.RecentTitles, 8) {
			sb.WriteString("- " + clip(t, promptTitleLimit) + "\n")
		}
	}

	if len(p.SavedTitles) > 0 {
		sb.WriteString("\nRecommendations the researcher already added to this collection (more like these):\n")
		for _, t := range p.SavedTitles {
			sb.WriteString("- " + clip(t, promptTitleLimit) + "\n")
		}
	}
	if len(p.HiddenTitles) > 0 {
		sb.WriteString("\nRecommendations the researcher dismissed as not relevant here (rate papers like these low):\n")
		for _, t := range p.HiddenTitles {
			sb.WriteString("- " + clip(t, promptTitleLimit) + "\n")
		}
	}

	sb.WriteString("\nCANDIDATES (papers tied to this collection, none of them owned yet)\n")
	for i, it := range win {
		sb.WriteString(strconv.Itoa(i+1) + ". ")
		sb.WriteString(clip(firstNonEmpty(it.Title, "Untitled paper"), promptTitleLimit))
		if it.PubYear != "" {
			sb.WriteString(" (" + it.PubYear + ")")
		}
		if it.Venue != "" {
			sb.WriteString(" — " + clip(it.Venue, 80))
		}
		sb.WriteString("\n")
		sb.WriteString("   " + laneLine(it) + "\n")
		if impact := impactLine(it); impact != "" {
			sb.WriteString("   " + impact + "\n")
		}
		for _, s := range seedTitles(it) {
			sb.WriteString("   " + seedLabel(it.Lane) + ": " + s + "\n")
		}
		if a := strings.TrimSpace(it.Abstract); a != "" {
			sb.WriteString("   abstract: " + clip(a, candidateAbstractLimit) + "\n")
		}
	}

	sb.WriteString("\nPick the " + strconv.Itoa(maxPicks) + " candidates most worth reading for this collection")
	sb.WriteString(" (fewer if fewer genuinely belong in it). Rate each 0-100 for fit with the collection")
	sb.WriteString(" and give one specific sentence on why.")
	return sb.String()
}

// impactLine summarises a candidate's standing for the prompt in one short
// line: "cited 1,234 times (~150/yr) · peer-reviewed · venue shared with this
// collection". Empty when nothing is known.
func impactLine(it Item) string {
	var parts []string
	if it.CitedBy >= 0 {
		c := "cited " + formatCount(it.CitedBy) + " time"
		if it.CitedBy != 1 {
			c += "s"
		}
		if it.CitationsPerYear >= 0 {
			c += " (~" + strconv.FormatFloat(it.CitationsPerYear, 'f', -1, 64) + "/yr)"
		}
		parts = append(parts, c)
	}
	switch {
	case it.PeerReviewed:
		parts = append(parts, "peer-reviewed")
	case it.Preprint:
		parts = append(parts, "preprint")
	}
	switch it.VenueMatch {
	case VenueMatchFollowed:
		parts = append(parts, "in a venue the researcher follows")
	case VenueMatchCollection:
		parts = append(parts, "same venue as papers in this collection")
	}
	if len(parts) == 0 {
		return ""
	}
	return "impact: " + strings.Join(parts, " · ")
}

// seedTitles picks the collection's papers to name in the prompt for one
// candidate.
func seedTitles(it Item) []string {
	out := make([]string, 0, seedTitlesPerCandidate)
	for _, s := range it.Seeds {
		t := strings.TrimSpace(s.Title)
		if t == "" {
			continue
		}
		t = clip(t, promptTitleLimit)
		// The collection paper's own standing, so the model can tell citing
		// a classic from citing a niche paper (see the system prompt).
		if s.Citations != nil && *s.Citations >= 0 {
			t += " (cited " + formatCount(*s.Citations) + " times)"
		}
		out = append(out, t)
		if len(out) == seedTitlesPerCandidate {
			break
		}
	}
	return out
}

func truncateList(in []string, n int) []string {
	if len(in) > n {
		return in[:n]
	}
	return in
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	// Back off to a rune boundary: abstracts are full of non-ASCII text, and
	// half a character is invalid UTF-8 in the prompt.
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.TrimSpace(s[:n]) + "…"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// Apply merges a ranking into a feed: picked papers gain their reason and
// blended score; unpicked papers keep their relative order. The feed is
// re-sorted and returned. A nil ranking is a no-op, which is what makes the LLM
// pass safe to fail.
func Apply(items []Item, r *Ranking) []Item {
	if r == nil || len(r.Picks) == 0 {
		return items
	}

	// Blending needs both scales in the same units, so the deterministic score
	// is normalised against the strongest item in the feed.
	var maxScore float64
	for _, it := range items {
		if it.Score > maxScore {
			maxScore = it.Score
		}
	}
	if maxScore <= 0 {
		maxScore = 1
	}

	out := make([]Item, len(items))
	copy(out, items)
	for i := range out {
		// Every score is normalised onto 0-100 first, so a blended score is
		// never compared against a raw one.
		base := out[i].Score / maxScore * 100

		pick, ok := r.Picks[strings.ToLower(out[i].DOI)]
		if !ok {
			out[i].Score = round2(base * unpickedScale)
			continue
		}
		out[i].Reason = pick.Reason
		out[i].LLMRelevance = pick.Relevance
		out[i].Score = round2((1-blendLLM)*base + blendLLM*float64(pick.Relevance))
	}

	sortItems(out)
	return out
}

func round2(f float64) float64 {
	return float64(int64(f*100+0.5)) / 100
}
