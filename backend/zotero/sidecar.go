package zotero

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SidecarHighlight is a highlight as the account export's amberglow.json
// records it.
type SidecarHighlight struct {
	DocumentID    string    `json:"document_id"`
	SelectedText  string    `json:"selected_text"`
	Color         string    `json:"color"`
	Style         string    `json:"style"`
	Note          string    `json:"note"`
	PageNumber    int       `json:"page_number"`
	ContextBefore string    `json:"context_before"`
	ContextAfter  string    `json:"context_after"`
	CreatedAt     time.Time `json:"created_at"`
}

// Sidecar is what the import takes from an account export's amberglow.json.
type Sidecar struct {
	// Highlights are keyed by the RDF item id ("#item_<document id>") of the
	// paper they are on.
	Highlights map[string][]SidecarHighlight
}

// maxSidecarBytes bounds the JSON read into memory. A library's highlights,
// notes and conversations come to a few megabytes; anything past this is not
// a file this app wrote.
const maxSidecarBytes = 256 << 20

// LoadSidecar reads amberglow.json from dir, the folder holding the RDF. It
// returns nil, nil when there is none: an ordinary Zotero export.
func LoadSidecar(dir string) (*Sidecar, error) {
	if dir == "" {
		return nil, nil
	}
	f, err := os.Open(filepath.Join(dir, SidecarFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseSidecar(io.LimitReader(f, maxSidecarBytes))
}

func parseSidecar(r io.Reader) (*Sidecar, error) {
	var raw struct {
		Version    int                `json:"version"`
		Highlights []SidecarHighlight `json:"highlights"`
	}
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, err
	}
	sc := &Sidecar{Highlights: map[string][]SidecarHighlight{}}
	for _, h := range raw.Highlights {
		if strings.TrimSpace(h.DocumentID) == "" || strings.TrimSpace(h.SelectedText) == "" {
			continue
		}
		key := itemAbout(h.DocumentID)
		sc.Highlights[key] = append(sc.Highlights[key], h)
	}
	return sc, nil
}

// IsHighlightsNote reports whether a note's HTML is the one the account
// export wrote from a paper's highlights.
func IsHighlightsNote(html string) bool {
	return strings.Contains(html, HighlightsNoteMarker)
}
