package oafetch

// Licences: what a paper's open-access copy allows anyone to do with it.
//
// The server fetches a PDF on a reader's behalf only when the copy carries a
// licence that lets anyone copy and redistribute it (Permissive). A paper
// under any other licence, arXiv's default non-exclusive distribution licence
// included, has to come in from the reader's own browser (the extension) or as
// a file they downloaded themselves.
//
// The licence found for a paper is also recorded on its document row (see
// db.SetDocumentLicense), which is what a public conversation link is checked
// against: a page that quotes and serves papers to anyone with the link may
// only draw on papers whose licence allows that.

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Canonical licence ids. Stored on documents.license, so they must not change.
const (
	LicenseCC0               = "cc0"
	LicensePublicDomain      = "pd"
	LicenseCCBY              = "cc-by"
	LicenseCCBYSA            = "cc-by-sa"
	LicenseCCBYNC            = "cc-by-nc"
	LicenseCCBYND            = "cc-by-nd"
	LicenseCCBYNCSA          = "cc-by-nc-sa"
	LicenseCCBYNCND          = "cc-by-nc-nd"
	LicenseArxivNonexclusive = "arxiv-nonexclusive"
	LicenseArxivAssumed      = "arxiv-assumed"
	LicensePublisherSpecific = "publisher-specific-oa"
	LicenseImpliedOA         = "implied-oa"
	LicenseAllRightsReserved = "all-rights-reserved"
	LicenseOther             = "other"
)

// permissive are the licences under which anyone may copy and redistribute
// the paper, commercially or not, with at most attribution and share-alike:
// what the server needs to store a copy it fetched and to show it on a public
// page. NonCommercial and NoDerivatives licences are left out on purpose.
var permissive = map[string]bool{
	LicenseCC0:          true,
	LicensePublicDomain: true,
	LicenseCCBY:         true,
	LicenseCCBYSA:       true,
}

// Permissive reports whether the canonical licence id allows the server to
// fetch, store and publicly show the paper. An unknown or empty licence is
// not permissive.
func Permissive(id string) bool { return permissive[id] }

var licenseLabels = map[string]string{
	LicenseCC0:               "CC0",
	LicensePublicDomain:      "Public domain",
	LicenseCCBY:              "CC BY",
	LicenseCCBYSA:            "CC BY-SA",
	LicenseCCBYNC:            "CC BY-NC",
	LicenseCCBYND:            "CC BY-ND",
	LicenseCCBYNCSA:          "CC BY-NC-SA",
	LicenseCCBYNCND:          "CC BY-NC-ND",
	LicenseArxivNonexclusive: "arXiv non-exclusive distribution licence",
	LicenseArxivAssumed:      "arXiv licence (assumed, 1991–2003)",
	LicensePublisherSpecific: "Publisher-specific open-access licence",
	LicenseImpliedOA:         "Free to read, no licence stated",
	LicenseAllRightsReserved: "All rights reserved",
	LicenseOther:             "Other licence",
}

// LicenseLabel is how a licence id is named to a reader; "" for no licence.
func LicenseLabel(id string) string {
	if l, ok := licenseLabels[id]; ok {
		return l
	}
	return ""
}

// License is the licence found for one copy of a paper.
type License struct {
	// ID is the canonical id (one of the License* constants), or "" when the
	// source states none.
	ID string `json:"license"`
	// URL is the licence's own URL as the source gave it, when it gave one.
	URL string `json:"license_url,omitempty"`
	// Source names where it was read: "arxiv", "biorxiv", "medrxiv",
	// "unpaywall"; "" when nothing was found.
	Source string `json:"license_source,omitempty"`
}

// Permissive reports whether l allows the server to fetch and share the copy.
func (l License) Permissive() bool { return Permissive(l.ID) }

// Label names the licence for a reader.
func (l License) Label() string { return LicenseLabel(l.ID) }

var (
	ccURL     = regexp.MustCompile(`creativecommons\.org/licenses/([a-z\-]+)`)
	ccToken   = regexp.MustCompile(`^cc[\s\-_]*(by(?:[\s\-_]*(?:nc|nd|sa))*)`)
	ccPartsRE = regexp.MustCompile(`nc|nd|sa`)
)

