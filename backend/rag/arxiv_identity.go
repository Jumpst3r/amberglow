package rag

import (
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// ── Knowing a paper is an arXiv preprint ──────────────────────
//
// A paper uploaded from arXiv rarely records its identifier as a DOI: the
// stamp in the margin of page 1 is not one, and DBLP may not cover it. The
// identifier still says which work the paper is and when it was first posted,
// which is what the title search needs to tell the paper's published version
// from an unrelated record that happens to share its title.

var (
	// arxivFileName is a PDF saved under arXiv's own name: "1312.6114v11.pdf".
	arxivFileName = regexp.MustCompile(`^(\d{4}\.\d{4,5})(?:v\d+)?\.pdf$`)
	// arxivURLPath is the id in an arxiv.org address: /abs/<id>, /pdf/<id>,
	// optionally versioned and with ".pdf".
	arxivURLPath = regexp.MustCompile(`^/(?:abs|pdf|html)/((?:\d{4}\.\d{4,5})|(?:[a-z-]+(?:\.[A-Za-z-]+)?/\d{7}))(?:v\d+)?(?:\.pdf)?/?$`)
)

// ArxivIDFromStamp returns the arXiv identifier stamped on a first page
// ("arXiv:1312.6114v11 [stat.ML] 10 Dec 2022"), without its version, or "".
func ArxivIDFromStamp(page1 string) string {
	if m := arxivPattern.FindStringSubmatch(page1); m != nil {
		return m[1]
	}
	return ""
}

// ArxivIDOfDocument returns the arXiv identifier a document row carries, or
// "": its DOI when that is arXiv's, the arxiv.org address it was saved from,
// an arXiv file name, or the eprint of its BibTeX entry.
func ArxivIDOfDocument(d *db.Document) string {
	if d == nil {
		return ""
	}
	if id := arxivIDFromDOI(d.DOI); id != "" {
		return stripArxivVersion(id)
	}
	if id := arxivIDFromURL(d.SourceURL); id != "" {
		return id
	}
	if m := arxivFileName.FindStringSubmatch(strings.TrimSpace(path.Base(d.FileName))); m != nil {
		return m[1]
	}
	if raw := strings.TrimSpace(d.RawBibtex); raw != "" {
		eprint := strings.TrimSpace(extractBibtexField(raw, "eprint"))
		prefix := strings.ToLower(strings.TrimSpace(extractBibtexField(raw, "archiveprefix")))
		if eprint != "" && (prefix == "" || prefix == "arxiv") && arxivIDPattern.MatchString(eprint) {
			return stripArxivVersion(eprint)
		}
	}
	return ""
}

func arxivIDFromURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if host != "arxiv.org" && host != "export.arxiv.org" {
		return ""
	}
	if m := arxivURLPath.FindStringSubmatch(u.Path); m != nil {
		return m[1]
	}
	return ""
}

var arxivVersionSuffix = regexp.MustCompile(`v\d+$`)

func stripArxivVersion(id string) string {
	return arxivVersionSuffix.ReplaceAllString(strings.TrimSpace(id), "")
}

// sameArxivID reports whether two arXiv identifiers name the same paper,
// whatever version either carries.
func sameArxivID(a, b string) bool {
	a, b = stripArxivVersion(a), stripArxivVersion(b)
	return a != "" && strings.EqualFold(a, b)
}

// arxivYear is the year an arXiv identifier was assigned: "1312.6114" was
// posted in December 2013, "hep-th/9901001" in January 1999. 0 when the id
// has no date in it.
func arxivYear(id string) int {
	id = stripArxivVersion(id)
	yy := ""
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		// Old style: <archive>/YYMMNNN, 1991 to March 2007.
		if rest := id[i+1:]; len(rest) == 7 {
			yy = rest[:2]
		}
	} else if dot := strings.IndexByte(id, '.'); dot == 4 {
		// New style: YYMM.NNNN(N), from April 2007.
		yy = id[:2]
	}
	n, err := strconv.Atoi(yy)
	if yy == "" || err != nil {
		return 0
	}
	if n >= 91 {
		return 1900 + n
	}
	return 2000 + n
}
