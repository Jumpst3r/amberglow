package crossref

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// WorkCSL fetches the Crossref record for a DOI and returns it as a CSL-JSON
// item: the form the citation pipeline caches and renders from. It returns nil
// with no error when Crossref has no record for the DOI (a DataCite DOI, say).
//
// The /works endpoint is used rather than Crossref's CSL transform, whose output
// is less consistently shaped; the mapping below is the one place that knows
// Crossref's field names.
func (c *Client) WorkCSL(ctx context.Context, doi string) (json.RawMessage, error) {
	doi = strings.TrimSpace(doi)
	if doi == "" {
		return nil, fmt.Errorf("crossref: empty DOI")
	}
	if !plausibleDOI(doi) {
		return nil, fmt.Errorf("crossref: %q is not a DOI", doi)
	}
	// Escaped, but with its slashes kept: /works/10.1038/nature14539 is the
	// form Crossref documents.
	body, err := c.get(ctx, baseURL+"/works/"+strings.ReplaceAll(url.PathEscape(doi), "%2F", "/"))
	if err != nil || body == nil {
		return nil, err
	}
	var parsed struct {
		Message fullWork `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("crossref: unmarshal work: %w", err)
	}
	item := parsed.Message.toCSL()
	if item == nil {
		return nil, nil
	}
	return json.Marshal(item)
}

// fullWork is the part of a Crossref work record a citation needs.
// https://api.crossref.org/swagger-ui/index.html#/Works/get_works__doi_
type fullWork struct {
	DOI                 string       `json:"DOI"`
	Type                string       `json:"type"`
	Subtype             string       `json:"subtype"`
	Title               []string     `json:"title"`
	Subtitle            []string     `json:"subtitle"`
	ContainerTitle      []string     `json:"container-title"`
	ShortContainerTitle []string     `json:"short-container-title"`
	Author              []fullAuthor `json:"author"`
	Editor              []fullAuthor `json:"editor"`
	Translator          []fullAuthor `json:"translator"`
	Issued              rawIssued    `json:"issued"`
	PublishedPrint      rawIssued    `json:"published-print"`
	PublishedOnline     rawIssued    `json:"published-online"`
	Volume              string       `json:"volume"`
	Issue               string       `json:"issue"`
	Page                string       `json:"page"`
	ArticleNumber       string       `json:"article-number"`
	Publisher           string       `json:"publisher"`
	PublisherLocation   string       `json:"publisher-location"`
	ISSN                []string     `json:"ISSN"`
	ISBN                []string     `json:"ISBN"`
	EditionNumber       string       `json:"edition-number"`
	Institution         []struct {
		Name string `json:"name"`
	} `json:"institution"`
}

type fullAuthor struct {
	Given  string `json:"given"`
	Family string `json:"family"`
	Suffix string `json:"suffix"`
	Name   string `json:"name"`
}

// CSLName and CSLItem mirror the CSL-JSON the rest of the pipeline reads. Only
// the fields Crossref can fill are declared.
type CSLName struct {
	Family  string `json:"family,omitempty"`
	Given   string `json:"given,omitempty"`
	Suffix  string `json:"suffix,omitempty"`
	Literal string `json:"literal,omitempty"`
}

type CSLItem struct {
	Type                string    `json:"type"`
	Genre               string    `json:"genre,omitempty"`
	Title               string    `json:"title,omitempty"`
	ContainerTitle      string    `json:"container-title,omitempty"`
	ContainerTitleShort string    `json:"container-title-short,omitempty"`
	Author              []CSLName `json:"author,omitempty"`
	Editor              []CSLName `json:"editor,omitempty"`
	Translator          []CSLName `json:"translator,omitempty"`
	Issued              *struct {
		DateParts [][]int `json:"date-parts"`
	} `json:"issued,omitempty"`
	Volume         string `json:"volume,omitempty"`
	Issue          string `json:"issue,omitempty"`
	Page           string `json:"page,omitempty"`
	Publisher      string `json:"publisher,omitempty"`
	PublisherPlace string `json:"publisher-place,omitempty"`
	ISSN           string `json:"ISSN,omitempty"`
	ISBN           string `json:"ISBN,omitempty"`
	Edition        string `json:"edition,omitempty"`
	DOI            string `json:"DOI,omitempty"`
	URL            string `json:"URL,omitempty"`
}

// cslTypes maps Crossref work types to CSL types.
var cslTypes = map[string]string{
	"journal-article":     "article-journal",
	"proceedings-article": "paper-conference",
	"book-chapter":        "chapter",
	"book-section":        "chapter",
	"book-part":           "chapter",
	"reference-entry":     "entry",
	"book":                "book",
	"monograph":           "book",
	"edited-book":         "book",
	"reference-book":      "book",
	"book-set":            "book",
	"report":              "report",
	"report-component":    "report",
	"dissertation":        "thesis",
	"posted-content":      "article",
	"dataset":             "dataset",
	"standard":            "standard",
	"peer-review":         "review",
}

func (w fullWork) toCSL() *CSLItem {
	title := first(w.Title)
	if title == "" {
		return nil
	}
	// Crossref splits "Title: Subtitle"; styles expect it whole.
	if sub := first(w.Subtitle); sub != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(sub)) {
		title = strings.TrimRight(title, " :") + ": " + sub
	}
	item := &CSLItem{
		Type:                cslTypes[w.Type],
		Title:               title,
		ContainerTitle:      first(w.ContainerTitle),
		ContainerTitleShort: first(w.ShortContainerTitle),
		Author:              cslNames(w.Author),
		Editor:              cslNames(w.Editor),
		Translator:          cslNames(w.Translator),
		Volume:              strings.TrimSpace(w.Volume),
		Issue:               strings.TrimSpace(w.Issue),
		Page:                strings.TrimSpace(w.Page),
		Publisher:           strings.TrimSpace(w.Publisher),
		PublisherPlace:      strings.TrimSpace(w.PublisherLocation),
		ISSN:                first(w.ISSN),
		ISBN:                first(w.ISBN),
		Edition:             strings.TrimSpace(w.EditionNumber),
		DOI:                 strings.TrimSpace(w.DOI),
	}
	if item.Type == "" {
		item.Type = "document"
	}
	if item.DOI != "" {
		item.URL = "https://doi.org/" + item.DOI
	}
	// An article number stands in for pages in journals that have none.
	if item.Page == "" {
		item.Page = strings.TrimSpace(w.ArticleNumber)
	}
	// A preprint's repository (bioRxiv, Research Square, …) is its publisher
	// for citation purposes; Crossref names it as the institution.
	if w.Type == "posted-content" {
		if w.Subtype == "" || w.Subtype == "preprint" {
			item.Genre = "Preprint"
		}
		if inst := w.Institution; len(inst) > 0 && strings.TrimSpace(inst[0].Name) != "" {
			item.Publisher = strings.TrimSpace(inst[0].Name)
		}
	}
	// "issued" is Crossref's earliest known date; fall back to the print and
	// online dates for records that lack it.
	for _, d := range []rawIssued{w.Issued, w.PublishedPrint, w.PublishedOnline} {
		if parts := validDateParts(d.DateParts); parts != nil {
			item.Issued = &struct {
				DateParts [][]int `json:"date-parts"`
			}{DateParts: [][]int{parts}}
			break
		}
	}
	return item
}

func first(values []string) string {
	for _, v := range values {
		if v = strings.Join(strings.Fields(v), " "); v != "" {
			return v
		}
	}
	return ""
}

func cslNames(authors []fullAuthor) []CSLName {
	var out []CSLName
	for _, a := range authors {
		given, family := strings.TrimSpace(a.Given), strings.TrimSpace(a.Family)
		switch {
		case family != "":
			out = append(out, CSLName{Family: family, Given: given, Suffix: strings.TrimSpace(a.Suffix)})
		case given != "":
			out = append(out, CSLName{Literal: given})
		case strings.TrimSpace(a.Name) != "":
			out = append(out, CSLName{Literal: strings.TrimSpace(a.Name)})
		}
	}
	return out
}

// validDateParts returns the first date's parts when it has a plausible year,
// and month and day only while they are in range.
func validDateParts(parts [][]int) []int {
	if len(parts) == 0 || len(parts[0]) == 0 {
		return nil
	}
	p := parts[0]
	if p[0] < 1000 || p[0] > 9999 {
		return nil
	}
	out := []int{p[0]}
	if len(p) > 1 && p[1] >= 1 && p[1] <= 12 {
		out = append(out, p[1])
		if len(p) > 2 && p[2] >= 1 && p[2] <= 31 {
			out = append(out, p[2])
		}
	}
	return out
}

// Year is the four-digit year of a CSL item's issued date, or "".
func (i CSLItem) Year() string {
	if i.Issued == nil || len(i.Issued.DateParts) == 0 || len(i.Issued.DateParts[0]) == 0 {
		return ""
	}
	return strconv.Itoa(i.Issued.DateParts[0][0])
}

// WorksByISBN returns the Crossref records that carry an ISBN, as CSL-JSON
// items, at most rows of them. A book is registered under its ISBN, but so
// can be each of its chapters; the caller picks the one it wants. nil with no
// error when Crossref has none.
func (c *Client) WorksByISBN(ctx context.Context, isbn string, rows int) ([]json.RawMessage, error) {
	isbn = strings.TrimSpace(isbn)
	if isbn == "" {
		return nil, fmt.Errorf("crossref: empty ISBN")
	}
	if rows <= 0 || rows > 20 {
		rows = 10
	}
	q := url.Values{}
	q.Set("filter", "isbn:"+isbn)
	q.Set("rows", strconv.Itoa(rows))
	body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
	if err != nil || body == nil {
		return nil, err
	}
	return cslItemsFromWorks(body)
}

// cslItemsFromWorks reads a /works list response as CSL-JSON items.
func cslItemsFromWorks(body []byte) ([]json.RawMessage, error) {
	var parsed struct {
		Message struct {
			Items []fullWork `json:"items"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("crossref: unmarshal works list: %w", err)
	}
	var out []json.RawMessage
	for _, w := range parsed.Message.Items {
		item := w.toCSL()
		if item == nil {
			continue
		}
		raw, err := json.Marshal(item)
		if err != nil {
			continue
		}
		out = append(out, raw)
	}
	return out, nil
}
