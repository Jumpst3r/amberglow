package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Conversation memory.
//
// The server reads the thread itself (the root conversation plus the
// follow-ups saved under it) and carries the last few turns forward: their
// questions, summaries, a bounded excerpt of each answer, and the passages
// each answer was written from. With only the previous question and its
// TL;DR, turn three would forget turn one, the answer model would not see
// the answer it continues, and retrieval would start from scratch, so "what
// dataset did they use?" could land on a different paper than the one just
// discussed.

const (
	// maxHistoryTurns is how many earlier turns a follow-up carries.
	maxHistoryTurns = 3
	// lastTurnBodyRunes bounds the excerpt of the immediately preceding
	// answer: enough for "the second method" to refer to something the model
	// can see, small next to the retrieved sources.
	lastTurnBodyRunes = 2400
	// earlierTurnBodyRunes bounds the excerpt of older answers, which matter
	// mostly for what was discussed rather than how.
	earlierTurnBodyRunes = 600
	// plannerBodyRunes bounds the answer excerpt the query planner sees. The
	// planner runs before retrieval on the light model under a deadline, so
	// it gets the gist, not the answer.
	plannerBodyRunes = 900
)

// priorTurn is one earlier exchange of the conversation.
type priorTurn struct {
	Query string
	TLDR  string
	// Body is the answer's markdown with citation markers removed.
	Body string
	// Sources are the passages the answer was written from, as stored.
	Sources []Source
	// Cited are 0-based indices into Sources that the answer cited.
	Cited []int
}

// citedSources returns the passages the answer cited, in source order.
func (t priorTurn) citedSources() []Source {
	seen := make(map[int]bool, len(t.Cited))
	var out []Source
	for i := range t.Sources {
		for _, c := range t.Cited {
			if c == i && !seen[i] {
				seen[i] = true
				out = append(out, t.Sources[i])
			}
		}
	}
	return out
}

// focusDocIDs returns the papers the answer rested on: those it cited, or,
// when it cited nothing usable, those it was given. Distinct, in order.
func (t priorTurn) focusDocIDs() []string {
	srcs := t.citedSources()
	if len(srcs) == 0 {
		srcs = t.Sources
	}
	seen := make(map[string]bool)
	var ids []string
	for _, s := range srcs {
		if s.DocID != "" && !s.External && !seen[s.DocID] {
			seen[s.DocID] = true
			ids = append(ids, s.DocID)
		}
	}
	return ids
}

// focusTitles names the papers focusDocIDs returns, for the planner.
func (t priorTurn) focusTitles() []string {
	srcs := t.citedSources()
	if len(srcs) == 0 {
		srcs = t.Sources
	}
	seen := make(map[string]bool)
	var titles []string
	for _, s := range srcs {
		if s.DocID == "" || seen[s.DocID] {
			continue
		}
		seen[s.DocID] = true
		title := strings.TrimSpace(s.Description)
		if title == "" {
			title = strings.TrimSpace(s.FileName)
		}
		if title != "" {
			titles = append(titles, title)
		}
	}
	return titles
}

// answerHistory carries the earlier turns into query planning and answer
// generation.
type answerHistory struct {
	// Turns are the earlier exchanges, oldest first; empty on a first turn.
	Turns []priorTurn
	// Standalone is the self-contained restatement of the current question
	// produced by the query planner. Empty when the question needed none.
	Standalone string
	// FollowUp is how the planner read the question against the earlier
	// turns (see followUpKind). Empty on a first turn.
	FollowUp followUpKind
	// Reader is the account asking, whose thread Turns were read from. A
	// reformat follow-up reuses earlier passages only from papers Reader can
	// still read (reusedSources); empty, none are reused.
	Reader string
	// Carried is set when the context holds the passages the previous
	// answer cited (withCarriedSources).
	Carried bool
	// About is what the reader pointed at with the question, nil for none
	// (about.go).
	About *aboutContext
}

// isFollowUp reports whether the question continues an earlier exchange.
func (h answerHistory) isFollowUp() bool { return len(h.Turns) > 0 }

// last returns the immediately preceding turn, or nil on a first turn.
func (h answerHistory) last() *priorTurn {
	if len(h.Turns) == 0 {
		return nil
	}
	return &h.Turns[len(h.Turns)-1]
}

// resolvedQuery returns the self-contained reading of the current question:
// the planner's restatement when there was one, else the question as asked.
// Downstream steps that see the question without the source context around it
// — the self-critique reviewer, for one — need this rather than a bare "and
// how does it scale?".
func (h answerHistory) resolvedQuery(originalQuery string) string {
	if h.Standalone != "" {
		return h.Standalone
	}
	return originalQuery
}