// NormalizeLicense maps a licence as a source spells it onto a canonical id:
// Unpaywall's ("cc-by-nc", "publisher-specific-oa"), bioRxiv's ("cc_by_nd",
// "cc_no"), arXiv's and Crossref's licence URLs, or free text such as
// "CC BY 4.0". "" in gives "" out; anything recognisable as a licence but not
// one of the known ones is LicenseOther.
func NormalizeLicense(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	switch {
	case strings.Contains(s, "creativecommons.org/publicdomain/zero"):
		return LicenseCC0
	case strings.Contains(s, "creativecommons.org/publicdomain/mark"):
		return LicensePublicDomain
	case strings.Contains(s, "arxiv.org/licenses/nonexclusive-distrib"):
		return LicenseArxivNonexclusive
	case strings.Contains(s, "arxiv.org/licenses/assumed"):
		return LicenseArxivAssumed
	}
	if m := ccURL.FindStringSubmatch(s); m != nil {
		return ccID(m[1])
	}
	switch s {
	case "cc0", "cc-0", "cc_0", "cc zero", "cc0-1.0":
		return LicenseCC0
	case "pd", "public-domain", "public domain", "publicdomain":
		return LicensePublicDomain
	case "cc_no", "cc-no", "none", "all rights reserved", "all-rights-reserved":
		return LicenseAllRightsReserved
	case "implied-oa":
		return LicenseImpliedOA
	case "publisher-specific-oa":
		return LicensePublisherSpecific
	}
	if strings.HasPrefix(s, "cc0") {
		return LicenseCC0
	}
	if m := ccToken.FindStringSubmatch(s); m != nil {
		return ccID(m[1])
	}
	if strings.Contains(s, "specific") {
		// Unpaywall's "acs-specific: authorchoice/editors choice usage
		// agreement", "elsevier-specific: oa user license" and friends.
		return LicensePublisherSpecific
	}
	return LicenseOther
}

// ccID turns the "by-nc-sa" part of a Creative Commons licence into its id.
func ccID(code string) string {
	if !strings.HasPrefix(code, "by") {
		return LicenseOther
	}
	parts := ccPartsRE.FindAllString(code[2:], -1)
	has := map[string]bool{}
	for _, p := range parts {
		has[p] = true
	}
	switch {
	case has["nc"] && has["nd"]:
		return LicenseCCBYNCND
	case has["nc"] && has["sa"]:
		return LicenseCCBYNCSA
	case has["nc"]:
		return LicenseCCBYNC
	case has["nd"]:
		return LicenseCCBYND
	case has["sa"]:
		return LicenseCCBYSA
	}
	return LicenseCCBY
}

// ── Lookups ──────────────────────────────────────────────────────

// Swappable in tests.
var (
	arxivOAIBase   = "https://oaipmh.arxiv.org/oai"
	biorxivAPIBase = "https://api.biorxiv.org/details/"
)

// ErrLicenseLookup means the licence could not be established right now (the
// source was unreachable or answered with an error). It is not an answer: the
// caller should neither fetch the paper nor record "no licence" for it.
var ErrLicenseLookup = errors.New("could not check the paper's licence")

// RestrictedError is the refusal to fetch a copy whose licence does not allow
// the server to: the reader has to bring it in themselves.
type RestrictedError struct {
	License License
	// LandingURL is the page the reader can get the paper from.
	LandingURL string
}

func (e *RestrictedError) Error() string {
	if lbl := e.License.Label(); lbl != "" {
		return "this paper's licence (" + lbl + ") does not let Amberglow download it for you"
	}
	return "this paper has no open licence that lets Amberglow download it for you"
}

// licenseCache remembers recent answers, so the check the import button makes
// before importing, the import itself and the licence recorded on the stored
// paper cost one request to the source between them.
var licenseCache = struct {
	sync.Mutex
	m map[string]cachedLicense
}{m: map[string]cachedLicense{}}

type cachedLicense struct {
	lic License
	at  time.Time
}

const (
	licenseCacheTTL = time.Hour
	licenseCacheMax = 5000
)

func cachedLookup(key string, fn func() (License, error)) (License, error) {
	licenseCache.Lock()
	if c, ok := licenseCache.m[key]; ok && time.Since(c.at) < licenseCacheTTL {
		licenseCache.Unlock()
		return c.lic, nil
	}
	licenseCache.Unlock()
	lic, err := fn()
	if err != nil {
		return License{}, err
	}
	licenseCache.Lock()
	if len(licenseCache.m) >= licenseCacheMax {
		licenseCache.m = map[string]cachedLicense{}
	}
	licenseCache.m[key] = cachedLicense{lic: lic, at: time.Now()}
	licenseCache.Unlock()
	return lic, nil
}

// resetLicenseCache is for tests.
func resetLicenseCache() {
	licenseCache.Lock()
	licenseCache.m = map[string]cachedLicense{}
	licenseCache.Unlock()
}

var arxivVersion = regexp.MustCompile(`v\d+$`)

