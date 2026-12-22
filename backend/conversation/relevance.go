package conversation

import (
	"encoding/json"
	"os"
	"strings"
)

// Claim relevance.
//
// The support check (attribution.go) asks whether a claim's quotes say what
// the claim says; a claim can pass that and still not belong in the answer.
// For "how does X work?", a sentence about a paper that solves a similar
// problem without X, under a heading about X, is supported word for word
// and still reads as a use of X. So the first pass also labels each claim's
// relevance to the question as asked, in its place under its section and
// lead-in, in the same call:
//
//   - on_topic: it helps answer the question;
//   - tangential: accurate related background, framed as background;
//   - off_topic: it does not help answer the question, or presents a paper
//     as concerning the subject when the paper's own text shows it does
//     not.
//
// An off_topic claim the support check would keep is planned for removal
// (its whole passage, like an unsupported claim), a tangential one whose
// section or lead-in presents it as part of the subject is planned for a
// rewrite that frames it as related work (constrainCorrection applies, and
// a rejected rewrite keeps the claim). A claim the support check already
// edits keeps that edit. Both kinds of edit are applied only when the
// second judge confirms them: with ATTRIBUTION_SECOND_JUDGE=off they are
// not applied. A claim about a paper the relation labeller (relations.go)
// called "does" or "analyses" is never edited for relevance, nor is one in
// the paragraph that opens the answer (its context), and at most a
// third of the checked claims (rounded up) are removed for it; the rest are
// kept (rag.attribution.relevance.capped). Removals then go through the
// same cleanup as any other: emptied lead-ins and sections, unused
// references, grounding and the summary check.

// relevanceCheckEnabled reads RELEVANCE_CHECK: "off" leaves claims'
// relevance unjudged; anything else, unset included, leaves it on. It
// needs the support check (ATTRIBUTION_CHECK): the labels come from its
// call.
func relevanceCheckEnabled() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("RELEVANCE_CHECK")), "off")
}

type claimRelevance string

const (
	relevanceOnTopic    claimRelevance = "on_topic"
	relevanceTangential claimRelevance = "tangential"
	relevanceOffTopic   claimRelevance = "off_topic"
)

// The issues relevance edits are sent to the second judge with.
const (
	issueOffTopic   = "off_topic"
	issueTangential = "tangential"
)

const relevancePromptSection = `

Also judge each claim's "relevance": whether it belongs in an answer to the question as asked, read in its place (its section and lead-in).
- "on_topic": it helps answer the question. When the question asks about a named subject (a system, a technique, a mechanism), the cited paper's text concerns that subject: what it is, how it works, how it is built, used, measured, attacked or limited.
- "tangential": accurate related background that a short answer could leave out, written as background.
- "off_topic": it does not help answer the question, or it presents a paper as concerning the subject when the evidence and the paper's abstract show that the paper does not, such as a paper that solves a similar problem without the subject. For "How does write-ahead logging work?", under "## Recovering with write-ahead logging", a sentence about a paper that recovers by copying state from a replica, with no log, is off_topic however exactly its quote supports it.
Never mark off_topic: a sentence that sets out the subject's context (the problem it addresses, where it sits); a limitation of, an attack on or a cost of the subject when the question asks how it works, since that shows how it holds up; a comparison the question asks for. When the question asks which papers do something, judge each item against that criterion; when "papers" gives a paper's "relation" to the question, a paper that "does" or "analyses" it is on_topic in its own item. A paper with no "relation" was not labelled: a claim that credits it with a role the question asks about (as a defence against something, an attack on it, a method of the kind asked for) is on_topic only when the paper's own abstract, or without one its evidence, shows it in that role; when its abstract shows the paper is about something else, the claim is off_topic. When unsure, choose "on_topic".
For a "tangential" claim that is "supported" or "partial" but whose section or lead-in presents its paper as part of the question's subject, write "corrected": the claim reframed as related work, saying what it says and making plain that the paper takes another route ("Taking a different route, B …"), naming the same papers and no other, and keeping its markers. Otherwise leave "corrected" empty for it.`

const relevanceJudgeIssues = ` "off_topic": the claim does not help answer the question as asked, or presents its paper as concerning the question's subject when the evidence and the paper's abstract show it does not (a paper that solves a similar problem without the subject is not a use of it); context that sets out the subject, the subject's limitations, attacks on it or its costs when the question asks how it works, and comparisons the question asks for all help answer it, so confirm only when the claim does not help answer the question or misrepresents its paper's connection to the subject. "tangential": the claim is accurate background, but its section or lead-in presents its paper as part of the question's subject; the rewrite frames it as related work.`

// attributionPromptFor is the first pass's system prompt, with the
// relevance section when relevance is judged.
func attributionPromptFor(relevance bool) string {
	except, section := "", ""
	if relevance {
		except, section = `, except for a "tangential" claim as described below`, relevancePromptSection
	}
	return strings.NewReplacer("{{except_tangential}}", except, "{{relevance}}", section).Replace(attributionSystemPrompt)
}

