package rag

import (
	"hash/fnv"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// BM25 saturation constants.
//   - bm25K1 controls term-frequency saturation.
//   - bm25B controls length normalisation strength.
//   - bm25AvgDL is a fixed expected token count per chunk (small-corpus
//     pragmatic choice — revisit if metrics show systemic length bias).
const (
	bm25K1    = 1.2
	bm25B     = 0.75
	bm25AvgDL = 300.0
)

// stopWords is a standard ~150-word English stop-word list extended with
// academic-document filler (`paper`, `figure`, `table`, `section`, `et`,
// `al`, `eg`, `ie`). Words shorter than 2 characters are filtered separately
// in TextToSparseVector.
var stopWords = map[string]bool{
	"a": true, "about": true, "above": true, "after": true, "again": true,
	"against": true, "all": true, "am": true, "an": true, "and": true,
	"any": true, "are": true, "as": true, "at": true, "be": true,
	"because": true, "been": true, "before": true, "being": true, "below": true,
	"between": true, "both": true, "but": true, "by": true, "can": true,
	"could": true, "did": true, "do": true, "does": true, "doing": true,
	"down": true, "during": true, "each": true, "few": true, "for": true,
	"from": true, "further": true, "had": true, "has": true, "have": true,
	"having": true, "he": true, "her": true, "here": true, "hers": true,
	"herself": true, "him": true, "himself": true, "his": true, "how": true,
	"i": true, "if": true, "in": true, "into": true, "is": true,
	"it": true, "its": true, "itself": true, "just": true, "me": true,
	"more": true, "most": true, "my": true, "myself": true, "no": true,
	"nor": true, "not": true, "now": true, "of": true, "off": true,
	"on": true, "once": true, "only": true, "or": true, "other": true,
	"our": true, "ours": true, "ourselves": true, "out": true, "over": true,
	"own": true, "same": true, "she": true, "should": true, "so": true,
	"some": true, "such": true, "than": true, "that": true, "the": true,
	"their": true, "theirs": true, "them": true, "themselves": true, "then": true,
	"there": true, "these": true, "they": true, "this": true, "those": true,
	"through": true, "to": true, "too": true, "under": true, "until": true,
	"up": true, "very": true, "was": true, "we": true, "were": true,
	"what": true, "when": true, "where": true, "which": true, "while": true,
	"who": true, "whom": true, "why": true, "will": true, "with": true,
	"would": true, "you": true, "your": true, "yours": true, "yourself": true,
	"yourselves": true,
	// Academic / paper-specific filler.
	"paper": true, "figure": true, "table": true, "section": true,
	"et": true, "al": true, "eg": true, "ie": true,
}

// compoundIdentRe matches compound ISA identifiers: tokens that contain at least
// one dot or underscore separator and consist of alphanumeric segments
// (e.g. "CR0.PE", "IA32_EFER.LME", "CPUID.07H.00H:EBX.SGX").
// The colon variant covers CPUID leaf:register notation.
var compoundIdentRe = regexp.MustCompile(`[A-Za-z0-9]+(?:[._:][A-Za-z0-9]+)+`)

// hashToken computes two 32-bit indices for a lowercased token via the high
// and low halves of FNV-64a (double-feature hashing). The qdrant Go client
// accepts only []uint32 sparse indices, so we emit two features per token,
// dropping collision probability from ~1/2^32 to ~1/2^64. See item 3 of
// rag-improvements-todo.md.
func hashToken(tok string) (uint32, uint32) {
	h := fnv.New64a()
	h.Write([]byte(strings.ToLower(tok)))
	s := h.Sum64()
	return uint32(s >> 32), uint32(s & 0xffffffff)
}

// TextToSparseVector tokenizes text and returns BM25-saturated, length-
// normalised term-frequency sparse vectors. Each surviving token contributes
// to two indices (double-feature hashing); IDF is applied server-side by
// Qdrant (Modifier_Idf).
//
// Compound ISA identifiers (CR0.PE, IA32_EFER.LME, CPUID.07H.00H:EBX.SGX)
// are extracted as single tokens in addition to their constituent parts,
// preserving their compound meaning for exact-match BM25 queries.
func TextToSparseVector(text string) (indices []uint32, values []float32) {
	lower := strings.ToLower(text)

	tf := make(map[uint32]int)
	tokenCount := 0

	for _, match := range compoundIdentRe.FindAllString(lower, -1) {
		h1, h2 := hashToken(match)
		tf[h1]++
		tf[h2]++
		tokenCount++
	}

	tokens := strings.FieldsFunc(lower, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, tok := range tokens {
		if len(tok) < 2 || stopWords[tok] {
			continue
		}
		h1, h2 := hashToken(tok)
		tf[h1]++
		tf[h2]++
		tokenCount++
	}

	if len(tf) == 0 {
		return nil, nil
	}

	// BM25 length-normalised saturated TF:
	//   value = tf * (k1+1) / (tf + k1 * (1 - b + b * len/avgdl))
	lenNorm := 1 - bm25B + bm25B*float64(tokenCount)/bm25AvgDL

	indices = make([]uint32, 0, len(tf))
	values = make([]float32, 0, len(tf))
	for idx, count := range tf {
		f := float64(count)
		v := f * (bm25K1 + 1) / (f + bm25K1*lenNorm)
		indices = append(indices, idx)
		values = append(values, float32(v))
	}

	sortSparseByIndex(indices, values)
	return indices, values
}

func sortSparseByIndex(indices []uint32, values []float32) {
	sort.Sort(sparseVec{indices: indices, values: values})
}

type sparseVec struct {
	indices []uint32
	values  []float32
}

func (s sparseVec) Len() int           { return len(s.indices) }
func (s sparseVec) Less(i, j int) bool { return s.indices[i] < s.indices[j] }
func (s sparseVec) Swap(i, j int) {
	s.indices[i], s.indices[j] = s.indices[j], s.indices[i]
	s.values[i], s.values[j] = s.values[j], s.values[i]
}
