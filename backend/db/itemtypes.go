package db

import (
	"regexp"
	"strings"
)

// ── Kinds of work ──────────────────────────────────────────────
//
// A library entry is not always a paper. Its item type, in Zotero's
// vocabulary ("journalArticle", "report", "webpage", …), says what it is, and
// decides how it is cited and which facts the library asks for. Types group
// into a handful of kinds that the library shows and edits alike.
//
// The frontend holds the same table in frontend/src/lib/itemTypes.json;
// TestItemTypesMatchFrontend keeps the two in step.

// Kind groups item types the library treats alike.
type Kind string

const (
	// KindPaper is scholarly work an index may hold: articles, conference
	// papers, preprints, theses.
	KindPaper Kind = "paper"
	// KindWeb is a page cited by its address and the day it was read.
	KindWeb Kind = "web"
	// KindDocument is a report, standard, manual, slide deck or press
	// article: a PDF that is not a paper, cited by who issued it.
	KindDocument Kind = "document"
	// KindBook is a book or a chapter of one.
	KindBook Kind = "book"
	// KindMedia is software, data, recordings and the like.
	KindMedia Kind = "media"
)

// ItemTypeInfo describes one item type.
type ItemTypeInfo struct {
	ID    string
	Kind  Kind
	Label string
	// Pick: offered when the owner sets an entry's type by hand.
	Pick bool
}

// ItemTypes is every item type the library knows, in picker order.
var ItemTypes = []ItemTypeInfo{
	{"journalArticle", KindPaper, "Journal article", true},
	{"conferencePaper", KindPaper, "Conference paper", true},
	{"preprint", KindPaper, "Preprint", true},
	{"thesis", KindPaper, "Thesis", true},
	{"report", KindDocument, "Report", true},
	{"standard", KindDocument, "Standard", true},
	{"presentation", KindDocument, "Presentation", true},
	{"manuscript", KindDocument, "Manuscript", true},
	{"magazineArticle", KindDocument, "Magazine article", true},
	{"newspaperArticle", KindDocument, "News article", true},
	{"patent", KindDocument, "Patent", true},
	{"document", KindDocument, "Document", true},
	{"book", KindBook, "Book", true},
	{"bookSection", KindBook, "Book chapter", true},
	{"webpage", KindWeb, "Web page", true},
	{"blogPost", KindWeb, "Blog post", true},
	{"forumPost", KindWeb, "Forum post", true},
	{"dataset", KindMedia, "Dataset", true},
	{"computerProgram", KindMedia, "Software", true},
	{"videoRecording", KindMedia, "Video", true},
	{"podcast", KindMedia, "Podcast", false},
	{"audioRecording", KindMedia, "Audio", false},
	{"film", KindMedia, "Film", false},
	{"tvBroadcast", KindMedia, "TV broadcast", false},
	{"radioBroadcast", KindMedia, "Radio broadcast", false},
	{"email", KindMedia, "Email", false},
	{"instantMessage", KindMedia, "Message", false},
	{"interview", KindMedia, "Interview", false},
	{"artwork", KindMedia, "Artwork", false},
	{"map", KindMedia, "Map", false},
	{"letter", KindDocument, "Letter", false},
	{"encyclopediaArticle", KindBook, "Encyclopedia entry", false},
	{"dictionaryEntry", KindBook, "Dictionary entry", false},
}

var itemTypeByID = func() map[string]ItemTypeInfo {
	m := make(map[string]ItemTypeInfo, len(ItemTypes))
	for _, t := range ItemTypes {
		m[t.ID] = t
	}
	return m
}()

// LookupItemType returns the item type with this id, if the library knows it.
func LookupItemType(id string) (ItemTypeInfo, bool) {
	t, ok := itemTypeByID[id]
	return t, ok
}

// KnownItemType reports whether id is an item type the library knows.
func KnownItemType(id string) bool {
	_, ok := itemTypeByID[id]
	return ok
}

// IsPaperItemType reports whether an item type is scholarly work an index
// may hold, the kind enrichment looks up in DBLP and Crossref.
func IsPaperItemType(id string) bool {
	t, ok := itemTypeByID[id]
	return ok && t.Kind == KindPaper
}

// KindOf is the kind of work a document is: from its item type when that is
// one the library knows, else from what enrichment made of it.
func KindOf(d Document) Kind {
	if t, ok := itemTypeByID[d.ItemType]; ok {
		return t.Kind
	}
	if d.IsResearchPaper {
		return KindPaper
	}
	if strings.EqualFold(strings.TrimSpace(d.VenueType), "book") {
		return KindBook
	}
	return KindDocument
}

// Kind is the kind of work the document is (see KindOf).
func (d Document) Kind() Kind { return KindOf(d) }

// ── Item types from other vocabularies ──────────────────────────
//
// Reference files and upstream records type their entries in their own
// words. These read them as the library's item types, "" when the word says
// nothing more than "some work" (BibTeX @misc, CSL "document").

var bibtexItemTypes = map[string]string{
	"article":       "journalArticle",
	"inproceedings": "conferencePaper",
	"conference":    "conferencePaper",
	"proceedings":   "book",
	"book":          "book",
	"mvbook":        "book",
	"booklet":       "book",
	"inbook":        "bookSection",
	"incollection":  "bookSection",
	"phdthesis":     "thesis",
	"mastersthesis": "thesis",
	"thesis":        "thesis",
	"techreport":    "report",
	"report":        "report",
	"manual":        "report",
	"standard":      "standard",
	"patent":        "patent",
	"unpublished":   "manuscript",
	"online":        "webpage",
	"electronic":    "webpage",
	"www":           "webpage",
	"webpage":       "webpage",
	"software":      "computerProgram",
	"dataset":       "dataset",
	"video":         "videoRecording",
}

