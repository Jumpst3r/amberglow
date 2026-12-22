package conversation

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Jumpst3r/amberglow/backend/rag"
)

// A passage's role says what part of its paper it comes from, which decides
// what it can be evidence of. A related-work passage or a bibliography entry
// describes other papers as the citing paper sees them; front matter (the
// metadata chunk, the title and author block, keywords, a reference-format
// block) describes the paper without saying what it does. Roles are derived
// at retrieval time from what is already stored with each chunk: its section
// breadcrumb ("7 Related Work > 7.2 Caches", rag/section_stack.go) and its
// text. Nothing is re-indexed.
const (
	RoleBody        = "body"
	RoleFrontMatter = "front_matter"
	RoleReferences  = "references"
	RoleRelatedWork = "related_work"
)

// sourceFromResult turns a search hit into a Source, with its role. Score is
// left for the caller, whose notion of it differs (fused rank, cosine, 1).
func sourceFromResult(r *rag.SearchResult) Source {
	return Source{
		DocID:          r.DocID,
		FileName:       r.FileName,
		Page:           r.Page,
		SectionHeading: r.SectionHeading,
		Text:           r.Text,
		Authors:        r.Authors,
		Description:    r.Description,
		Version:        r.Version,
		ChunkIndex:     r.ChunkIndex,
		Role:           sourceRole(r.SectionHeading, r.Text, r.Page),
	}
}

// roleOf is s.Role, or the role derived from s when it carries none (a
// source built before roles existed, or by hand).
func roleOf(s Source) string {
	if s.Role != "" {
		return s.Role
	}
	if s.External {
		return RoleBody
	}
	return sourceRole(s.SectionHeading, s.Text, s.Page)
}

// withRoles fills in the role of every source that has none.
func withRoles(sources []Source) []Source {
	for i := range sources {
		if sources[i].Role == "" {
			sources[i].Role = roleOf(sources[i])
		}
	}
	return sources
}

// sourceRole classifies a library chunk from its section breadcrumb, its
// text and its page. Front matter is tested first, then references, then
// related work; everything else is body. It returns "" when there is nothing
// to go on (no heading and no text).
func sourceRole(heading, text string, page int) string {
	heading = strings.TrimSpace(heading)
	if heading == "" && strings.TrimSpace(text) == "" {
		return ""
	}
	if heading == rag.MetaHeading || isReferenceFormatBlock(text) {
		return RoleFrontMatter
	}
	comps := headingComponents(heading)
	deepest := ""
	if len(comps) > 0 {
		deepest = comps[len(comps)-1]
	}
	if frontMatterHeadingRe.MatchString(deepest) || isTitleBlock(deepest, text, page) || isLicenseBlock(text) {
		return RoleFrontMatter
	}
	// Only the deepest heading counts for references: a bibliography has no
	// subsections, so a heading nested under "References" is an appendix
	// whose own heading the chunker took for a subsection.
	if referencesHeadingRe.MatchString(deepest) || isCitationList(text) {
		return RoleReferences
	}
	for i := len(comps) - 1; i >= 0; i-- {
		if isRelatedWorkHeading(comps[i]) {
			return RoleRelatedWork
		}
	}
	return RoleBody
}

// roleLabel is how the answer prompt marks a passage of the role; "" for
// body and unknown passages, which carry no mark.
func roleLabel(role string) string {
	switch role {
	case RoleRelatedWork:
		return "related work"
	case RoleReferences:
		return "bibliography"
	case RoleFrontMatter:
		return "front matter"
	default:
		return ""
	}
}

