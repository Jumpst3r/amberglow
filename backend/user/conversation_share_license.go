package user

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
)

// A public conversation link shows the answer, its quotes and the cited PDFs
// to anyone holding the link, so it may only draw on papers whose licence
// lets anyone redistribute them (oafetch.Permissive). A paper whose licence is
// unknown counts as restricted: the sharer cannot be assumed to hold the right
// to publish it. Shared collections are not affected; they reach named
// members, not the public.
//
// Only the papers the shared answer shows count: those its citations point
// to (shownSourceIndexes). A paper research read and set aside stays in the
// conversation's stored source list, but a public link neither shows nor
// serves it (PublicConversationSources, PublicConversationDocIDs), so its
// licence does not matter there. An answer with no citations to read shows
// every source on its shared page, so then every source counts.

// RestrictedSource is a cited paper that keeps a conversation from being
// shared publicly.
type RestrictedSource struct {
	DocID        string `json:"doc_id"`
	Title        string `json:"title"`
	License      string `json:"license"`
	LicenseLabel string `json:"license_label"`
	// Pending is true while the paper's licence has not been looked up yet;
	// it may turn out permissive once it has.
	Pending bool `json:"pending"`
	// Unavailable is true when the paper is gone, in the trash, or no longer
	// readable by the sharer; LicenseLabel then says so.
	Unavailable bool `json:"unavailable,omitempty"`
	// NeedsIdentifier is set on a pending paper with nothing its licence can
	// be looked up by (no DOI, no address it was imported from), such as a
	// PDF uploaded from disk: it stays unchecked until the owner adds one.
	NeedsIdentifier bool `json:"needs_identifier,omitempty"`
}

// conversationSource is one cited library paper as the conversation stored it.
type conversationSource struct {
	DocID string
	// Title is what the conversation itself shows for it, for naming a paper
	// that is no longer there to look up.
	Title string
}

// storedSource is the part of a stored conversation source the share checks
// read.
type storedSource struct {
	DocID       string `json:"doc_id"`
	FileName    string `json:"file_name"`
	Description string `json:"description"`
	External    bool   `json:"external"`
}

// conversationLibrarySources lists the distinct library papers among a
// conversation's sources, in the order they first appear, keeping only the
// positions in shown (1-based, as citations number them) unless shown is nil.
// A paper research found outside the library (conversation.Source.External)
// is not one: it has no document, and only its public abstract is shown.
func conversationLibrarySources(sources json.RawMessage, shown map[int]bool) []conversationSource {
	var parsed []storedSource
	if err := json.Unmarshal(sources, &parsed); err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []conversationSource
	for i, s := range parsed {
		if shown != nil && !shown[i+1] {
			continue
		}
		if s.DocID == "" || s.External || strings.HasPrefix(s.DocID, "external:") || seen[s.DocID] {
			continue
		}
		seen[s.DocID] = true
		title := s.Description
		if title == "" {
			title = s.FileName
		}
		out = append(out, conversationSource{DocID: s.DocID, Title: title})
	}
	return out
}

// conversationSourceDocIDs lists the distinct library papers among a
// conversation's sources, in the order they first appear.
func conversationSourceDocIDs(sources json.RawMessage) []string {
	var ids []string
	for _, s := range conversationLibrarySources(sources, nil) {
		ids = append(ids, s.DocID)
	}
	return ids
}

// markdownCitationRE is a citation in a markdown answer, "[^3 | quote]",
// numbering its source from 1 (the frontend's CITATION_RE).
var markdownCitationRE = regexp.MustCompile(`\[\^(\d+)\s*\|`)

// shownSourceIndexes returns the positions (from 1) in a conversation's
// source list that its shared answer shows: the sources its citations point
// to and the figures and tables it shows, in either answer format the
// frontend renders (a "cited" answer's parts, their references and figures,
// or a "markdown" answer's [^N | quote] markers). It returns nil, meaning
// every source, when it finds no citation: the shared page then lists all of
// them, and an answer it cannot read must not count as citing nothing. A
// citation whose source it cannot read counts the same way.
func shownSourceIndexes(structured string) map[int]bool {
	var parsed struct {
		TLDR     string `json:"tldr"`
		Markdown string `json:"markdown"`
		Parts    []struct {
			Markdown   string `json:"markdown"`
			References []struct {
				SourceIndex json.Number `json:"source_index"`
			} `json:"references"`
			Figures []int `json:"figures"`
		} `json:"parts"`
	}
	if strings.TrimSpace(structured) == "" || json.Unmarshal([]byte(structured), &parsed) != nil {
		return nil
	}
	shown := map[int]bool{}
	unreadable := false
	add := func(n int) {
		if n > 0 {
			shown[n] = true
		}
	}
	scan := func(md string) {
		for _, m := range markdownCitationRE.FindAllStringSubmatch(md, -1) {
			if n, err := strconv.Atoi(m[1]); err == nil {
				add(n)
			}
		}
	}
	scan(parsed.TLDR)
	scan(parsed.Markdown)
	for _, p := range parsed.Parts {
		scan(p.Markdown)
		for _, n := range p.Figures {
			add(n)
		}
		for _, r := range p.References {
			if n, err := strconv.Atoi(r.SourceIndex.String()); err == nil {
				add(n)
			} else {
				unreadable = true
			}
		}
	}
	if len(shown) == 0 || unreadable {
		return nil
	}
	return shown
}