// ArxivLicense reads the licence of an arXiv paper from arXiv's OAI-PMH
// record, the one place arXiv publishes it. A paper submitted without
// choosing one is under arXiv's default non-exclusive distribution licence,
// which is what a record with no <license> means.
func ArxivLicense(ctx context.Context, id string) (License, error) {
	id = arxivVersion.ReplaceAllString(strings.TrimSpace(id), "")
	if id == "" {
		return License{}, nil
	}
	return cachedLookup("arxiv:"+id, func() (License, error) {
		ctx, cancel := context.WithTimeout(ctx, lookupTimeout+5*time.Second)
		defer cancel()
		u := arxivOAIBase + "?verb=GetRecord&metadataPrefix=arXiv&identifier=" + url.QueryEscape("oai:arXiv.org:"+id)
		// Through Get, so it waits its turn with the PDF downloads from arXiv.
		resp, err := Get(ctx, lookupClient, u, nil)
		if err != nil {
			return License{}, fmt.Errorf("%w: arXiv: %v", ErrLicenseLookup, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return License{}, fmt.Errorf("%w: arXiv returned %d", ErrLicenseLookup, resp.StatusCode)
		}
		var rec struct {
			Error *struct {
				Code string `xml:"code,attr"`
			} `xml:"error"`
			License *string `xml:"GetRecord>record>metadata>arXiv>license"`
			ID      string  `xml:"GetRecord>record>metadata>arXiv>id"`
		}
		if err := xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rec); err != nil {
			return License{}, fmt.Errorf("%w: arXiv: unreadable record", ErrLicenseLookup)
		}
		if rec.Error != nil {
			if rec.Error.Code == "idDoesNotExist" {
				return License{}, nil
			}
			return License{}, fmt.Errorf("%w: arXiv: %s", ErrLicenseLookup, rec.Error.Code)
		}
		if rec.ID == "" {
			return License{}, fmt.Errorf("%w: arXiv: no record", ErrLicenseLookup)
		}
		if rec.License == nil || strings.TrimSpace(*rec.License) == "" {
			return License{ID: LicenseArxivNonexclusive, URL: "http://arxiv.org/licenses/nonexclusive-distrib/1.0/", Source: "arxiv"}, nil
		}
		raw := strings.TrimSpace(*rec.License)
		return License{ID: NormalizeLicense(raw), URL: raw, Source: "arxiv"}, nil
	})
}