// historyPreamble tells the answer model what the earlier turns are for. They
// are written by this system from the reader's own library, but they are
// still not sources: a claim carried over from an earlier answer has to be
// backed again by a passage on this page.
const historyPreamble = "Earlier turns of this conversation, oldest first. They are context for reading the question, not sources: nothing in them may be quoted or cited, and a claim carried over from an earlier answer still needs a [primary] block above to back it.\n\n"

const followUpInstruction = "The question below is a follow-up to that exchange. Resolve its pronouns and ellipses against it, then answer it in full from the sources — do not answer the previous question again.\n\n"

// carriedInstruction follows followUpInstruction when the sources hold the
// passages the previous answer cited (withCarriedSources).
const carriedInstruction = "The passages the previous answer cited are among the sources above, with their papers' headers: a question about the papers it discussed is answered for every one of them from those passages and headers.\n\n"

// reformatInstruction replaces followUpInstruction when the reader asked to
// rework the previous answer rather than to learn something new. The
// sources are every passage that answer was given (retrieveMultiDoc reuses
// them), not only those it cited, so the instruction keeps the rework to
// the papers it presented: a table built from the sources could gain a row
// for a paper it never named, or for a paper it cited only for what that
// paper says about another, and lose that finding from the other's row.
const reformatInstruction = "The question below asks to rework the previous answer — its form, length, emphasis or audience — rather than for new information. The sources above are the passages that answer was written from. Rewrite it as asked, keeping its substance and citing the same passages; do not drop findings the reader did not ask to drop.\n\n" +
	"Keep to the papers the previous answer presented as its subjects, even where the resolved question lists others; add a paper only when the question asks for more. The sources also hold passages that answer was given but did not use. A passage of one paper that it cited for what that paper says about another backs the other paper's entry, as it did before, and is not an entry of its own: keep every finding with the passage that backed it.\n\n"

// questionSection renders the trailing question block of the user message,
// including the earlier turns and the resolved standalone reading when
// present.
func (h answerHistory) questionSection(originalQuery string) string {
	var b strings.Builder
	if len(h.Turns) > 0 {
		b.WriteString("## Conversation so far\n\n")
		b.WriteString(historyPreamble)
		for i, t := range h.Turns {
			limit := earlierTurnBodyRunes
			if i == len(h.Turns)-1 {
				limit = lastTurnBodyRunes
			}
			fmt.Fprintf(&b, "### Turn %d\n\n", i+1)
			if t.Query != "" {
				fmt.Fprintf(&b, "Question: %s\n", t.Query)
			}
			if t.TLDR != "" {
				fmt.Fprintf(&b, "Answer summary: %s\n", t.TLDR)
			}
			if body := truncateWithEllipsis(t.Body, limit); body != "" {
				fmt.Fprintf(&b, "Answer:\n%s\n", body)
			}
			b.WriteString("\n")
		}
		if h.FollowUp == followUpReformat {
			b.WriteString(reformatInstruction)
		} else {
			b.WriteString(followUpInstruction)
			if h.Carried {
				b.WriteString(carriedInstruction)
			}
		}
	}
	b.WriteString(h.About.questionSection())
	fmt.Fprintf(&b, "## Question\n\n%s", originalQuery)
	if h.Standalone != "" && h.Standalone != originalQuery {
		fmt.Fprintf(&b, "\n\nResolved to: %s", h.Standalone)
	}
	return b.String()
}

// plannerContext renders the earlier turns for the query planner: what was
// asked, what came back, and which papers the last answer rested on, so a
// follow-up can be resolved and classified. Empty on a first turn.
func (h answerHistory) plannerContext() string {
	if len(h.Turns) == 0 {
		return ""
	}
	var b strings.Builder
	for i, t := range h.Turns {
		fmt.Fprintf(&b, "Turn %d question: %s\n", i+1, t.Query)
		if t.TLDR != "" {
			fmt.Fprintf(&b, "Turn %d answer summary: %s\n", i+1, t.TLDR)
		}
	}
	last := h.Turns[len(h.Turns)-1]
	if body := truncateWithEllipsis(last.Body, plannerBodyRunes); body != "" {
		fmt.Fprintf(&b, "Last answer (excerpt): %s\n", body)
	}
	if titles := last.focusTitles(); len(titles) > 0 {
		fmt.Fprintf(&b, "Papers whose passages the last answer cited (one may be cited only for what it says about another): %s\n", strings.Join(titles, "; "))
	}
	b.WriteString(h.About.plannerContext())
	return b.String()
}

