package rag

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

// The metadata evaluation set: leading pages of the kinds of PDF the library
// ingests, each with what a careful reader would extract. The offline test
// (work_eval_test.go) checks the pattern checks against it on every build;
// hosted/cmd/metadataeval runs the model over it, to compare prompt or model changes.

// WorkEvalCase is one document of the evaluation set.
type WorkEvalCase struct {
	Name string `json:"name"`
	// Pages is the text of the leading pages, page 1 first, as pdftotext
	// gives it.
	Pages []string `json:"pages"`
	// LastPage is the text of the last page, for a PDF longer than Pages.
	LastPage string `json:"last_page,omitempty"`
	// Info is the PDF's document information, when the case has any.
	Info   map[string]string `json:"info,omitempty"`
	Expect WorkEvalExpect    `json:"expect"`
}

// WorkEvalExpect is what the extractor should answer. Strings are compared
// case-insensitively; a field left out is not checked. Date, when present,
// must match exactly ("" meaning the extractor must give none).
type WorkEvalExpect struct {
	// ItemType is the expected type ("" for none); AltTypes are answers also
	// accepted, for documents a reader could fairly type either way.
	ItemType        string   `json:"item_type"`
	AltTypes        []string `json:"alt_types,omitempty"`
	IsResearchPaper *bool    `json:"is_research_paper,omitempty"`
	TitleContains   string   `json:"title_contains,omitempty"`
	AuthorsContains []string `json:"authors_contains,omitempty"`
	// AuthorsExclude are fragments that must not be in the authors
	// (affiliations, e-mail addresses, supervisors).
	AuthorsExclude    []string `json:"authors_exclude,omitempty"`
	Publisher         *string  `json:"publisher,omitempty"`
	PublisherContains string   `json:"publisher_contains,omitempty"`
	Number            string   `json:"number,omitempty"`
	NumberContains    string   `json:"number_contains,omitempty"`
	VersionContains   string   `json:"version_contains,omitempty"`
	Date              *string  `json:"date,omitempty"`
	GenreContains     string   `json:"genre_contains,omitempty"`
	ISBN              string   `json:"isbn,omitempty"`
	// Extra are the type's other facts (InferredMetadata.Extra), each
	// checked as "contains".
	Extra map[string]string `json:"extra,omitempty"`
}

// AcceptsType reports whether t is an acceptable item type for the case.
func (e WorkEvalExpect) AcceptsType(t string) bool {
	return t == e.ItemType || slices.Contains(e.AltTypes, t)
}

// LoadWorkEvalCases reads an evaluation set. Unknown fields are an error, so
// a misspelt expectation is not silently unchecked.
func LoadWorkEvalCases(path string) ([]WorkEvalCase, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var set struct {
		Cases []WorkEvalCase `json:"cases"`
	}
	if err := dec.Decode(&set); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i, c := range set.Cases {
		if c.Name == "" || len(c.Pages) == 0 {
			return nil, fmt.Errorf("%s: case %d has no name or no pages", path, i)
		}
	}
	return set.Cases, nil
}

// Input is the case as the extractor reads a PDF.
func (c WorkEvalCase) Input() WorkInput {
	return WorkInput{Text: strings.Join(c.Pages, "\f") + "\f", Info: c.Info, LastPage: c.LastPage}
}

// WorkEvalField names a checked field, for per-field accuracy.
type WorkEvalField string

const (
	EvalItemType  WorkEvalField = "item_type"
	EvalPaper     WorkEvalField = "is_research_paper"
	EvalTitle     WorkEvalField = "title"
	EvalAuthors   WorkEvalField = "authors"
	EvalPublisher WorkEvalField = "publisher"
	EvalNumber    WorkEvalField = "number"
	EvalVersion   WorkEvalField = "version"
	EvalDate      WorkEvalField = "date"
	EvalGenre     WorkEvalField = "genre"
	EvalISBN      WorkEvalField = "isbn"
	// EvalExtra is the type's other facts (venue, place, edition, event, …).
	EvalExtra WorkEvalField = "extra"
)

// WorkEvalCheck is the result of checking one field.
type WorkEvalCheck struct {
	Field WorkEvalField
	OK    bool
	// Detail says what was wrong, "" when OK.
	Detail string
}

