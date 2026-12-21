package user

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/zotero"
)

// accountExport is the takeout file's shape: amberglow.json inside the
// archive, or the whole response with ?format=json.
//
// One JSON document rather than a zip of CSVs: the interesting part of this
// library is the relationships (which highlight is on which paper, which
// sources an answer cited), and a flat table per entity loses them. Version is
// first so anything reading the file can branch on it before parsing the rest.
//
// Version 2 added abstracts, tags and citation keys on each document, the
// collection tree, and Files: where each paper's PDF sits in the archive.
type accountExport struct {
	Version       int                       `json:"version"`
	ExportedAt    time.Time                 `json:"exported_at"`
	Account       accountExportIdentity     `json:"account"`
	Profile       *db.UserProfile           `json:"profile"`
	Documents     []db.Document             `json:"documents"`
	Collections   []db.Collection           `json:"collections"`
	Highlights    []db.ExportedHighlight    `json:"highlights"`
	Notes         []db.ExportedNote         `json:"notes"`
	Conversations []db.ExportedConversation `json:"conversations"`
	// Files maps a document id to its PDF's path inside the archive. Absent
	// from the JSON-only export, which carries no files.
	Files map[string]string `json:"files,omitempty"`
	// MissingFiles names papers whose PDF is stored but could not be read
	// while the archive was built.
	MissingFiles []string `json:"missing_files,omitempty"`
}

const accountExportVersion = 2

