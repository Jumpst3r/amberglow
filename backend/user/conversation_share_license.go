package user

import (
	"bytes"
	"encoding/json"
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
}

// conversationSource is one cited library paper as the conversation stored it.
type conversationSource struct {
	DocID string
	// Title is what the conversation itself shows for it, for naming a paper
	// that is no longer there to look up.
	Title string
}

// conversationLibrarySources lists the distinct library papers a
// conversation cites, in the order they first appear. A paper research found
// outside the library (conversation.Source.External) is not one: it has no
// document, and only its public abstract is shown.
func conversationLibrarySources(sources json.RawMessage) []conversationSource {
	var parsed []struct {
		DocID       string `json:"doc_id"`
		FileName    string `json:"file_name"`
		Description string `json:"description"`
		External    bool   `json:"external"`
	}
	if err := json.Unmarshal(sources, &parsed); err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []conversationSource
	for _, s := range parsed {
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

// conversationSourceDocIDs lists the distinct library papers a conversation
// cites, in the order they first appear.
func conversationSourceDocIDs(sources json.RawMessage) []string {
	var ids []string
	for _, s := range conversationLibrarySources(sources) {
		ids = append(ids, s.DocID)
	}
	return ids
}

// unavailableLicenseLabel is what the share menu shows, in place of a
// licence, for a cited paper the sharer can no longer read.
const unavailableLicenseLabel = "No longer in your library"

// ConversationRestrictedSources returns the cited papers that keep the
// conversation from being shared publicly by sharerID; empty means it may be.
//
// A paper is restricted when its licence does not allow republishing it, and
// also when sharerID can no longer read it (db.DocumentAccess): one that was
// deleted or put in the trash, or one from a collection the sharer has since
// left. A public link serves the passages and the PDF of every paper it
// cites with the sharer's authority, so it cannot outlast that authority, and
// trashing a paper must not be a way around its licence.
func ConversationRestrictedSources(conv *db.Conversation, sharerID string) ([]RestrictedSource, error) {
	sources := conversationLibrarySources(conv.Sources)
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
			DocID:        l.DocID,
			Title:        l.Title,
			License:      l.License,
			LicenseLabel: oafetch.LicenseLabel(l.License),
			Pending:      !l.Checked,
		})
	}
	return out, nil
}

// PublicSourceFileName is the file name a public conversation link gives
// every cited library paper, in its source list and on its PDF. The owner's
// own file names stay private.
const PublicSourceFileName = "source.pdf"

// PublicConversationSources returns a conversation's stored sources as a
// public link may show them: each library paper's file_name is replaced with
// PublicSourceFileName. A paper research found outside the library keeps its
// own, which is its public title. Every other field is passed through as
// stored.
func PublicConversationSources(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var sources []map[string]any
	if err := dec.Decode(&sources); err != nil {
		return nil, err
	}
	for _, s := range sources {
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
const restrictedShareMessage = "This conversation can't be shared publicly: it draws on papers whose licence doesn't allow them to be republished, or that are no longer in your library. Only papers under CC BY, CC BY-SA, CC0 or in the public domain can appear on a public link."
