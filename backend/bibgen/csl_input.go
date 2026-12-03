package bibgen

import (
	"encoding/json"
	"strconv"
	"strings"
)

// ── Cached CSL-JSON reader ────────────────────────────────────
//
// documents.raw_csl holds the upstream record for a paper's DOI as CSL-JSON.
// Like the cached BibTeX it only fills what the row leaves empty. CSL-JSON in
// the wild is loosely typed — a title can be a string or a list, a volume a
// string or a number — so the reader accepts either.

// flexString reads a JSON string, number, or list of strings (taking the
// first non-empty one) as a string.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*f = flexString(strings.Join(strings.Fields(s), " "))
		return nil
	}
	var n json.Number
	if json.Unmarshal(b, &n) == nil {
		*f = flexString(n.String())
		return nil
	}
	var list []string
	if json.Unmarshal(b, &list) == nil {
		for _, v := range list {
			if v = strings.Join(strings.Fields(v), " "); v != "" {
				*f = flexString(v)
				break
			}
		}
		return nil
	}
	// Anything else (an object, null) reads as empty rather than failing the
	// whole record.
	return nil
}

type cslInputName struct {
	Family              flexString `json:"family"`
	Given               flexString `json:"given"`
	NonDroppingParticle flexString `json:"non-dropping-particle"`
	DroppingParticle    flexString `json:"dropping-particle"`
	Suffix              flexString `json:"suffix"`
	Literal             flexString `json:"literal"`
}

type cslInputDate struct {
	DateParts [][]json.Number `json:"date-parts"`
}

type cslRecord struct {
	Type                flexString     `json:"type"`
	Genre               flexString     `json:"genre"`
	Title               flexString     `json:"title"`
	ContainerTitle      flexString     `json:"container-title"`
	ContainerTitleShort flexString     `json:"container-title-short"`
	CollectionTitle     flexString     `json:"collection-title"`
	Author              []cslInputName `json:"author"`
	Editor              []cslInputName `json:"editor"`
	Translator          []cslInputName `json:"translator"`
	Issued              cslInputDate   `json:"issued"`
	Volume              flexString     `json:"volume"`
	Issue               flexString     `json:"issue"`
	Number              flexString     `json:"number"`
	Page                flexString     `json:"page"`
	Publisher           flexString     `json:"publisher"`
	PublisherPlace      flexString     `json:"publisher-place"`
	ISSN                flexString     `json:"ISSN"`
	ISBN                flexString     `json:"ISBN"`
	Edition             flexString     `json:"edition"`
	DOI                 flexString     `json:"DOI"`
	// PrimaryClass is not CSL: it is the arXiv subject class ("cs.CR") the
	// arXiv lookup caches alongside the record, for BibTeX's primaryclass.
	PrimaryClass flexString `json:"primary-class"`
}

// parseCSL reads a cached record. Anything that is not a JSON object — an
// empty cache, the "{}" marker for a lookup that found nothing, a corrupt
// value — reads as an empty record.
func parseCSL(raw string) cslRecord {
	var rec cslRecord
	if raw = strings.TrimSpace(raw); strings.HasPrefix(raw, "{") {
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			return cslRecord{}
		}
	}
	return rec
}

// date returns the issued year and month (0 when absent or out of range).
func (c cslRecord) date() (year string, month int) {
	if len(c.Issued.DateParts) == 0 || len(c.Issued.DateParts[0]) == 0 {
		return "", 0
	}
	parts := c.Issued.DateParts[0]
	y, err := strconv.Atoi(string(parts[0]))
	if err != nil || y < 1000 || y > 9999 {
		return "", 0
	}
	if len(parts) > 1 {
		if m, err := strconv.Atoi(string(parts[1])); err == nil && m >= 1 && m <= 12 {
			month = m
		}
	}
	return strconv.Itoa(y), month
}

func (c cslRecord) names(list []cslInputName, role string) []Author {
	var out []Author
	for _, n := range list {
		a := Author{Role: role, Suffix: string(n.Suffix)}
		switch {
		case n.Literal != "":
			a.Literal = string(n.Literal)
		case n.Family != "":
			a.Last = strings.TrimSpace(strings.Join([]string{string(n.NonDroppingParticle), string(n.Family)}, " "))
			a.First = strings.TrimSpace(strings.Join([]string{string(n.Given), string(n.DroppingParticle)}, " "))
		case n.Given != "":
			a.Last = string(n.Given)
		default:
			continue
		}
		out = append(out, a)
	}
	return out
}

// entryTypeFromCSL maps a CSL type onto the BibTeX entry types Reference uses.
func entryTypeFromCSL(t string) string {
	switch t {
	case "article-journal", "article-magazine", "article-newspaper":
		return "article"
	case "paper-conference":
		return "inproceedings"
	case "chapter", "entry", "entry-encyclopedia", "entry-dictionary":
		return "incollection"
	case "book":
		return "book"
	case "thesis":
		return "phdthesis"
	case "report":
		return "techreport"
	}
	return ""
}

// isPreprint reports whether the record describes a preprint: CSL's "article"
// type, which Crossref uses for posted content, marked as a preprint.
func (c cslRecord) isPreprint() bool {
	return c.Type == "article" && strings.EqualFold(string(c.Genre), "preprint")
}
