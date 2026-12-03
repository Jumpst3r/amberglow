package bibgen

import (
	"fmt"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// DiffCitations lists the fields in which two renderings of the same work's
// citation differ, as the readable strings a reviewer compares. It compares the
// CSL-JSON items, the form every styled citation is rendered from, so a change
// here is a change a user would see in some citation.
func DiffCitations(before, after Reference) []db.CitationFieldChange {
	b, a := before.CSL(), after.CSL()
	var out []db.CitationFieldChange
	add := func(field, x, y string) {
		if x != y {
			out = append(out, db.CitationFieldChange{Field: field, Before: x, After: y})
		}
	}
	add("citation-key", b.CitationKey, a.CitationKey)
	add("type", b.Type, a.Type)
	add("genre", b.Genre, a.Genre)
	add("title", b.Title, a.Title)
	add("author", namesString(b.Author), namesString(a.Author))
	add("editor", namesString(b.Editor), namesString(a.Editor))
	add("translator", namesString(b.Translator), namesString(a.Translator))
	add("contributor", namesString(b.Contributor), namesString(a.Contributor))
	add("issued", dateString(b.Issued), dateString(a.Issued))
	add("accessed", dateString(b.Accessed), dateString(a.Accessed))
	add("container-title", b.ContainerTitle, a.ContainerTitle)
	add("container-title-short", b.ContainerShort, a.ContainerShort)
	add("collection-title", b.CollectionTitle, a.CollectionTitle)
	add("volume", b.Volume, a.Volume)
	add("issue", b.Issue, a.Issue)
	add("number", b.Number, a.Number)
	add("page", b.Page, a.Page)
	add("edition", b.Edition, a.Edition)
	add("publisher", b.Publisher, a.Publisher)
	add("publisher-place", b.PublisherPlace, a.PublisherPlace)
	add("ISBN", b.ISBN, a.ISBN)
	add("ISSN", b.ISSN, a.ISSN)
	add("DOI", b.DOI, a.DOI)
	add("URL", b.URL, a.URL)
	return out
}

// namesString renders a name list as "Family, Given, Suffix; …", with a
// particle kept in front of the family name so a split is visible as a change.
func namesString(names []CSLName) string {
	parts := make([]string, 0, len(names))
	for _, n := range names {
		if n.Literal != "" {
			parts = append(parts, n.Literal)
			continue
		}
		name := strings.TrimSpace(n.NonDroppingParticle + " " + n.Family)
		if n.Given != "" {
			name += ", " + n.Given
		}
		if n.Suffix != "" {
			name += ", " + n.Suffix
		}
		parts = append(parts, name)
	}
	return strings.Join(parts, "; ")
}

// dateString renders an issued date as "2015" or "2015-05".
func dateString(d *CSLDate) string {
	if d == nil || len(d.DateParts) == 0 || len(d.DateParts[0]) == 0 {
		return ""
	}
	p := d.DateParts[0]
	if len(p) > 1 {
		return fmt.Sprintf("%04d-%02d", p[0], p[1])
	}
	return fmt.Sprintf("%04d", p[0])
}