// roleCounts renders how many sources have each role, for the trace:
// "body=31 related_work=6 references=2 front_matter=1". Unknown roles count
// as "unknown".
func roleCounts(sources []Source) string {
	counts := map[string]int{}
	for _, s := range sources {
		r := roleOf(s)
		if r == "" {
			r = "unknown"
		}
		counts[r]++
	}
	order := []string{RoleBody, RoleRelatedWork, RoleReferences, RoleFrontMatter, "unknown"}
	var parts []string
	for _, r := range order {
		if n := counts[r]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s=%d", r, n))
			delete(counts, r)
		}
	}
	var rest []string
	for r := range counts {
		rest = append(rest, r)
	}
	sort.Strings(rest)
	for _, r := range rest {
		parts = append(parts, fmt.Sprintf("%s=%d", r, counts[r]))
	}
	return strings.Join(parts, " ")
}

// ── Headings ────────────────────────────────────────────────────────────

var (
	// headingNumberingRe strips one layer of numbering from a heading:
	// "§", "7", "7.2.", "VII.", "C.", "A.1", "Appendix B:", "Chapter 3 -".
	headingSectionSignRe = regexp.MustCompile(`^§\s*`)
	headingDivisionRe    = regexp.MustCompile(`^(?i:appendix|appendices|anhang|annexe|annexes|appendice|apéndice|apéndices|anexo|anexos|chapter|kapitel|chapitre|capítulo|section|abschnitt)(?:\s+[A-Z0-9]{1,3}(?:\.[0-9]+)*)?\s*[:.\-–—)]?\s+`)
	headingNumberRe      = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]+)*\.?|[IVXLCDM]{1,6}\.?|[A-Z](?:\.[0-9]+)+\.?|[A-Z]\.)(?:\s+|\s*[:)\-–—]\s*)`)
	headingSpaceRe       = regexp.MustCompile(`\s+`)
)

// headingComponents splits a breadcrumb into its headings, each stripped of
// its numbering and normalised (lower case, straight apostrophes, "and" for
// "&", single spaces, no trailing punctuation), outermost first.
func headingComponents(heading string) []string {
	if heading == "" {
		return nil
	}
	var out []string
	for _, c := range strings.Split(heading, " > ") {
		if c = normalizeHeading(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func normalizeHeading(h string) string {
	h = strings.TrimSpace(h)
	for range 3 {
		before := h
		h = headingSectionSignRe.ReplaceAllString(h, "")
		h = headingDivisionRe.ReplaceAllString(h, "")
		h = headingNumberRe.ReplaceAllString(h, "")
		h = strings.TrimSpace(h)
		if h == before {
			break
		}
	}
	h = strings.ToLower(h)
	h = strings.NewReplacer("’", "'", "‘", "'", "&", " and ", "\u00a0", " ").Replace(h)
	h = headingSpaceRe.ReplaceAllString(h, " ")
	return strings.Trim(h, " .:;-–—")
}

// phraseRe compiles phrases into one case-insensitive pattern that matches
// any of them as whole words anywhere in a string. Go's \b knows only ASCII
// letters, so word edges are spelled out to cover "état" and "ähnliche".
func phraseRe(phrases ...string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:` + strings.Join(phrases, "|") + `)(?:$|[^\p{L}\p{N}])`)
}