// secondJudgePromptFor is the second judge's system prompt, with the
// relevance issues when relevance is judged.
func secondJudgePromptFor(relevance bool) string {
	issues := ""
	if relevance {
		issues = relevanceJudgeIssues
	}
	return strings.ReplaceAll(secondJudgeSystemPrompt, "{{relevance_issues}}", issues)
}

// attributionSchemaFor is the first pass's reply format, with a relevance
// label per verdict when relevance is judged.
func attributionSchemaFor(relevance bool) json.RawMessage {
	property, required := "", ""
	if relevance {
		property = `,
              "relevance": {"type": "string", "enum": ["on_topic", "tangential", "off_topic"]}`
		required = `, "relevance"`
	}
	return json.RawMessage(strings.NewReplacer("{{relevance_property}}", property, "{{relevance_required}}", required).Replace(attributionSchemaTemplate))
}

// parseRelevance reads a relevance label; anything else is on_topic, since
// the check only edits what it has judged.
func parseRelevance(s string) claimRelevance {
	switch r := claimRelevance(strings.ToLower(strings.TrimSpace(s))); r {
	case relevanceTangential, relevanceOffTopic:
		return r
	}
	return relevanceOnTopic
}

// relevanceRemovalCap is how many claims may be removed for relevance out
// of n checked: a third, rounded up. More off-topic claims than that say
// more about the checker's reading of the question than about the answer.
func relevanceRemovalCap(n int) int { return (n + 2) / 3 }

// planRelevance adds the relevance edits to plans, for the claims the
// support check keeps as they are, and notes on each claim what it did
// with the label.
func planRelevance(claims []attributionClaim, verdicts []claimVerdict, plans []plannedEdit, blocks [][]answerBlock, x *paperIndex, sources []Source, work *CitedAnswer, provenance bool, o *attributionOutcome) {
	limit := relevanceRemovalCap(len(claims))
	removals := 0
	for i, c := range claims {
		v := verdicts[i]
		switch v.relevance {
		case relevanceTangential:
			o.relevanceTangential++
		case relevanceOffTopic:
			o.relevanceOffTopic++
		default:
			o.relevanceOnTopic++
			continue
		}
		if plans[i].kind != editKeep {
			// The support check's edit stands.
			continue
		}
		if relationVouches(c, x, sources, work) {
			o.relevanceRelationKept++
			plans[i].note = "relation"
			continue
		}
		if openingParagraph(c, blocks) {
			plans[i].note = "opening"
			continue
		}
		switch v.relevance {
		case relevanceOffTopic:
			if removals == limit {
				o.relevanceCapped++
				plans[i].note = "capped"
				continue
			}
			removals++
			plans[i] = plannedEdit{kind: editRemove, issue: issueOffTopic}
		case relevanceTangential:
			if strings.TrimSpace(v.corrected) == "" || (v.verdict != verdictSupported && v.verdict != verdictPartial) {
				continue
			}
			fixed, reason := constrainCorrection(v.corrected, c, len(work.Parts[c.part].References), x, work.Parts[c.part].References, sources, false, provenance)
			if reason != "" {
				plans[i].note = "reframe_" + reason
				continue
			}
			plans[i] = plannedEdit{kind: editRewrite, text: fixed, issue: issueTangential}
		}
	}
}

// relationVouches reports whether a paper the claim is about, or one its
// quotes come from, was labelled as doing or analysing what the question
// asks (relations.go): such a paper belongs in its own item.
func relationVouches(c attributionClaim, x *paperIndex, sources []Source, work *CitedAnswer) bool {
	if x == nil || len(x.relations) == 0 {
		return false
	}
	vouched := func(p int) bool {
		r := x.relations[p]
		return r == relationDoes || r == relationAnalyses
	}
	for p := range c.subject {
		if vouched(p) {
			return true
		}
	}
	refs := work.Parts[c.part].References
	for _, n := range c.cites {
		if n >= 0 && n < len(refs) {
			if p := x.paperOf(sources, refs[n].SourceIndex); p >= 0 && vouched(p) {
				return true
			}
		}
	}
	return false
}

// openingParagraph reports whether the claim sits in the plain paragraph
// that opens the answer, before any heading, list or lead-in, with more of
// the answer after it: that paragraph sets out the subject's context, and
// is never edited for relevance.
func openingParagraph(c attributionClaim, blocks [][]answerBlock) bool {
	if c.part != 0 || c.block != 0 || len(blocks) == 0 || len(blocks[0]) == 0 {
		return false
	}
	if len(blocks) == 1 && len(blocks[0]) == 1 {
		return false
	}
	b := blocks[0][0]
	if b.bullet || b.table || b.pseudo || b.leadIn != "" || b.parent >= 0 || b.frame >= 0 {
		return false
	}
	for _, h := range b.headings {
		if h != "" {
			return false
		}
	}
	return true
}

// setRelations records the relation labels of the index's papers.
func (x *paperIndex) setRelations(r paperRelations) {
	if x == nil || len(r) == 0 {
		return
	}
	x.relations = map[int]paperRelation{}
	for doc, l := range r {
		if p, ok := x.byDoc[doc]; ok {
			x.relations[p] = l.relation
		}
	}
}
