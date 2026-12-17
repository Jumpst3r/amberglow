// Package oafetch is the open-access fetcher behind the Discover page's import
// button (resolve-unpaywall + import-from-url), shared with the batch
// importers (Zotero, .bib/.ris), which only know a DOI, an arXiv id or a URL
// for most of what they import.
//
// Two sources are consulted, cheapest first: an arXiv id needs no lookup, and
// any other DOI goes through Unpaywall. Downloads are limited to the import
// hosts, to copies whose licence lets anyone redistribute them (license.go),
// and go through the egress client; a paper whose only copy is on a
// publisher site is imported without its PDF, which is the right outcome for
// a page that would serve HTML or a paywall anyway.
package oafetch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/netegress"
	"github.com/Jumpst3r/amberglow/backend/staging"
)

// unpaywallEmail is the contact address Unpaywall requires on every call,
// taken from CONTACT_EMAIL. Without one, Unpaywall lookups are skipped.
func unpaywallEmail() string { return strings.TrimSpace(os.Getenv("CONTACT_EMAIL")) }

// MaxPDFBytes bounds one downloaded copy; the same ceiling as an uploaded PDF.
const MaxPDFBytes = 200 << 20

const (
	lookupTimeout   = 10 * time.Second
	downloadTimeout = 90 * time.Second
)

var (
	lookupClient   = netegress.Client(lookupTimeout)
	downloadClient = ImportClient(downloadTimeout)
)

// Swappable in tests.
var (
	unpaywallBase = "https://api.unpaywall.org/v2/"
	arxivPDFBase  = "https://arxiv.org/pdf/"
	arxivAbsBase  = "https://arxiv.org/abs/"
)

var (
	// New-style (2101.00001, optional version) and old-style (cs/0101001) ids.
	arxivNewID = regexp.MustCompile(`(?i)(?:arxiv[:/ ]\s*|abs/|pdf/)?(\d{4}\.\d{4,5})(?:v\d+)?`)
	arxivOldID = regexp.MustCompile(`(?i)(?:arxiv[:/ ]\s*|abs/|pdf/)([a-z\-]+(?:\.[A-Z]{2})?/\d{7})(?:v\d+)?`)
)