// ItemTypeFromBibTeX reads a BibTeX or biblatex entry type ("techreport").
func ItemTypeFromBibTeX(entryType string) string {
	return bibtexItemTypes[strings.ToLower(strings.TrimSpace(entryType))]
}

var risItemTypes = map[string]string{
	"JOUR":    "journalArticle",
	"JFULL":   "journalArticle",
	"EJOUR":   "journalArticle",
	"CONF":    "conferencePaper",
	"CPAPER":  "conferencePaper",
	"BOOK":    "book",
	"EBOOK":   "book",
	"EDBOOK":  "book",
	"CHAP":    "bookSection",
	"ECHAP":   "bookSection",
	"THES":    "thesis",
	"RPRT":    "report",
	"STAND":   "standard",
	"PAT":     "patent",
	"UNPB":    "manuscript",
	"MANSCPT": "manuscript",
	"SLIDE":   "presentation",
	"MGZN":    "magazineArticle",
	"NEWS":    "newspaperArticle",
	"ELEC":    "webpage",
	"WEB":     "webpage",
	"BLOG":    "blogPost",
	"DATA":    "dataset",
	"COMP":    "computerProgram",
	"VIDEO":   "videoRecording",
	"MPCT":    "videoRecording",
	"SOUND":   "audioRecording",
	"ENCYC":   "encyclopediaArticle",
	"DICT":    "dictionaryEntry",
	"PCOMM":   "letter",
	"MAP":     "map",
	"ART":     "artwork",
}

// ItemTypeFromRIS reads a RIS TY tag ("RPRT").
func ItemTypeFromRIS(ty string) string {
	return risItemTypes[strings.ToUpper(strings.TrimSpace(ty))]
}

var cslItemTypes = map[string]string{
	"article-journal":        "journalArticle",
	"paper-conference":       "conferencePaper",
	"article":                "preprint",
	"thesis":                 "thesis",
	"report":                 "report",
	"standard":               "standard",
	"patent":                 "patent",
	"manuscript":             "manuscript",
	"speech":                 "presentation",
	"article-magazine":       "magazineArticle",
	"article-newspaper":      "newspaperArticle",
	"book":                   "book",
	"chapter":                "bookSection",
	"entry-encyclopedia":     "encyclopediaArticle",
	"entry-dictionary":       "dictionaryEntry",
	"webpage":                "webpage",
	"post-weblog":            "blogPost",
	"post":                   "forumPost",
	"dataset":                "dataset",
	"software":               "computerProgram",
	"motion_picture":         "videoRecording",
	"broadcast":              "tvBroadcast",
	"song":                   "audioRecording",
	"interview":              "interview",
	"personal_communication": "letter",
	"map":                    "map",
	"graphic":                "artwork",
}

// ItemTypeFromCSL reads a CSL type ("paper-conference").
func ItemTypeFromCSL(t string) string {
	return cslItemTypes[strings.ToLower(strings.TrimSpace(t))]
}

// proceedingsTitle matches the container of a chapter that is a conference
// paper: Crossref registers the papers of LNCS and other proceedings volumes
// as book chapters.
var proceedingsTitle = regexp.MustCompile(`(?i)proceedings|lecture notes|conference|symposium|workshop|\bLNCS\b`)

// ItemTypeFromCSLRecord reads a CSL record's type as ItemTypeFromCSL does,
// except that a chapter in a proceedings volume is a conference paper.
func ItemTypeFromCSLRecord(cslType, containerTitle string) string {
	t := ItemTypeFromCSL(cslType)
	if t == "bookSection" && proceedingsTitle.MatchString(containerTitle) {
		return "conferencePaper"
	}
	return t
}

// CountTypeCandidates counts the untyped rows the type stage of the metadata
// backfill can act on: those holding a record to type them from (a BibTeX
// entry, a CSL record, a venue type), stored PDFs that are not research
// papers, which it types from their leading pages, and stored PDFs whose
// read at ingest failed. An untyped research paper with no record is left
// alone by the stage, so it is not counted; a record that turns out to name
// no type is, until a run has read it.
func CountTypeCandidates() (int, error) {
	var n int
	err := DB.QueryRow(`
		SELECT COUNT(*) FROM documents
		WHERE item_type = '' AND deleted_at IS NULL
		  AND (COALESCE(raw_bibtex, '') <> '' OR COALESCE(raw_csl, '') <> '' OR COALESCE(venue_type, '') <> ''
		       OR (COALESCE(pdf_blob_name, '') <> '' AND (NOT is_research_paper OR work_inference = '` + WorkInferenceFailed + `')))`).Scan(&n)
	return n, err
}

// UntypedDocuments pages through the rows that have no item type yet, by id,
// with what is needed to type them: their cached records, venue type, stored
// PDF, what came of reading it at ingest, and whether enrichment found it in
// an index.
func UntypedDocuments(afterID string, limit int) ([]Document, error) {
	rows, err := DB.Query(`
		SELECT id, user_id, COALESCE(raw_bibtex, ''), COALESCE(raw_csl, ''), COALESCE(venue_type, ''),
		       is_research_paper, COALESCE(pdf_blob_name, ''), COALESCE(embedding_skipped, ''),
		       work_inference, COALESCE(dblp_rec, ''), COALESCE(doi, '')
		FROM documents
		WHERE item_type = '' AND deleted_at IS NULL AND id::text > $1
		ORDER BY id::text
		LIMIT $2`, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Document
	for rows.Next() {
		var d Document
		if err := rows.Scan(&d.ID, &d.UserID, &d.RawBibtex, &d.RawCSL, &d.VenueType, &d.IsResearchPaper, &d.PDFBlobName,
			&d.EmbeddingSkipped, &d.WorkInference, &d.DblpRec, &d.DOI); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
