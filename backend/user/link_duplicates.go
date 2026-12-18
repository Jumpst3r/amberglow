package user

import (
	"regexp"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/dedup"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
)

// signalArxivID marks a duplicate found by the arXiv identifier a link names.
const signalArxivID = "arxiv_id"

// Indirections over the lookups that leave the server, so tests can tell
// whether a request reached them.
var (
	checkImportable = oafetch.CheckImportable
	resolveOA       = oafetch.Resolve
)

// preprintDOIRe finds the DOI in a bioRxiv or medRxiv link
// (biorxiv.org/content/10.1101/2020.01.01.123456v2).
var preprintDOIRe = regexp.MustCompile(`(?i)(?:bio|med)rxiv\.org/content/(10\.1101/[0-9]+(?:\.[0-9]+)*)`)

// linkDOI is the DOI a paper link carries in itself: arXiv's DOI for an arXiv
// link, the DOI in a bioRxiv or medRxiv address, else "".
func linkDOI(link string) string {
	if id := oafetch.ArxivID(link); id != "" {
		return "10.48550/arXiv." + id
	}
	if m := preprintDOIRe.FindStringSubmatch(link); m != nil {
		return m[1]
	}
	return ""
}

// localDuplicate looks for a paper already in the user's library that a
// pasted link or DOI names, from what the library itself holds: the arXiv
// identifier in the link or DOI, the DOI, and the title and authors the
// caller sent with it. It asks no outside service, so it runs before any
// lookup that could be slow or fail: a paper the reader already has is
// reported as such even while those lookups are down.
func localDuplicate(userID, link, doi, title, authors string) (*dedup.Match, error) {
	id := oafetch.ArxivID(link)
	if id == "" {
		id = oafetch.ArxivID(doi)
	}
	if id != "" {
		docs, err := db.FindDocumentsByArxivIDAndUser(id, userID)
		if err != nil {
			return nil, err
		}
		if len(docs) > 0 {
			d := docs[0]
			return &dedup.Match{
				DocumentID: d.ID, Signal: signalArxivID, Score: 1, FileName: d.FileName,
				Description: d.Description, Authors: d.Authors, PubYear: d.PubYear, Venue: d.Venue, DOI: d.DOI,
			}, nil
		}
	}
	if doi == "" {
		doi = linkDOI(link)
	}
	if strings.TrimSpace(doi) == "" && strings.TrimSpace(title) == "" {
		return nil, nil
	}
	dup, m, err := dedup.IsDuplicate(dedup.Candidate{DOI: doi, Title: title, Authors: linkAuthors(authors)}, userID)
	if err != nil || !dup {
		return nil, err
	}
	return m, nil
}

// etAlRe is a trailing "et al." on an author list.
var etAlRe = regexp.MustCompile(`(?i)[,\s]*\bet\s+al\.?\s*$`)

// linkAuthors splits the author list a caller sends with a link. Besides the
// forms dedup.SplitAuthors reads ("A; B", "A and B", "Last, First"), callers
// send "First Last, First Last" (Discover's lists) and "Last et al." (the
// example shelf), whose first author it would otherwise misread.
func linkAuthors(raw string) []string {
	raw = etAlRe.ReplaceAllString(raw, "")
	parts := dedup.SplitAuthors(raw)
	if len(parts) != 1 || !strings.Contains(parts[0], ",") {
		return parts
	}
	names := strings.Split(parts[0], ",")
	for i, n := range names {
		n = strings.TrimSpace(n)
		// "Last, First" has a part with no space in it; a list of full
		// names has none.
		if !strings.Contains(n, " ") {
			return parts
		}
		names[i] = n
	}
	return names
}