type accountExportIdentity struct {
	// Email is the account key (user_id), under its historical name.
	Email       string `json:"email"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	// AccountEmail is the notification address and consent.
	AccountEmail *db.AccountEmail `json:"account_email,omitempty"`
	// SignInMethods are the identities linked to the account.
	SignInMethods []db.Identity `json:"sign_in_methods"`
}

// exportFilenameSafe strips anything that would be awkward in a Content-
// Disposition filename, so an address with quotes or a slash cannot break out
// of the header.
var exportFilenameSafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// exportAccountHandler serves everything the account holds.
//
// This is the counterpart to DELETE /account: closing an account must not
// mean losing the library rather than taking it somewhere else.
//
// The default is a .zip a Zotero user would recognise: a Zotero RDF file with
// the PDFs beside it (what Zotero's own "Export Files" produces), plus
// amberglow.json with everything RDF has no place for — highlights as data,
// conversations, the profile. Zotero imports the RDF directly, and the same
// archive uploaded to this app's Zotero import restores the library,
// highlights included. ?format=json returns amberglow.json on its own.
func exportAccountHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	if c.Query("format") == "json" {
		WriteAccountExport(c, u.Email, u.Name)
		return
	}
	WriteAccountArchive(c, u.Email, u.Name)
}

// exportGatherError is a failure to read the account, with the message the
// reader is shown.
type exportGatherError struct {
	public string
	err    error
}

func (e *exportGatherError) Error() string { return e.public + ": " + e.err.Error() }

// gatherAccountExport reads everything the account holds. Every query runs
// before a byte of the response is written, so a failure is still a clean 500
// rather than a truncated download.
//
// The per-document extras come back beside the export: their blob names are
// storage details the archive needs to find the PDFs, not account data.
func gatherAccountExport(userID, name string) (*accountExport, map[string]db.DocumentExportExtras, error) {
	fail := func(public string, err error) (*accountExport, map[string]db.DocumentExportExtras, error) {
		return nil, nil, &exportGatherError{public: public, err: err}
	}

	documents, err := db.ListDocumentsByUserID(userID)
	if err != nil {
		return fail("failed to gather the library", err)
	}
	if documents == nil {
		documents = []db.Document{}
	}
	ids := make([]string, len(documents))
	for i, d := range documents {
		ids[i] = d.ID
	}
	extras, err := db.ListDocumentExportExtras(ids)
	if err != nil {
		return fail("failed to gather the library", err)
	}
	tags, err := db.ListTagsForDocuments(userID, ids)
	if err != nil {
		return fail("failed to gather tags", err)
	}
	for i := range documents {
		d := &documents[i]
		e := extras[d.ID]
		d.Abstract = e.Abstract
		d.CitationKey = e.CitationKey
		d.Tags = tags[d.ID]
		if d.Tags == nil {
			d.Tags = []db.Tag{}
		}
	}
	collections, err := db.ListCollectionsByOwnerID(userID)
	if err != nil {
		return fail("failed to gather collections", err)
	}
	if collections == nil {
		collections = []db.Collection{}
	}
	highlights, err := db.ListHighlightsByUser(userID)
	if err != nil {
		return fail("failed to gather highlights", err)
	}
	notes, err := db.ListNotesByUser(userID)
	if err != nil {
		return fail("failed to gather notes", err)
	}
	conversations, err := db.ListConversationsFullByUser(userID)
	if err != nil {
		return fail("failed to gather conversations", err)
	}
	profile, err := db.GetUserProfile(userID)
	if err != nil {
		return fail("failed to gather the profile", err)
	}
	identities, err := db.ListIdentities(userID)
	if err != nil {
		return fail("failed to gather your sign-in methods", err)
	}
	var accountEmail *db.AccountEmail
	if e, err := db.GetAccountEmail(userID); err == nil {
		accountEmail = &e
	}

	export := &accountExport{
		Version:    accountExportVersion,
		ExportedAt: time.Now().UTC(),
		Account: accountExportIdentity{
			Email:         userID,
			Name:          name,
			DisplayName:   db.GetDisplayName(userID),
			AccountEmail:  accountEmail,
			SignInMethods: identities,
		},
		Profile:       profile,
		Documents:     documents,
		Collections:   collections,
		Highlights:    highlights,
		Notes:         notes,
		Conversations: conversations,
	}
	return export, extras, nil
}

func respondGatherError(c *gin.Context, err error) {
	logging.Ctx(c.Request.Context()).Errorf("[export] %v", err)
	msg := "failed to build the export"
	var ge *exportGatherError
	if errors.As(err, &ge) {
		msg = ge.public
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": msg})
}

func exportFilename(userID, ext string) string {
	return fmt.Sprintf("amberglow-export-%s-%s.%s",
		exportFilenameSafe.ReplaceAllString(userID, "_"),
		time.Now().UTC().Format("2006-01-02"), ext)
}

// WriteAccountExport serves userID's takeout file as one JSON download, with
// no PDFs. Shared with the admin console, which exports on a user's behalf.
func WriteAccountExport(c *gin.Context, userID, name string) {
	payload, _, err := gatherAccountExport(userID, name)
	if err != nil {
		respondGatherError(c, err)
		return
	}
	body, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[export] marshal: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to build the export"})
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", exportFilename(userID, "json")))
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

// openExportPDF opens a stored PDF for the archive. A variable so tests can
// serve PDFs without blob storage.
var openExportPDF = func(ctx context.Context, blobName string) (io.ReadCloser, error) {
	if !blob.Enabled() {
		return nil, errors.New("blob storage not configured")
	}
	return blob.Open(ctx, blobName)
}

// exportPDFTimeout bounds one PDF's download from storage, so a stalled read
// cannot hold the archive open for ever.
const exportPDFTimeout = 10 * time.Minute

// Paths inside the archive.
const (
	archiveRDF    = "amberglow-library.rdf"
	archiveJSON   = zotero.SidecarFile
	archiveReadme = "README.txt"
)

// WriteAccountArchive streams userID's whole account as a .zip: the PDFs,
// a Zotero RDF file that references them, and amberglow.json.
//
// The archive is streamed rather than built first: a library of a few hundred
// papers is gigabytes, which would not fit in memory and would leave the
// browser waiting in silence. The PDFs go first and the RDF and JSON last, so
// those two only reference files that actually made it into the archive.
func WriteAccountArchive(c *gin.Context, userID, name string) {
	ctx := c.Request.Context()
	payload, extras, err := gatherAccountExport(userID, name)
	if err != nil {
		respondGatherError(c, err)
		return
	}

	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", exportFilename(userID, "zip")))
	c.Header("Cache-Control", "no-store")
	// Proxies must not buffer a multi-gigabyte body before passing it on.
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	zw := zip.NewWriter(c.Writer)
	files := map[string]string{}
	var missing []string
	for _, d := range payload.Documents {
		// Only the PDFs this account uploaded. A collaborator's upload into a
		// collection the account owns is listed with its metadata, but the
		// file is theirs to take with them, not this account's.
		blobName := extras[d.ID].BlobName
		if blobName == "" || d.UserID != userID {
			continue
		}
		p := archivePDFPath(d)
		ok, err := copyPDFIntoArchive(ctx, zw, p, blobName)
		if err != nil {
			// The entry was started, so the archive is now corrupt: stop
			// rather than hand over a file that looks whole. This is almost
			// always the reader going away mid-download.
			logging.Ctx(ctx).Warnf("[export] archive aborted at doc %s: %v", d.ID, err)
			return
		}
		if !ok {
			missing = append(missing, d.ID)
			continue
		}
		files[d.ID] = p
	}
	payload.Files = files
	payload.MissingFiles = missing

	if err := writeArchiveMetadata(zw, payload); err != nil {
		logging.Ctx(ctx).Warnf("[export] archive metadata: %v", err)
		return
	}
	if err := zw.Close(); err != nil {
		logging.Ctx(ctx).Warnf("[export] archive close: %v", err)
	}
}

// copyPDFIntoArchive adds one stored PDF. ok is false when the PDF could not
// be opened, in which case nothing was written; err is set only once the
// entry has been started and the archive can no longer be trusted.
func copyPDFIntoArchive(ctx context.Context, zw *zip.Writer, name, blobName string) (ok bool, err error) {
	fctx, cancel := context.WithTimeout(ctx, exportPDFTimeout)
	defer cancel()
	r, err := openExportPDF(fctx, blobName)
	if err != nil {
		logging.Ctx(ctx).Warnf("[export] open pdf %s: %v", blobName, err)
		return false, nil
	}
	defer r.Close()
	// PDFs are already compressed; deflating them again costs CPU for
	// nothing.
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.Now().UTC()})
	if err != nil {
		return false, err
	}
	if _, err := io.Copy(w, r); err != nil {
		return false, err
	}
	return true, nil
}

func writeArchiveMetadata(zw *zip.Writer, payload *accountExport) error {
	add := func(name string, write func(io.Writer) error) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now().UTC()})
		if err != nil {
			return err
		}
		return write(w)
	}
	if err := add(archiveReadme, func(w io.Writer) error {
		_, err := io.WriteString(w, archiveReadmeText(payload))
		return err
	}); err != nil {
		return err
	}
	items, cols := zoteroExportLibrary(payload)
	if err := add(archiveRDF, func(w io.Writer) error { return zotero.WriteRDF(w, items, cols) }); err != nil {
		return err
	}
	return add(archiveJSON, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(payload)
	})
}

func archiveReadmeText(p *accountExport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Amberglow export, %s\n\n", p.ExportedAt.Format("2 January 2006"))
	fmt.Fprintf(&b, "%d papers, %d PDFs, %d highlights, %d notes, %d conversations.\n\n",
		len(p.Documents), len(p.Files), len(p.Highlights), len(p.Notes), len(p.Conversations))
	b.WriteString(`What is in here

  amberglow-library.rdf  Your library in Zotero RDF: metadata, collections,
                         tags, notes, citation keys, and a "Highlights" note
                         on each paper you highlighted.
  files/                 The PDFs, one folder per paper.
  amberglow.json         Everything, as data: also the highlights themselves
                         (colour, style, page, surrounding text), your
                         conversations and your profile.

Importing into Zotero

  Unzip this file, then in Zotero choose File > Import..., pick
  "A file", and select amberglow-library.rdf. Zotero copies the PDFs
  from the files/ folder.

Importing back into Amberglow

  Upload this .zip as it is under Import > Zotero. Papers, PDFs,
  collections, tags, notes, citation keys and highlights are restored.
  Conversations are kept in amberglow.json for your records; they are not
  re-imported.
`)
	if len(p.MissingFiles) > 0 {
		fmt.Fprintf(&b, "\n%d PDF(s) could not be read while this export was built and are\nmissing; their ids are listed under missing_files in amberglow.json.\n", len(p.MissingFiles))
	}
	return b.String()
}

// archiveFileSafe keeps a PDF's file name portable across Windows, macOS and
// Linux, and free of anything that could step out of its folder.
var archiveFileSafe = regexp.MustCompile(`[\x00-\x1f<>:"/\\|?*]+`)

// archivePDFPath is where a document's PDF sits in the archive: a folder per
// document, as Zotero lays its exports out, so two papers both called
// "paper.pdf" do not collide.
func archivePDFPath(d db.Document) string {
	name := strings.TrimSpace(archiveFileSafe.ReplaceAllString(d.FileName, "_"))
	name = strings.Trim(name, ". ")
	if name == "" {
		name = "paper"
	}
	if !strings.EqualFold(path.Ext(name), ".pdf") {
		name = strings.TrimSuffix(name, path.Ext(name)) + ".pdf"
	}
	if len(name) > 150 {
		name = name[:146] + ".pdf"
	}
	return "files/" + d.ID + "/" + name
}

// zoteroExportLibrary maps the account onto the Zotero RDF writer's model.
func zoteroExportLibrary(p *accountExport) ([]zotero.ExportItem, []zotero.ExportCollection) {
	notesByDoc := map[string][]string{}
	for _, n := range p.Notes {
		if h := noteHTML(n.Markdown); h != "" {
			notesByDoc[n.DocumentID] = append(notesByDoc[n.DocumentID], h)
		}
	}
	highlightsByDoc := map[string][]db.ExportedHighlight{}
	for _, h := range p.Highlights {
		highlightsByDoc[h.DocumentID] = append(highlightsByDoc[h.DocumentID], h)
	}

	items := make([]zotero.ExportItem, 0, len(p.Documents))
	for _, d := range p.Documents {
		it := zotero.ExportItem{
			Key:            d.ID,
			ItemType:       zoteroItemType(d),
			Title:          firstNonEmpty(strings.TrimSpace(d.Description), strings.TrimSuffix(d.FileName, path.Ext(d.FileName))),
			Creators:       exportCreators(d),
			Abstract:       d.Abstract,
			Date:           exportDate(d),
			Venue:          d.Venue,
			Volume:         d.Volume,
			Number:         d.Number,
			Pages:          d.Pages,
			Publisher:      d.Publisher,
			DOI:            d.DOI,
			URL:            d.SourceURL,
			AccessDate:     d.AccessDate,
			CitationKey:    d.CitationKey,
			Edition:        d.WorkFields["edition"],
			ISBN:           d.WorkFields["ISBN"],
			Place:          d.WorkFields["publisher-place"],
			Genre:          d.WorkFields["genre"],
			Event:          d.WorkFields["event-title"],
			Notes:          notesByDoc[d.ID],
			CollectionKeys: d.CollectionIDs,
		}
		for _, t := range d.Tags {
			it.Tags = append(it.Tags, t.Name)
		}
		if hs := highlightsByDoc[d.ID]; len(hs) > 0 {
			it.Notes = append(it.Notes, highlightsNoteHTML(hs))
		}
		if f, ok := p.Files[d.ID]; ok {
			it.Attachment = &zotero.ExportAttachment{Path: f, Title: "Full Text PDF", MimeType: "application/pdf"}
		}
		items = append(items, it)
	}

	cols := make([]zotero.ExportCollection, 0, len(p.Collections))
	for _, c := range p.Collections {
		ec := zotero.ExportCollection{Key: c.ID, Name: c.Name}
		if c.ParentID != nil {
			ec.ParentKey = *c.ParentID
		}
		cols = append(cols, ec)
	}
	return items, cols
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// exportDate is the publication date as precisely as the row knows it: the
// full date of a dated web page while it agrees with the year, else the year.
func exportDate(d db.Document) string {
	if pd := strings.TrimSpace(d.PubDate); pd != "" && strings.HasPrefix(pd, strings.TrimSpace(d.PubYear)) {
		return pd
	}
	return d.PubYear
}

func zoteroItemType(d db.Document) string {
	// A paper imported from Zotero keeps the type Zotero gave it, so a web
	// page or a program goes back as one. Zotero's own types are lowerCamel;
	// an RDF element name ("Article") is not one and is not written back.
	if t := d.ItemType; t != "" && t[0] >= 'a' && t[0] <= 'z' {
		return t
	}
	switch {
	case d.VenueType == "conference":
		return "conferencePaper"
	case d.Venue != "":
		return "journalArticle"
	case d.IsResearchPaper:
		return "preprint"
	default:
		return "document"
	}
}

// exportCreators returns the paper's authors, split into given and family
// names: from the structured creators when the paper has them, else from the
// display string.
func exportCreators(d db.Document) []zotero.Person {
	var out []zotero.Person
	for _, c := range d.Creators {
		if c.Role != "" && c.Role != db.RoleAuthor {
			continue
		}
		family := c.Family
		if family == "" {
			family = c.Literal
		}
		if strings.TrimSpace(c.Given+family) != "" {
			out = append(out, zotero.Person{Given: c.Given, Family: family})
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, name := range strings.Split(d.Authors, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if i := strings.LastIndex(name, " "); i > 0 {
			out = append(out, zotero.Person{Given: name[:i], Family: name[i+1:]})
		} else {
			out = append(out, zotero.Person{Family: name})
		}
	}
	return out
}

// noteHTML returns a paper's notes as HTML. The notes pane stores HTML; rows
// written before it did hold plain text, which is escaped into paragraphs.
func noteHTML(stored string) string {
	s := strings.TrimSpace(stored)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "<") {
		return s
	}
	var b strings.Builder
	for _, para := range strings.Split(s, "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		b.WriteString("<p>")
		b.WriteString(strings.ReplaceAll(html.EscapeString(para), "\n", "<br>"))
		b.WriteString("</p>")
	}
	return b.String()
}

// highlightsNoteHTML renders a paper's highlights as one Zotero note, so a
// Zotero user sees them on the item.
func highlightsNoteHTML(hs []db.ExportedHighlight) string {
	sorted := append([]db.ExportedHighlight(nil), hs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].PageNumber < sorted[j].PageNumber })
	var b strings.Builder
	b.WriteString(`<h1 ` + zotero.HighlightsNoteMarker + `>Highlights</h1>`)
	for _, h := range sorted {
		b.WriteString("<blockquote><p>")
		b.WriteString(html.EscapeString(strings.TrimSpace(h.SelectedText)))
		b.WriteString("</p></blockquote><p><em>")
		if h.PageNumber > 0 {
			b.WriteString("p. " + strconv.Itoa(h.PageNumber) + " · ")
		}
		b.WriteString(html.EscapeString(h.Color))
		if h.Style != "" && h.Style != "highlight" {
			b.WriteString(" " + html.EscapeString(h.Style))
		}
		b.WriteString("</em>")
		if note := strings.TrimSpace(h.Note); note != "" {
			b.WriteString(" — ")
			b.WriteString(strings.ReplaceAll(html.EscapeString(note), "\n", "<br>"))
		}
		b.WriteString("</p>")
	}
	return b.String()
}