// wholeRe compiles phrases into a pattern a normalised heading must match
// entirely.
func wholeRe(phrases ...string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)^(?:` + strings.Join(phrases, "|") + `)$`)
}

// referencesHeadingRe matches a (normalised) bibliography heading.
var referencesHeadingRe = wholeRe(
	`references?`, `reference list`, `list of references`, `bibliography`, `bibliographies`,
	`works cited`, `literature cited`, `cited literature`, `cited works`, `literature`,
	`notes and references`, `references and notes`, `selected references`, `selected bibliography`,
	`further reading`, `sources`,
	// German
	`literatur`, `literaturverzeichnis`, `literaturangaben`, `literaturhinweise`, `quellen`,
	`quellenverzeichnis`, `literatur und quellen`, `quellen und literatur`, `quellen- und literaturverzeichnis`,
	`literatur- und quellenverzeichnis`, `referenzen`,
	// French
	`r[ée]f[ée]rences`, `r[ée]f[ée]rences bibliographiques`, `bibliographie`, `ouvrages cit[ée]s`,
	// Spanish
	`referencias`, `referencias bibliogr[aá]ficas`, `bibliograf[ií]a`, `obras citadas`,
)

// frontMatterHeadingRe matches the abstract-page boilerplate headings that
// carry classification and keywords rather than content. The marker may run
// on into its content ("CCS Concepts • Security and privacy → …").
var frontMatterHeadingRe = regexp.MustCompile(`(?i)^(?:ccs concepts|keywords|key words|author keywords|index terms|general terms|categories and subject descriptors|acm reference format|additional key words and phrases|schlüsselwörter|schlagwörter|stichwörter|mots[- ]cl[ée]s|mots[- ]clefs|palabras clave)(?:$|[^\p{L}])`)

// relatedWorkPhraseRe finds a related-work phrase anywhere in a heading
// ("Background and Related Work", "Comparison with Prior Work").
var relatedWorkPhraseRe = phraseRe(
	`related (?:work|works|literature|research|studies|approaches|efforts|systems|methods|techniques)`,
	`(?:prior|previous|earlier|past|existing) (?:work|works|art|research|literature|studies|approaches)`,
	`literature (?:review|survey|overview)`,
	`review of (?:the )?(?:related |existing |prior |relevant )?literature`,
	`comparison (?:with|to) (?:prior|previous|related|existing|other) (?:work|works|approaches|systems|methods)`,
	// German
	`verwandte (?:arbeit|arbeiten|ans[äa]tze|forschung|literatur)`, `[äa]hnliche arbeiten`, `bisherige arbeiten`,
	`vorarbeiten`, `forschungsstand`, `stand der (?:technik|forschung|wissenschaft)`,
	`literatur(?:überblick|übersicht|recherche|review|analyse)`,
	// French
	`travaux (?:connexes|ant[ée]rieurs|existants|apparent[ée]s|relatifs|associ[ée]s|li[ée]s|pr[ée]c[ée]dents|similaires)`,
	`[ée]tat de l'art`, `revue de (?:la )?litt[ée]rature`, `[ée]tat des connaissances`,
	// Spanish
	`trabajos? (?:relacionados?|previos?|anteriores|afines|existentes|similares)`,
	`estado del arte`, `estado de la cuesti[oó]n`, `revisi[oó]n (?:de (?:la )?literatura|bibliogr[aá]fica|del estado del arte)`,
)

// stateOfTheArtRe is "State of the Art" as a heading of its own. Elsewhere
// in a heading the phrase is usually an evaluation ("Comparison to
// State-of-the-Art Methods"), not a survey of other work.
var stateOfTheArtRe = wholeRe(`(?:background and |review of the |the )?state[- ]of[- ]the[- ]art(?: review| overview| survey| analysis| and background)?`)

// maxRelatedWorkHeadingWords bounds what counts as a heading: a longer
// "heading" is a sentence the chunker misread, which may mention related
// work without being it.
const maxRelatedWorkHeadingWords = 10

func isRelatedWorkHeading(h string) bool {
	if h == "" || len(strings.Fields(h)) > maxRelatedWorkHeadingWords {
		return false
	}
	return stateOfTheArtRe.MatchString(h) || relatedWorkPhraseRe.MatchString(h)
}

// ── Title and author block ─────────────────────────────────────────────

var (
	emailRe          = regexp.MustCompile(`[\p{L}0-9._%+\-]+@[\p{L}0-9.\-]+\.[a-zA-Z]{2,}`)
	abstractMarkerRe = regexp.MustCompile(`(?i)(?:^|[^\p{L}])abstract(?:$|[^\p{L}])`)
)