// truncateWithEllipsis returns at most maxRunes runes of s, marking a cut.
func truncateWithEllipsis(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}

// loadHistory returns the earlier turns a question continues. With a parent
// conversation the thread is read from the database — only the caller's own
// rows, so a parent id from another account carries nothing over. Without
// one, or when the thread cannot be read, the previous question and summary
// the client sent are used, as before server-side history existed (older
// clients and the non-streaming API send only those).
func loadHistory(ctx context.Context, email, parentID, previousQuery, previousTLDR string) answerHistory {
	if parentID != "" {
		rows, err := db.ListConversationThread(parentID, email, maxHistoryTurns)
		if err != nil {
			logging.Ctx(ctx).Warnf("[conversation] loading thread %s failed (using client history): %v", parentID, err)
		} else {
			var turns []priorTurn
			for _, c := range rows {
				if c.Error != "" {
					continue
				}
				turns = append(turns, turnFromConversation(c))
			}
			if len(turns) > 0 {
				return answerHistory{Turns: turns, Reader: email}
			}
		}
	}
	return clientHistory(previousQuery, previousTLDR)
}

// clientHistory is the single-turn history a client supplied itself.
func clientHistory(previousQuery, previousTLDR string) answerHistory {
	previousQuery, previousTLDR = strings.TrimSpace(previousQuery), strings.TrimSpace(previousTLDR)
	if previousQuery == "" && previousTLDR == "" {
		return answerHistory{}
	}
	return answerHistory{Turns: []priorTurn{{Query: previousQuery, TLDR: previousTLDR}}}
}

// turnFromConversation rebuilds an earlier turn from its stored row.
func turnFromConversation(c db.Conversation) priorTurn {
	t := priorTurn{Query: questionAbout(c.Query, c.About), Sources: decodeStoredSources(c.Sources)}
	t.TLDR, t.Body, t.Cited = answerBodyAndCitations(c.StructuredAnswer, c.Answer, len(t.Sources))
	return t
}

// decodeStoredSources reads a stored source list, in stored order (blank
// passages included), so stored citation indices still apply. Sources saved before the
// chunk position was stored decode with ChunkIndex -1, which neighbor lookup
// skips, rather than as chunk 0.
func decodeStoredSources(raw json.RawMessage) []Source {
	if len(raw) == 0 {
		return nil
	}
	var stored []struct {
		Source
		ChunkIndex *int `json:"chunk_index"`
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil
	}
	out := make([]Source, 0, len(stored))
	for _, s := range stored {
		src := s.Source
		src.ChunkIndex = -1
		if s.ChunkIndex != nil {
			src.ChunkIndex = *s.ChunkIndex
		}
		// Sources stored before passages had roles get theirs here, from
		// the same heading and text retrieval derives them from.
		if src.Role == "" {
			src.Role = roleOf(src)
		}
		// A blank source is kept: the stored answer's citations index this
		// list, so dropping one would shift every later citation. What reads
		// passage text (reusedSources) skips blanks itself.
		out = append(out, src)
	}
	return out
}

var citeMarkerStrip = regexp.MustCompile(`\s*\{cite:\d+\}`)

// answerBodyAndCitations extracts the TL;DR, the citation-free body and the
// cited source indices (0-based, within nSources) from a stored answer: the
// structured format, the older inline-citation markdown format, or plain text.
func answerBodyAndCitations(structured, plain string, nSources int) (tldr, body string, cited []int) {
	addCited := func(oneBased int) {
		if oneBased >= 1 && oneBased <= nSources {
			cited = append(cited, oneBased-1)
		}
	}
	if structured != "" {
		var ca CitedAnswer
		if err := json.Unmarshal([]byte(structured), &ca); err == nil && len(ca.Parts) > 0 {
			parts := make([]string, 0, len(ca.Parts))
			for _, p := range ca.Parts {
				parts = append(parts, strings.TrimSpace(citeMarkerStrip.ReplaceAllString(p.Markdown, "")))
				for _, r := range p.References {
					addCited(r.SourceIndex)
				}
				for _, n := range p.Figures {
					addCited(n)
				}
			}
			return strings.TrimSpace(ca.TLDR), strings.TrimSpace(strings.Join(parts, "\n\n")), cited
		}
		var ma MarkdownAnswer
		if err := json.Unmarshal([]byte(structured), &ma); err == nil && (ma.Markdown != "" || ma.TLDR != "") {
			for _, m := range CitationRe.FindAllStringSubmatch(ma.Markdown, -1) {
				var n int
				if _, err := fmt.Sscanf(m[1], "%d", &n); err == nil {
					addCited(n)
				}
			}
			return strings.TrimSpace(ma.TLDR), strings.TrimSpace(CitationRe.ReplaceAllString(ma.Markdown, "")), cited
		}
	}
	return "", strings.TrimSpace(plain), nil
}