// PublicConversationDocIDs returns the library papers a public link to conv
// shows, and so may serve the PDF of.
func PublicConversationDocIDs(conv *db.Conversation) []string {
	var ids []string
	for _, s := range conversationLibrarySources(conv.Sources, shownSourceIndexes(conv.StructuredAnswer)) {
		ids = append(ids, s.DocID)
	}
	return ids
}

// unavailableLicenseLabel is what the share menu shows, in place of a
// licence, for a cited paper the sharer can no longer read.
const unavailableLicenseLabel = "No longer in your library"

// ConversationRestrictedSources returns the cited papers that keep the
// conversation from being shared publicly by sharerID; empty means it may be.
// Only the papers its shared answer shows are considered (shownSourceIndexes).
//
// A paper is restricted when its licence does not allow republishing it, and
// also when sharerID can no longer read it (db.DocumentAccess): one that was
// deleted or put in the trash, or one from a collection the sharer has since
// left. A public link serves the passages and the PDF of every paper it
// cites with the sharer's authority, so it cannot outlast that authority, and
// trashing a paper must not be a way around its licence.
func ConversationRestrictedSources(conv *db.Conversation, sharerID string) ([]RestrictedSource, error) {
	sources := conversationLibrarySources(conv.Sources, shownSourceIndexes(conv.StructuredAnswer))
	ids := make([]string, len(sources))
	titles := make(map[string]string, len(sources))
	for i, s := range sources {
		ids[i] = s.DocID
		titles[s.DocID] = s.Title
	}
	licenses, err := db.DocumentLicenses(ids)
	if err != nil {
		return nil, err
	}
	readable := db.ReadableDocumentIDs(sharerID, ids)
	out := []RestrictedSource{}
	for _, l := range licenses {
		if l.Missing || !readable[l.DocID] {
			out = append(out, RestrictedSource{
				DocID:        l.DocID,
				Title:        titles[l.DocID],
				LicenseLabel: unavailableLicenseLabel,
				Unavailable:  true,
			})
			continue
		}
		if oafetch.Permissive(l.License) {
			continue
		}
		out = append(out, RestrictedSource{
			DocID:           l.DocID,
			Title:           l.Title,
			License:         l.License,
			LicenseLabel:    oafetch.LicenseLabel(l.License),
			Pending:         !l.Checked,
			NeedsIdentifier: !l.Checked && !l.Lookupable,
		})
	}
	return out, nil
}

// PublicSourceFileName is the file name a public conversation link gives
// every cited library paper, in its source list and on its PDF. The owner's
// own file names stay private.
const PublicSourceFileName = "source.pdf"

// PublicConversationSources returns a conversation's stored sources as a
// public link may show them. A source the answer does not cite
// (shownSourceIndexes, given its structured answer) is withheld: its entry
// becomes {"doc_id": "", "withheld": true}, which keeps the positions the
// citations number by. Each library paper's file_name is replaced with
// PublicSourceFileName. A paper research found outside the library keeps its
// own, which is its public title. Every other field is passed through as
// stored.
func PublicConversationSources(raw json.RawMessage, structured string) (json.RawMessage, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var sources []map[string]any
	if err := dec.Decode(&sources); err != nil {
		return nil, err
	}
	shown := shownSourceIndexes(structured)
	for i, s := range sources {
		if shown != nil && !shown[i+1] {
			sources[i] = map[string]any{"doc_id": "", "withheld": true}
			continue
		}
		if external, _ := s["external"].(bool); external {
			continue
		}
		if _, ok := s["file_name"]; ok {
			s["file_name"] = PublicSourceFileName
		}
	}
	return json.Marshal(sources)
}

// restrictedShareMessage explains the refusal to the sharer.
const restrictedShareMessage = "This conversation can't be shared publicly: it cites papers whose license doesn't allow them to be republished, or that are no longer in your library. Only papers under CC BY, CC BY-SA, CC0 or in the public domain can appear on a public link."