// ArxivID extracts an arXiv identifier from free text: an arxiv.org URL, an
// "arXiv:2101.00001" reference, or an arXiv DOI (10.48550/arXiv.2101.00001).
// Returns "" when nothing in s looks like one. Only text that mentions arXiv
// is considered, so a bare "1234.56789" in a page range is not mistaken for
// an id.
func ArxivID(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || !strings.Contains(strings.ToLower(s), "arxiv") {
		return ""
	}
	if m := arxivNewID.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	if m := arxivOldID.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

// importHosts are the hosts a one-click open-access import downloads from:
// the Discover page's import button and the batch importers. Narrower than the
// process-wide egress allowlist on purpose — these serve the paper itself as
// a plain PDF at a stable URL.
var importHosts = map[string]bool{
	"arxiv.org":        true,
	"www.arxiv.org":    true,
	"export.arxiv.org": true,
	"biorxiv.org":      true,
	"www.biorxiv.org":  true,
	"medrxiv.org":      true,
	"www.medrxiv.org":  true,
}

// ImportHostAllowed reports whether a one-click import may download from host.
func ImportHostAllowed(host string) bool { return importHosts[strings.ToLower(host)] }

// ImportCheckRedirect is the redirect policy for downloads from the import
// hosts: a redirect is followed only to another import host, over http(s)
// with no explicit port, and is then checked against the process-wide egress
// allowlist as well. The egress allowlist alone is wider than what a reader
// may ask the server to fetch, so it is not enough on its own.
func ImportCheckRedirect(req *http.Request, via []*http.Request) error {
	u := req.URL
	if (u.Scheme != "http" && u.Scheme != "https") || u.Port() != "" || !ImportHostAllowed(u.Hostname()) {
		return fmt.Errorf("redirect to a host outside the open-access import hosts")
	}
	return netegress.CheckRedirect(req, via)
}

// ImportClient is an HTTP client for downloads from the import hosts: the
// egress-checked transport with ImportCheckRedirect as its redirect policy.
func ImportClient(timeout time.Duration) *http.Client {
	c := netegress.Client(timeout)
	c.CheckRedirect = ImportCheckRedirect
	return c
}

// ImportHostsLabel names the import hosts for an error message.
const ImportHostsLabel = "arxiv.org, biorxiv.org, medrxiv.org"

// Location is what Unpaywall knows about a DOI's open-access copy.
type Location struct {
	IsOA bool
	// PDFURL is a direct PDF link, preferring one on an import host so the
	// caller can actually fetch it; nil when there is none.
	PDFURL     *string
	LandingURL *string
	// License is the licence Unpaywall gives for the PDFURL location, as
	// Unpaywall spells it ("cc-by", "publisher-specific-oa", …); "" for none.
	License string
	// PublisherLicense is the licence of the published version on the
	// publisher's own site (Unpaywall host_type "publisher", version
	// "publishedVersion"), "" when there is no such open-access copy. It is
	// the only Unpaywall licence that describes the publisher's file: a
	// preprint's licence in a repository does not carry over to it.
	PublisherLicense string
}

// ErrUnpaywall wraps a lookup that failed for reasons other than "no record".
type ErrUnpaywall struct{ Msg string }

func (e *ErrUnpaywall) Error() string { return e.Msg }

// Resolve finds a DOI's open-access copy for the one-click import. An arXiv
// DOI (10.48550/arXiv.*) is answered from the id alone: arXiv serves every
// paper at a stable PDF URL, and Unpaywall knows only some arXiv DOIs, so
// asking it would turn freely licensed preprints into "No PDF". Whether the copy
// may be fetched is still the licence check's to decide. Anything else goes
// to Unpaywall.
func Resolve(ctx context.Context, doi string) (Location, error) {
	if id := ArxivID(doi); id != "" {
		pdf, landing := arxivPDFBase+id, arxivAbsBase+id
		return Location{IsOA: true, PDFURL: &pdf, LandingURL: &landing}, nil
	}
	return Lookup(ctx, doi)
}

// Lookup asks Unpaywall for a DOI's open-access locations. A DOI Unpaywall
// does not know is not an error: it returns a zero Location.
func Lookup(ctx context.Context, doi string) (Location, error) {
	var out Location
	email := unpaywallEmail()
	if email == "" {
		// Unpaywall refuses calls without a contact address. Treat the DOI as
		// one with no known open-access copy rather than as a failure.
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	u := unpaywallBase + url.PathEscape(strings.TrimSpace(doi)) + "?email=" + url.QueryEscape(email)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return out, &ErrUnpaywall{"failed to build request"}
	}
	resp, err := lookupClient.Do(req)
	if err != nil {
		return out, &ErrUnpaywall{"failed to reach Unpaywall"}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return out, nil
	}
	if resp.StatusCode != http.StatusOK {
		return out, &ErrUnpaywall{fmt.Sprintf("Unpaywall returned %d", resp.StatusCode)}
	}
	type oaLocation struct {
		URLForPDF         *string `json:"url_for_pdf"`
		URLForLandingPage *string `json:"url_for_landing_page"`
		License           *string `json:"license"`
		HostType          string  `json:"host_type"`
		Version           string  `json:"version"`
	}
	var payload struct {
		IsOA           bool         `json:"is_oa"`
		BestOALocation *oaLocation  `json:"best_oa_location"`
		OALocations    []oaLocation `json:"oa_locations"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return out, &ErrUnpaywall{"failed to parse Unpaywall response"}
	}
	out.IsOA = payload.IsOA
	locs := payload.OALocations
	if payload.BestOALocation != nil {
		locs = append([]oaLocation{*payload.BestOALocation}, locs...)
		out.LandingURL = payload.BestOALocation.URLForLandingPage
	}
	for _, l := range locs {
		if l.HostType == "publisher" && l.Version == "publishedVersion" && deref(l.License) != "" {
			out.PublisherLicense = *l.License
			break
		}
	}
	// The best location is often the publisher's, which an import cannot
	// fetch; a repository copy on an import host is the one worth offering.
	for _, l := range locs {
		if l.URLForPDF == nil {
			continue
		}
		if pu, err := url.Parse(*l.URLForPDF); err == nil && ImportHostAllowed(pu.Hostname()) {
			out.PDFURL = l.URLForPDF
			out.License = deref(l.License)
			if l.URLForLandingPage != nil {
				out.LandingURL = l.URLForLandingPage
			}
			return out, nil
		}
	}
	for _, l := range locs {
		if l.URLForPDF != nil {
			out.PDFURL = l.URLForPDF
			out.License = deref(l.License)
			if out.LandingURL == nil {
				out.LandingURL = l.URLForLandingPage
			}
			break
		}
	}
	return out, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// PDFURL returns an importable open-access PDF URL for the paper, or "" when
// there is none: an arXiv id needs no lookup, anything else goes to Unpaywall.
func PDFURL(ctx context.Context, doi, arxivID string, useUnpaywall bool) string {
	if arxivID == "" {
		arxivID = ArxivID(doi)
	}
	if arxivID != "" {
		return arxivPDFBase + arxivID
	}
	doi = strings.TrimSpace(doi)
	if !useUnpaywall || !strings.HasPrefix(doi, "10.") {
		return ""
	}
	loc, err := Lookup(ctx, doi)
	if err != nil || loc.PDFURL == nil {
		return ""
	}
	if pu, err := url.Parse(*loc.PDFURL); err != nil || !ImportHostAllowed(pu.Hostname()) {
		return ""
	}
	return *loc.PDFURL
}

// Download fetches pdfURL into a new temp file and returns its path and the
// copy's licence. The caller owns the file. A copy whose licence does not
// allow the server to fetch it is refused with a *RestrictedError before
// anything is downloaded; anything that is not a PDF, or is larger than
// MaxPDFBytes, is refused too.
func Download(ctx context.Context, pdfURL string) (string, License, error) {
	lic, err := CheckImportable(ctx, pdfURL)
	if err != nil {
		return "", lic, err
	}
	path, err := download(ctx, pdfURL)
	return path, lic, err
}

func download(ctx context.Context, pdfURL string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	resp, err := Get(ctx, downloadClient, pdfURL, http.Header{"Accept": {"application/pdf"}})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download returned HTTP %d", resp.StatusCode)
	}
	dir := filepath.Join(os.TempDir(), "techno-rag-oafetch")
	if err := staging.EnsureDir(dir); err != nil {
		return "", err
	}
	path := filepath.Join(dir, uuid.New().String()+".pdf")
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, MaxPDFBytes+1))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(path)
		if copyErr != nil {
			return "", copyErr
		}
		return "", closeErr
	}
	if n > MaxPDFBytes {
		os.Remove(path)
		return "", fmt.Errorf("PDF exceeds %d MB", MaxPDFBytes>>20)
	}
	if !looksLikePDF(path) {
		os.Remove(path)
		return "", fmt.Errorf("%s did not serve a PDF", resp.Request.URL.Hostname())
	}
	return path, nil
}

// Fetch finds and downloads an open-access PDF in one step, if its licence
// lets the server do so. Returns the temp file's path and the URL it came
// from, or ("", "") when there is none to be had; why not is not interesting
// to a batch import, which records the paper without its PDF either way (and
// the reader can attach one they downloaded themselves).
func Fetch(ctx context.Context, doi, arxivID string, useUnpaywall bool) (string, string) {
	u := PDFURL(ctx, doi, arxivID, useUnpaywall)
	if u == "" {
		return "", ""
	}
	path, _, err := Download(ctx, u)
	if err != nil {
		return "", ""
	}
	return path, u
}

// looksLikePDF checks for the %PDF- header in the first kilobyte, which the
// spec allows to be preceded by junk.
func looksLikePDF(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 1024)
	n, _ := io.ReadFull(f, head)
	return bytes.Contains(head[:n], []byte("%PDF-"))
}