// maxPriorExternal bounds the outside papers a follow-up's research carries
// over from the answer before it.
const maxPriorExternal = 6

// priorExternalSources returns the abstracts of the papers from outside the
// library that the previous answer cited (or, if it cited none it could
// verify, was given), at most maxPriorExternal papers. Empty on a first turn.
func (h answerHistory) priorExternalSources() []Source {
	last := h.last()
	if last == nil {
		return nil
	}
	srcs := last.citedSources()
	if len(srcs) == 0 {
		srcs = last.Sources
	}
	seen := map[string]bool{}
	var out []Source
	for _, s := range srcs {
		if !s.External || !isExternalDocID(s.DocID) || strings.TrimSpace(s.Text) == "" || seen[s.DocID] {
			continue
		}
		if len(seen) == maxPriorExternal {
			break
		}
		seen[s.DocID] = true
		out = append(out, s)
	}
	return out
}

// Carried passages.
//
// A follow-up about the papers just discussed ("put those in a table with
// year and venue") is retrieved for afresh, and the new search, ranked
// against the new question, can leave out a paper the previous answer
// rested on: its row then reads "not available", although the library
// holds the paper. So a follow-up that reworks, drills into or expands the
// previous answer (carriesPriorSources) always has in its context the
// passages that answer cited, whatever retrieval and research chose, and
// their papers' headers with them. They are added after the evidence gate,
// which judges the new search alone, and after every cap on the context,
// so nothing evicts them.

// maxCarriedSources bounds the passages a follow-up carries, first one per
// paper the previous answer cited, then the rest in order. A passage is some
// 300 prompt tokens and each neighbour shown beside it as much again, so the
// cap bounds the growth near 10,000 tokens; a passage the new search found
// again adds nothing, and most are.
const maxCarriedSources = 12

// carriesPriorSources reports whether a follow-up of kind k keeps the
// previous answer's cited passages in its context. A new topic does not,
// nor a first question.
func carriesPriorSources(k followUpKind) bool {
	switch k {
	case followUpReformat, followUpDrillDown, followUpElaborate:
		return true
	}
	return false
}

// carriedCandidates is the previous answer's cited passages, at most
// maxCarriedSources: the first of each paper, in order, then the others.
// capped is how many cited passages the cap left out.
func (t priorTurn) carriedCandidates() (out []Source, capped int) {
	cited := t.citedSources()
	var first, rest []Source
	seen := make(map[string]bool)
	for _, s := range cited {
		if strings.TrimSpace(s.Text) == "" {
			continue
		}
		if !seen[s.DocID] {
			seen[s.DocID] = true
			first = append(first, s)
		} else {
			rest = append(rest, s)
		}
	}
	out = append(first, rest...)
	if len(out) > maxCarriedSources {
		return out[:maxCarriedSources], len(out) - maxCarriedSources
	}
	return out, 0
}

// Why a cited passage was not carried (rag.follow_up.carried_filtered.*).
const (
	// carryNotReusable: its paper failed a reuse check (reusableDocIDs):
	// trashed, no longer readable by the reader, outside the scope, or no
	// reader to check against.
	carryNotReusable = "not_reusable"
	// carryCheckFailed: the reuse checks could not be run.
	carryCheckFailed = "check_failed"
)

var carryFilterReasons = []string{carryNotReusable, carryCheckFailed}

// carriedSources holds the cited passages a follow-up's context lacks to
// the checks a reused passage is (reusedSources): the paper is still the
// searcher's, readable by the reader and inside the current scope. It
// returns those that pass, and how many were left out, by reason.
func carriedSources(ctx context.Context, hist answerHistory, searchUserID string, scope CollectionScope, missing []Source) (kept []Source, filtered map[string]int) {
	filtered = map[string]int{}
	if len(missing) == 0 {
		return nil, filtered
	}
	var ids []string
	seen := make(map[string]bool)
	for _, s := range missing {
		if !s.External && s.DocID != "" && !seen[s.DocID] {
			seen[s.DocID] = true
			ids = append(ids, s.DocID)
		}
	}
	allowed, err := reusableDocIDs(hist.Reader, searchUserID, scope, libraryDocIDs(ids))
	if err != nil {
		logging.Ctx(ctx).Warnf("[conversation] checking carried passages failed (carrying only outside papers): %v", err)
	}
	for _, s := range missing {
		switch {
		case s.External || allowed[s.DocID]:
			kept = append(kept, s)
		case err != nil:
			filtered[carryCheckFailed]++
		default:
			filtered[carryNotReusable]++
		}
	}
	return kept, filtered
}