// isTitleBlock reports whether a first-page chunk outside any section is the
// paper's title and author block: author emails, and no abstract prose
// after them. One email marks a short chunk; a longer one needs two, since
// an abstract may carry its corresponding author's address in a footnote.
func isTitleBlock(deepest, text string, page int) bool {
	if page > 1 || (deepest != "" && deepest != "abstract") {
		return false
	}
	n := utf8.RuneCountInString(text)
	if n > chunkTitleBlockMaxRunes {
		return false
	}
	emails := len(emailRe.FindAllStringIndex(text, -1))
	if emails == 0 {
		return false
	}
	if loc := abstractMarkerRe.FindStringIndex(text); loc != nil && utf8.RuneCountInString(text[loc[1]:]) > titleBlockAbstractRunes {
		return false
	}
	return emails >= 2 || n <= titleBlockShortRunes
}

const (
	chunkTitleBlockMaxRunes = 2000
	titleBlockShortRunes    = 600
	// titleBlockAbstractRunes is how much text after an "Abstract" marker
	// makes the chunk the paper's own summary rather than its title block.
	titleBlockAbstractRunes = 400
)

// licenseBlockRe opens the permission or license statement printed on a
// paper's first page.
var licenseBlockRe = regexp.MustCompile(`(?i)^(?:permission to make digital or hard copies|this work is licensed under|this article is licensed under|copyright (?:©|\(c\)|held by)|©\s*(?:19|20)\d{2}|publication rights licensed to)`)

// licenseBlockMaxRunes bounds a chunk that is only the license statement;
// a longer one goes on into the paper's own text.
const licenseBlockMaxRunes = 900

// isLicenseBlock reports whether text is a first-page permission, license
// or copyright statement and little else.
func isLicenseBlock(text string) bool {
	t := strings.TrimSpace(text)
	return licenseBlockRe.MatchString(t) && utf8.RuneCountInString(t) <= licenseBlockMaxRunes
}

// ── Citation lists ──────────────────────────────────────────────────────

var (
	// numberedEntryRe opens a numbered reference entry: "[12] A. Author",
	// "[ABC+19] Author", "12. Author". The capital letter after it keeps
	// inline citations ("in [12], the …") out.
	bracketEntryRe = regexp.MustCompile(`\[(\d{1,3})\]\s+\p{Lu}`)
	alphaEntryRe   = regexp.MustCompile(`\[[\p{Lu}][\p{L}+]{0,6}\d{2}[a-z]?\]\s+\p{Lu}`)
	dottedEntryRe  = regexp.MustCompile(`(?:^|\s)(\d{1,3})\.\s+\p{Lu}`)
	// yearRe is a publication year or its stand-ins in an entry.
	yearRe = regexp.MustCompile(`(?:^|[^0-9])(?:19|20)\d{2}[a-z]?(?:$|[^0-9])|n\.\s?d\.|(?i:arxiv|doi)`)
	// authorYearAnchorRe is the year as an author-year bibliography prints
	// it, right after the author list: "J. Smith. 2019. Title" (ACM,
	// Chicago) or "Smith, J. (2019). Title" (APA). Prose cites as
	// "(Smith et al., 2019)" or "Smith et al. (2019) show", which neither
	// shape matches.
	authorYearAnchorRe = regexp.MustCompile(`[\p{L}.]\.\s+(?:19|20)\d{2}[a-z]?\.\s|\.\s*\((?:19|20)\d{2}[a-z]?\)\.`)
)

const (
	// minCitationEntries is how many entries make a list.
	minCitationEntries = 3
	// maxCitationEntryRunes bounds one entry: longer, and the text between
	// two markers is prose.
	maxCitationEntryRunes = 700
	// authorYearLeadBytes and authorYearTailBytes bound the author list
	// before an author-year entry's year and the title and venue after it.
	authorYearLeadBytes = 200
	authorYearTailBytes = 400
)