// BiorxivLicense reads the licence of a bioRxiv or medRxiv preprint from the
// servers' own API. server is "biorxiv" or "medrxiv".
func BiorxivLicense(ctx context.Context, server, doi string) (License, error) {
	doi = strings.TrimSpace(doi)
	if doi == "" || (server != "biorxiv" && server != "medrxiv") {
		return License{}, nil
	}
	return cachedLookup(server+":"+strings.ToLower(doi), func() (License, error) {
		ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
		defer cancel()
		resp, err := Get(ctx, lookupClient, biorxivAPIBase+server+"/"+doi+"/na/json", nil)
		if err != nil {
			return License{}, fmt.Errorf("%w: %s: %v", ErrLicenseLookup, server, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return License{}, fmt.Errorf("%w: %s returned %d", ErrLicenseLookup, server, resp.StatusCode)
		}
		var payload struct {
			Collection []struct {
				Version string `json:"version"`
				License string `json:"license"`
			} `json:"collection"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
			return License{}, fmt.Errorf("%w: %s: unreadable response", ErrLicenseLookup, server)
		}
		if len(payload.Collection) == 0 {
			return License{}, nil
		}
		// One entry per version, oldest first: the latest one is served.
		raw := strings.TrimSpace(payload.Collection[len(payload.Collection)-1].License)
		if raw == "" {
			return License{Source: server}, nil
		}
		return License{ID: NormalizeLicense(raw), URL: raw, Source: server}, nil
	})
}

// biorxivPath picks the DOI out of a bioRxiv/medRxiv content URL:
// /content/10.1101/2020.03.22.002386v3.full.pdf → 10.1101/2020.03.22.002386.
var biorxivPath = regexp.MustCompile(`(?i)/content/(?:early/\d{4}/\d{2}/\d{2}/)?(10\.1101/[0-9.]+?)(?:v\d+)?(?:\.full(?:\.pdf(?:\+html)?)?|\.abstract|\.pdf)?/?$`)

func biorxivServer(host string) string {
	switch hostKey(host) {
	case "biorxiv.org":
		return "biorxiv"
	case "medrxiv.org":
		return "medrxiv"
	}
	return ""
}

// URLLicense finds the licence of the copy at pdfURL, which must be on an
// import host: arXiv's from its OAI record, bioRxiv's and medRxiv's from their
// API. A URL it cannot tie to a paper yields an empty License.
func URLLicense(ctx context.Context, pdfURL string) (License, error) {
	pu, err := url.Parse(pdfURL)
	if err != nil || !ImportHostAllowed(pu.Hostname()) {
		return License{}, nil
	}
	if hostKey(pu.Hostname()) == "arxiv.org" {
		if id := arxivPathID(pu); id != "" {
			return ArxivLicense(ctx, id)
		}
		return License{}, nil
	}
	if server := biorxivServer(pu.Hostname()); server != "" {
		if m := biorxivPath.FindStringSubmatch(pu.Path); m != nil {
			return BiorxivLicense(ctx, server, m[1])
		}
	}
	return License{}, nil
}

// arxivPath is an arXiv paper page or PDF, and nothing else: the paper whose
// licence is checked must be the one downloaded, so the id is read only from
// a path of this exact form, never from the query, the userinfo or a path
// with more in it (an id there could name a different paper than the one
// arXiv serves).
var arxivPath = regexp.MustCompile(`(?i)^/(?:abs|pdf)/(\d{4}\.\d{4,5})(?:v\d+)?(?:\.pdf)?/?$`)

// arxivPathID is the id of the arXiv paper pu serves, "" when its path is
// not of arxivPath's form.
func arxivPathID(pu *url.URL) string {
	if m := arxivPath.FindStringSubmatch(pu.Path); m != nil {
		return m[1]
	}
	return ""
}

// landingFor is the page a reader can fetch the paper from themselves.
func landingFor(pdfURL string) string {
	pu, err := url.Parse(pdfURL)
	if err == nil && hostKey(pu.Hostname()) == "arxiv.org" {
		if id := arxivPathID(pu); id != "" {
			return "https://arxiv.org/abs/" + id
		}
	}
	if err == nil && biorxivServer(pu.Hostname()) != "" {
		if m := biorxivPath.FindStringSubmatch(pu.Path); m != nil {
			return "https://doi.org/" + m[1]
		}
	}
	return pdfURL
}

// CheckImportable decides whether the server may download pdfURL for a
// reader: the host must be an import host and the copy must carry a
// permissive licence. It returns the licence found either way, a
// *RestrictedError when the licence does not allow it, or an error wrapping
// ErrLicenseLookup when the licence could not be checked.
func CheckImportable(ctx context.Context, pdfURL string) (License, error) {
	pu, err := url.Parse(pdfURL)
	if err != nil || !ImportHostAllowed(pu.Hostname()) {
		return License{}, fmt.Errorf("not an open-access import host")
	}
	if pu.User != nil {
		return License{}, fmt.Errorf("not an open-access import host")
	}
	lic, err := URLLicense(ctx, pdfURL)
	if err != nil {
		return License{}, err
	}
	if !lic.Permissive() {
		return lic, &RestrictedError{License: lic, LandingURL: landingFor(pdfURL)}
	}
	return lic, nil
}

// WorkLicense finds the licence of a paper's open-access copy from what a
// stored document knows about it: the URL it was imported from, an arXiv id
// (on its own or inside an arXiv DOI), or a DOI, which goes to bioRxiv/medRxiv
// for their DOIs and to Unpaywall otherwise. An empty License with a nil error
// means there is none to find.
//
// From Unpaywall only the licence of the published version on the
// publisher's site is taken. A paper that reaches that step did not come from
// a preprint server, so its file is most likely the publisher's (an extension
// import from the publisher page, an upload); a CC BY preprint of the same
// work elsewhere says nothing about what may be done with that file.
func WorkLicense(ctx context.Context, doi, arxivID, sourceURL string) (License, error) {
	if sourceURL != "" {
		if pu, err := url.Parse(sourceURL); err == nil && ImportHostAllowed(pu.Hostname()) {
			if lic, err := URLLicense(ctx, sourceURL); err != nil || lic.Source != "" {
				return lic, err
			}
		}
	}
	if arxivID == "" {
		arxivID = ArxivID(doi)
	}
	if arxivID == "" && sourceURL != "" {
		// An arXiv URL names its paper by its path alone, which URLLicense
		// has already read; an id elsewhere in it names another paper.
		if pu, err := url.Parse(sourceURL); err != nil || hostKey(pu.Hostname()) != "arxiv.org" {
			arxivID = ArxivID(sourceURL)
		}
	}
	if arxivID != "" {
		return ArxivLicense(ctx, arxivID)
	}
	doi = strings.TrimSpace(doi)
	if !strings.HasPrefix(doi, "10.") {
		return License{}, nil
	}
	if strings.HasPrefix(doi, "10.1101/") {
		for _, server := range []string{"biorxiv", "medrxiv"} {
			lic, err := BiorxivLicense(ctx, server, doi)
			if err != nil {
				return License{}, err
			}
			if lic.Source != "" {
				return lic, nil
			}
		}
	}
	return cachedLookup("unpaywall-publisher:"+strings.ToLower(doi), func() (License, error) {
		loc, err := Lookup(ctx, doi)
		if err != nil {
			return License{}, fmt.Errorf("%w: %v", ErrLicenseLookup, err)
		}
		if loc.PublisherLicense == "" {
			return License{}, nil
		}
		return License{ID: NormalizeLicense(loc.PublisherLicense), Source: "unpaywall"}, nil
	})
}