// carriedKey identifies a passage across turns: its paper and chunk, or its
// paper and text when the chunk is unknown.
func carriedKey(s Source) string {
	if s.ChunkIndex >= 0 && !s.External {
		return neighborKey(s.DocID, s.ChunkIndex)
	}
	return carriedTextKey(s)
}

// carriedTextKey identifies a passage by its paper and text, so that a
// passage stored before chunk positions were (ChunkIndex -1) is the same
// passage as its chunk found again with its position.
func carriedTextKey(s Source) string {
	return s.DocID + "\x00" + normalizeForMatch(s.Text)
}

// passageSet is the passages a context holds, by chunk and by text.
type passageSet map[string]bool

func passagesOf(sources []Source) passageSet {
	set := make(passageSet, 2*len(sources))
	for _, s := range sources {
		set.add(s)
	}
	return set
}

func (p passageSet) add(s Source) {
	p[carriedKey(s)] = true
	p[carriedTextKey(s)] = true
}

func (p passageSet) has(s Source) bool {
	return p[carriedKey(s)] || p[carriedTextKey(s)]
}

// missingCarried splits the cited passages into those sources already hold
// (present: by chunk, or by text when either side lacks the chunk
// position) and those they lack.
func missingCarried(sources, cited []Source) (missing []Source, present int) {
	have := passagesOf(sources)
	for _, s := range cited {
		if have.has(s) {
			present++
			continue
		}
		missing = append(missing, s)
	}
	return missing, present
}

// mergeCarried appends to sources the carried passages it does not already
// hold, and returns how many passages and how many papers new to the
// context were added. The sources keep their order and numbering; a
// carried passage of a paper already in the context joins that paper's
// group (formatSourceBlocksGrouped).
func mergeCarried(sources, carried []Source) (merged []Source, added, newPapers int) {
	have := passagesOf(sources)
	papers := make(map[string]bool, len(sources))
	for _, s := range sources {
		papers[s.DocID] = true
	}
	merged = sources
	for _, s := range carried {
		if have.has(s) {
			continue
		}
		have.add(s)
		if !papers[s.DocID] {
			papers[s.DocID] = true
			newPapers++
		}
		merged = append(merged, s)
		added++
	}
	return merged, added, newPapers
}

// withCarriedSources adds the passages the previous answer cited to a
// follow-up's context (see Carried passages above), records on the span
// what became of them (rag.follow_up.carried_*: candidates, of which
// present were already in the context, sources were added, filtered were
// left out by a reuse check, by reason, and capped were past the cap), and
// marks hist so the answer prompt says they are there.
func withCarriedSources(ctx context.Context, hist *answerHistory, searchUserID string, scope CollectionScope, sources []Source) []Source {
	last := hist.last()
	if !carriesPriorSources(hist.FollowUp) || last == nil {
		return sources
	}
	cited, capped := last.carriedCandidates()
	missing, present := missingCarried(sources, cited)
	kept, filtered := carriedSources(ctx, *hist, searchUserID, scope, missing)
	merged, added, newPapers := mergeCarried(sources, kept)
	attrs := []attribute.KeyValue{
		attribute.Int("rag.follow_up.carried_candidates", len(cited)),
		attribute.Int("rag.follow_up.carried_present", present),
		attribute.Int("rag.follow_up.carried_sources", added),
		attribute.Int("rag.follow_up.carried_papers", newPapers),
		attribute.Int("rag.follow_up.carried_capped", capped),
	}
	total := 0
	for _, reason := range carryFilterReasons {
		attrs = append(attrs, attribute.Int("rag.follow_up.carried_filtered."+reason, filtered[reason]))
		total += filtered[reason]
	}
	attrs = append(attrs, attribute.Int("rag.follow_up.carried_filtered", total))
	oteltrace.SpanFromContext(ctx).SetAttributes(attrs...)
	hist.Carried = present+len(kept) > 0
	return merged
}
