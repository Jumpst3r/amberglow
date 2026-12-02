package refimport

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
)

// cslItem is the part of a CSL-JSON record the importer reads. CSL-JSON is
// what Zotero ("Export Library… → CSL JSON"), Mendeley and most citation
// tools export for citeproc; strings, numbers and dates arrive in several
// shapes, so the loosely-typed fields are decoded by hand.
type cslItem struct {
	ID             any             `json:"id"`
	Type           string          `json:"type"`
	Title          string          `json:"title"`
	ContainerTitle cslString       `json:"container-title"`
	EventTitle     string          `json:"event-title"`
	Publisher      string          `json:"publisher"`
	Page           cslString       `json:"page"`
	Volume         cslString       `json:"volume"`
	Issue          cslString       `json:"issue"`
	DOI            string          `json:"DOI"`
	URL            string          `json:"URL"`
	Abstract       string          `json:"abstract"`
	Note           string          `json:"note"`
	CitationKey    string          `json:"citation-key"`
	Keyword        string          `json:"keyword"`
	Number         cslString       `json:"number"`
	Author         []cslName       `json:"author"`
	Issued         json.RawMessage `json:"issued"`
	Accessed       json.RawMessage `json:"accessed"`
}

type cslName struct {
	Family  string `json:"family"`
	Given   string `json:"given"`
	Literal string `json:"literal"`
}

// cslString accepts a string, a number, or (for container-title in some
// exporters) an array of strings.
type cslString string

func (s *cslString) UnmarshalJSON(b []byte) error {
	var str string
	if json.Unmarshal(b, &str) == nil {
		*s = cslString(str)
		return nil
	}
	var num json.Number
	if json.Unmarshal(b, &num) == nil {
		*s = cslString(num.String())
		return nil
	}
	var arr []string
	if json.Unmarshal(b, &arr) == nil && len(arr) > 0 {
		*s = cslString(arr[0])
		return nil
	}
	*s = ""
	return nil
}

// ParseCSLJSON reads a CSL-JSON export: an array of items, or a single item.
func ParseCSLJSON(raw string) ([]RefEntry, error) {
	raw = strings.TrimSpace(raw)
	var items []cslItem
	if strings.HasPrefix(raw, "{") {
		var one cslItem
		if err := json.Unmarshal([]byte(raw), &one); err != nil {
			return nil, fmt.Errorf("not CSL-JSON: %w", err)
		}
		items = []cslItem{one}
	} else if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, fmt.Errorf("not CSL-JSON: %w", err)
	}
	out := make([]RefEntry, 0, len(items))
	for _, it := range items {
		e := RefEntry{
			Title:        strings.TrimSpace(it.Title),
			Abstract:     strings.TrimSpace(it.Abstract),
			Venue:        strings.TrimSpace(firstNonEmpty(string(it.ContainerTitle), it.EventTitle)),
			VenueType:    cslVenueType(it.Type),
			ItemType:     db.ItemTypeFromCSL(it.Type),
			Publisher:    strings.TrimSpace(it.Publisher),
			Year:         cslYear(it.Issued),
			AccessDate:   cslDay(it.Accessed),
			Pages:        strings.TrimSpace(string(it.Page)),
			Volume:       strings.TrimSpace(string(it.Volume)),
			Number:       strings.TrimSpace(string(it.Issue)),
			DOI:          strings.ToLower(strings.TrimSpace(it.DOI)),
			URL:          strings.TrimSpace(it.URL),
			CitationKey:  strings.TrimSpace(it.CitationKey),
			SourceFormat: "csl-json",
		}
		if e.CitationKey == "" {
			// Better BibTeX and Zotero put the pinned key in the note
			// (Extra) as "Citation Key: …".
			for _, line := range strings.Split(it.Note, "\n") {
				line = strings.TrimSpace(line)
				if len(line) > len("citation key:") && strings.EqualFold(line[:len("citation key:")], "citation key:") {
					e.CitationKey = strings.TrimSpace(line[len("citation key:"):])
					break
				}
			}
		}
		for _, a := range it.Author {
			name := strings.TrimSpace(strings.TrimSpace(a.Given) + " " + strings.TrimSpace(a.Family))
			if name == "" {
				name = strings.TrimSpace(a.Literal)
			}
			if name != "" {
				e.Authors = append(e.Authors, name)
			}
		}
		for _, k := range strings.Split(it.Keyword, ",") {
			if k = strings.TrimSpace(k); k != "" {
				e.Tags = append(e.Tags, k)
			}
		}
		for _, src := range []string{e.URL, string(it.Number), e.DOI, it.Note} {
			if id := oafetch.ArxivID(src); id != "" {
				e.ArxivID = id
				break
			}
		}
		if e.Title == "" {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func cslVenueType(t string) string {
	switch t {
	case "article-journal", "article-magazine", "article-newspaper":
		return "journal"
	case "paper-conference":
		return "conference"
	case "thesis":
		return "thesis"
	case "report":
		return "report"
	case "article":
		// CSL's "article" is what Zotero exports a preprint as.
		return "preprint"
	}
	return ""
}

// cslYear reads issued as {"date-parts": [[2023, 4]]}, {"raw": "2023"}, or a
// literal string.
// cslDay reads a CSL date that names a day ("accessed") as ISO
// ("2026-11-30"), or its raw form; "" when there is none.
func cslDay(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var d struct {
		DateParts [][]any `json:"date-parts"`
		Raw       string  `json:"raw"`
	}
	if json.Unmarshal(raw, &d) != nil {
		return ""
	}
	if len(d.DateParts) > 0 && len(d.DateParts[0]) == 3 {
		parts := make([]int, 3)
		for i, v := range d.DateParts[0] {
			switch n := v.(type) {
			case float64:
				parts[i] = int(n)
			case string:
				parts[i], _ = strconv.Atoi(n)
			}
		}
		return fmt.Sprintf("%04d-%02d-%02d", parts[0], parts[1], parts[2])
	}
	return d.Raw
}

func cslYear(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var d struct {
		DateParts [][]any `json:"date-parts"`
		Raw       string  `json:"raw"`
		Literal   string  `json:"literal"`
	}
	if json.Unmarshal(raw, &d) == nil {
		if len(d.DateParts) > 0 && len(d.DateParts[0]) > 0 {
			switch v := d.DateParts[0][0].(type) {
			case float64:
				return fmt.Sprintf("%d", int(v))
			case string:
				return yearIn(v)
			}
		}
		if y := yearIn(d.Raw); y != "" {
			return y
		}
		return yearIn(d.Literal)
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return yearIn(s)
	}
	return ""
}

func yearIn(s string) string {
	for i := 0; i+4 <= len(s); i++ {
		w := s[i : i+4]
		ok := w[0] == '1' || w[0] == '2'
		for _, r := range w {
			if r < '0' || r > '9' {
				ok = false
			}
		}
		if ok {
			return w
		}
	}
	return ""
}