// isCitationList reports whether at least half of text is bibliography
// entries: numbered ("[12] …", "12. …"), alphanumeric ("[ABC+19] …") or
// author-year ("Name. 2019. Title …"). The test mirrors
// isReferenceFormatBlock: a chunk that ends a conclusion and starts the
// bibliography stays body until the bibliography is most of it.
func isCitationList(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	half := len(t) / 2
	if markedEntryCoverage(t, bracketEntryRe, true) >= half ||
		markedEntryCoverage(t, alphaEntryRe, false) >= half ||
		markedEntryCoverage(t, dottedEntryRe, true) >= half {
		return true
	}
	return authorYearCoverage(t) >= half
}

// authorYearCoverage is how many bytes of t lie in author-year entries. An
// entry's year anchor sits after its author list, so each anchor covers the
// text up to the next one when that is entry-sized, the first one also the
// author list before it, and the last one the rest of its entry.
func authorYearCoverage(t string) int {
	locs := authorYearAnchorRe.FindAllStringIndex(t, -1)
	if len(locs) < minCitationEntries {
		return 0
	}
	covered := min(locs[0][0], authorYearLeadBytes)
	for i, loc := range locs {
		if i+1 == len(locs) {
			covered += min(len(t)-loc[0], authorYearTailBytes)
			break
		}
		if gap := locs[i+1][0] - loc[0]; gap <= maxCitationEntryRunes {
			covered += gap
		}
	}
	return covered
}

// markedEntryCoverage is how many bytes of t lie in entries opened by
// marker: the text from one marker to the next (or to the end), when it is
// entry-sized and carries a year. With numbered, the entries' numbers must
// mostly run upward in small steps, as a reference list's do. It is 0 below
// minCitationEntries entries.
func markedEntryCoverage(t string, marker *regexp.Regexp, numbered bool) int {
	locs := marker.FindAllStringSubmatchIndex(t, -1)
	if len(locs) < minCitationEntries {
		return 0
	}
	covered, entries := 0, 0
	var nums []int
	for i, loc := range locs {
		end := len(t)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		seg := t[loc[0]:end]
		if n := utf8.RuneCountInString(seg); n < 20 || n > maxCitationEntryRunes || !yearRe.MatchString(seg) {
			continue
		}
		covered += len(seg)
		entries++
		if numbered && len(loc) >= 4 && loc[2] >= 0 {
			var n int
			fmt.Sscanf(t[loc[2]:loc[3]], "%d", &n)
			nums = append(nums, n)
		}
	}
	if entries < minCitationEntries {
		return 0
	}
	if numbered {
		rising := 0
		for i := 1; i < len(nums); i++ {
			if d := nums[i] - nums[i-1]; d >= 1 && d <= 3 {
				rising++
			}
		}
		// At least two of three steps go up by one to three.
		if 3*rising < 2*(len(nums)-1) {
			return 0
		}
	}
	return covered
}

// ── Bibliographic questions ─────────────────────────────────────────────

// bibliographicQuestionRe recognises a question about who wrote, published
// or cites a paper, which a bibliography passage can answer.
var bibliographicQuestionRe = phraseRe(
	`who (?:wrote|authored|are the authors|is the author|published)`, `authors? of`, `written by`, `authored by`,
	`(?:which|what) (?:venue|conference|journal|workshop|year|publisher)`,
	`published (?:in|at|by|where|when)`, `when (?:was|were) .{0,80}(?:published|written|released)`,
	`(?:where|in which) .{0,80}published`,
	`cites?`, `cited`, `citing`, `citations?`, `bibliograph\pL*`, `reference list`, `list of references`,
	// German, French, Spanish
	`wer hat .{0,80}geschrieben`, `zitier\pL*`, `qui a [ée]crit`, `cit[ée]e?s?`, `qui[ée]n escribi[óo]`, `citad[oa]s?`, `cita[ns]?`,
)

// isBibliographicQuestion reports whether question asks a bibliographic
// fact, so that passages from a bibliography keep their weight.
func isBibliographicQuestion(question string) bool {
	return bibliographicQuestionRe.MatchString(question)
}