// Score checks an extraction against the case's expectations, one result per
// field the case checks.
func (e WorkEvalExpect) Score(m InferredMetadata) []WorkEvalCheck {
	var out []WorkEvalCheck
	check := func(f WorkEvalField, ok bool, format string, args ...any) {
		c := WorkEvalCheck{Field: f, OK: ok}
		if !ok {
			c.Detail = fmt.Sprintf(format, args...)
		}
		out = append(out, c)
	}
	has := func(s, sub string) bool { return strings.Contains(strings.ToLower(s), strings.ToLower(sub)) }

	check(EvalItemType, e.AcceptsType(m.ItemType), "item_type %q, want %q (or %v)", m.ItemType, e.ItemType, e.AltTypes)
	if e.IsResearchPaper != nil {
		check(EvalPaper, m.IsResearchPaper == *e.IsResearchPaper, "is_research_paper %v, want %v", m.IsResearchPaper, *e.IsResearchPaper)
	}
	if e.TitleContains != "" {
		check(EvalTitle, has(m.Description, e.TitleContains), "title %q lacks %q", m.Description, e.TitleContains)
	}
	if len(e.AuthorsContains) > 0 || len(e.AuthorsExclude) > 0 {
		var missing, extra []string
		for _, a := range e.AuthorsContains {
			if !has(m.Authors, a) {
				missing = append(missing, a)
			}
		}
		for _, a := range e.AuthorsExclude {
			if has(m.Authors, a) {
				extra = append(extra, a)
			}
		}
		check(EvalAuthors, len(missing) == 0 && len(extra) == 0, "authors %q: missing %v, should not have %v", m.Authors, missing, extra)
	}
	switch {
	case e.Publisher != nil:
		check(EvalPublisher, strings.EqualFold(m.Publisher, *e.Publisher), "publisher %q, want %q", m.Publisher, *e.Publisher)
	case e.PublisherContains != "":
		check(EvalPublisher, has(m.Publisher, e.PublisherContains), "publisher %q lacks %q", m.Publisher, e.PublisherContains)
	}
	switch {
	case e.Number != "":
		check(EvalNumber, strings.EqualFold(m.Number, e.Number), "number %q, want %q", m.Number, e.Number)
	case e.NumberContains != "":
		check(EvalNumber, has(m.Number, e.NumberContains), "number %q lacks %q", m.Number, e.NumberContains)
	}
	if e.VersionContains != "" {
		check(EvalVersion, has(m.Version, e.VersionContains), "version %q lacks %q", m.Version, e.VersionContains)
	}
	if e.Date != nil {
		check(EvalDate, m.Date == *e.Date, "date %q, want %q", m.Date, *e.Date)
	}
	if e.GenreContains != "" {
		check(EvalGenre, has(m.Genre, e.GenreContains), "genre %q lacks %q", m.Genre, e.GenreContains)
	}
	if e.ISBN != "" {
		check(EvalISBN, m.ISBN == e.ISBN, "isbn %q, want %q", m.ISBN, e.ISBN)
	}
	for _, k := range slices.Sorted(maps.Keys(e.Extra)) {
		check(EvalExtra, has(m.Extra[k], e.Extra[k]), "%s %q lacks %q", k, m.Extra[k], e.Extra[k])
	}
	return out
}

// AsAnswer is the case's expectations as a model would answer them: what
// the offline test feeds through the pattern checks, to make sure they never
// overturn a right answer.
func (e WorkEvalExpect) AsAnswer() modelAnswer {
	a := modelAnswer{ItemType: e.ItemType, Description: e.TitleContains, Authors: strings.Join(e.AuthorsContains, ", "),
		Number: e.Number, Genre: e.GenreContains}
	if a.ItemType == "" {
		a.ItemType = unknownItemType
	}
	if e.IsResearchPaper != nil {
		a.IsScholarly = *e.IsResearchPaper
	}
	if e.Publisher != nil {
		a.Publisher = *e.Publisher
	} else {
		a.Publisher = e.PublisherContains
	}
	if a.Number == "" {
		a.Number = e.NumberContains
	}
	if e.Date != nil {
		a.Date = *e.Date
	}
	a.Version = e.VersionContains
	a.ContainerTitle = e.Extra["venue"]
	a.Volume = e.Extra["volume"]
	a.Pages = e.Extra["pages"]
	a.Place = e.Extra["publisher-place"]
	a.Edition = e.Extra["edition"]
	a.Series = e.Extra["collection-title"]
	a.EventTitle = e.Extra["event-title"]
	a.EventPlace = e.Extra["event-place"]
	return a
}
