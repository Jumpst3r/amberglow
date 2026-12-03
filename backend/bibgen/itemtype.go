package bibgen

import (
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// ItemTypeFromRecords is the item type a document's own records give it, for
// a row typed before item types were kept: the BibTeX entry it was imported
// or matched with, then the CSL record cached for its DOI, then the venue
// type enrichment set. "" when none of them says more than "some work".
func ItemTypeFromRecords(d db.Document) string {
	entry := parseEntry(d.RawBibtex)
	if t := db.ItemTypeFromBibTeX(entry.entryType); t != "" {
		// DBLP files arXiv's CoRR as a journal; a CSL record that says
		// preprint is the more precise of the two.
		if t == "journalArticle" && parseCSL(d.RawCSL).isPreprint() {
			return "preprint"
		}
		return t
	}
	rec := parseCSL(d.RawCSL)
	if t := db.ItemTypeFromCSLRecord(string(rec.Type), string(rec.ContainerTitle)); t != "" {
		return t
	}
	switch strings.ToLower(strings.TrimSpace(d.VenueType)) {
	case "journal":
		return "journalArticle"
	case "conference":
		return "conferencePaper"
	case "book":
		return "book"
	case "thesis", "phdthesis", "mastersthesis":
		return "thesis"
	case "report", "techreport":
		return "report"
	case "preprint":
		return "preprint"
	}
	return ""
}

// ── How each item type is written ──────────────────────────────

// itemFormat is how one item type is written in each format: its BibTeX
// entry type (classic BibTeX's, which every style knows), CSL type and RIS
// TY tag.
type itemFormat struct{ bibtex, csl, ris string }

var itemFormats = map[string]itemFormat{
	"journalArticle":      {"article", "article-journal", "JOUR"},
	"conferencePaper":     {"inproceedings", "paper-conference", "CPAPER"},
	"preprint":            {"misc", "article", "UNPB"},
	"thesis":              {"phdthesis", "thesis", "THES"},
	"report":              {"techreport", "report", "RPRT"},
	"standard":            {"techreport", "standard", "STAND"},
	"presentation":        {"misc", "speech", "SLIDE"},
	"manuscript":          {"unpublished", "manuscript", "UNPB"},
	"magazineArticle":     {"article", "article-magazine", "MGZN"},
	"newspaperArticle":    {"article", "article-newspaper", "NEWS"},
	"patent":              {"misc", "patent", "PAT"},
	"document":            {"misc", "document", "GEN"},
	"letter":              {"misc", "personal_communication", "PCOMM"},
	"book":                {"book", "book", "BOOK"},
	"bookSection":         {"incollection", "chapter", "CHAP"},
	"encyclopediaArticle": {"incollection", "entry-encyclopedia", "ENCYC"},
	"dictionaryEntry":     {"incollection", "entry-dictionary", "DICT"},
	"dataset":             {"misc", "dataset", "DATA"},
	"computerProgram":     {"misc", "software", "COMP"},
	"videoRecording":      {"misc", "motion_picture", "VIDEO"},
	"film":                {"misc", "motion_picture", "MPCT"},
	"podcast":             {"misc", "broadcast", "SOUND"},
	"audioRecording":      {"misc", "song", "SOUND"},
	"tvBroadcast":         {"misc", "broadcast", "VIDEO"},
	"radioBroadcast":      {"misc", "broadcast", "SOUND"},
	"email":               {"misc", "personal_communication", "ICOMM"},
	"instantMessage":      {"misc", "personal_communication", "ICOMM"},
	"interview":           {"misc", "interview", "GEN"},
	"artwork":             {"misc", "graphic", "ART"},
	"map":                 {"misc", "map", "MAP"},
}

// articleCSLTypes are the CSL types whose number is an issue of a periodical;
// anything else numbered (a report, a standard, a patent) carries it as its
// own number.
var articleCSLTypes = map[string]bool{
	"article-journal": true, "article-magazine": true, "article-newspaper": true, "paper-conference": true,
}

// typedItem reports whether the reference carries an item type the library
// writes on its own terms rather than from its BibTeX entry type: every type
// that is not a paper's. A paper keeps the type its DBLP or Crossref record
// gave it, which is more precise than "journal article".
func (r Reference) typedItem() (itemFormat, bool) {
	f, ok := itemFormats[r.ItemType]
	if !ok {
		return itemFormat{}, false
	}
	if info, known := db.LookupItemType(r.ItemType); known && info.Kind == db.KindPaper {
		return itemFormat{}, false
	}
	return f, true
}
