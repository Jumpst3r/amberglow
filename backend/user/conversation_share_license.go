package user

import (
	"encoding/json"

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
}

// conversationSourceDocIDs lists the distinct documents a conversation cites,
// in the order they first appear.
func conversationSourceDocIDs(sources json.RawMessage) []string {
	var parsed []struct {
		DocID string `json:"doc_id"`
	}
	if err := json.Unmarshal(sources, &parsed); err != nil {
		return nil
	}
	seen := map[string]bool{}
	var ids []string
	for _, s := range parsed {
		if s.DocID == "" || seen[s.DocID] {
			continue
		}
		seen[s.DocID] = true
		ids = append(ids, s.DocID)
	}
	return ids
}

// ConversationRestrictedSources returns the cited papers whose licence does
// not allow the conversation to be shared publicly; empty means it may be.
// A paper that no longer exists is not counted: nothing of it is served.
func ConversationRestrictedSources(conv *db.Conversation) ([]RestrictedSource, error) {
	licenses, err := db.DocumentLicenses(conversationSourceDocIDs(conv.Sources))
	if err != nil {
		return nil, err
	}
	out := []RestrictedSource{}
	for _, l := range licenses {
		if l.Missing || oafetch.Permissive(l.License) {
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

// restrictedShareMessage explains the refusal to the sharer.
const restrictedShareMessage = "This conversation can't be shared publicly: it draws on papers whose licence doesn't allow them to be republished. Only papers under CC BY, CC BY-SA, CC0 or in the public domain can appear on a public link."
