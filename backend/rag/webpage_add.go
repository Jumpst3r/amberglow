package rag

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// DuplicateWebPageError reports that the library already holds a page at the
// same address. DocumentID is the copy that is already there.
type DuplicateWebPageError struct{ DocumentID string }

func (e *DuplicateWebPageError) Error() string {
	return fmt.Sprintf("already in library as %s", e.DocumentID)
}

// AddWebPage puts a web page in the library from its address, read today. The
// page itself is never fetched: the server reaches out to no address a user
// typed, so the row holds only what the reader gave it — the URL, a title
// (or one made from the URL), and today as the day it was read — and the
// rest is filled in by hand from the detail pane. It cites straight away.
//
// pageURL must already be a normalised http(s) address. Returns the new
// document's id, or a *DuplicateWebPageError.
func AddWebPage(ctx context.Context, userID, userName, pageURL, title, collection string) (string, error) {
	if existing, err := db.FindDocumentBySourceURLAndUser(pageURL, userID); err != nil {
		return "", fmt.Errorf("duplicate check: %w", err)
	} else if existing != nil {
		return "", &DuplicateWebPageError{DocumentID: existing.ID}
	}

	title = strings.TrimSpace(title)
	if title == "" {
		title = TitleFromURL(pageURL)
	}
	collection = strings.TrimSpace(collection)
	doc := &db.Document{
		FileName:    referenceFileName(title),
		Description: title,
		UserName:    userName,
		UserID:      userID,
		Collection:  collection,
		SourceURL:   pageURL,
		ImportedVia: "web",
	}
	if err := db.InsertDocument(doc); err != nil {
		return "", fmt.Errorf("insert web page: %w", err)
	}
	docID := doc.ID
	if err := db.SetDocumentItemType(docID, db.ItemTypeWebpage); err != nil {
		return "", fmt.Errorf("mark web page: %w", err)
	}
	if err := db.UpdateDocumentFields(docID, map[string]string{"access_date": time.Now().UTC().Format("2006-01-02")}); err != nil {
		logging.Ctx(ctx).Errorf("[add-web-page] set access date on %s: %v", docID, err)
	}
	if collection != "" {
		if colID, err := db.EnsureCollection(userID, collection); err != nil {
			logging.Ctx(ctx).Errorf("[add-web-page] resolve collection %q for %s: %v", collection, docID, err)
		} else if colID != "" {
			_ = db.SyncDocumentCollectionID(docID, colID)
			if p, err := db.CollectionPath(colID); err == nil && p != "" && p != collection {
				_ = db.UpdateDocumentFields(docID, map[string]string{"collection": p})
			}
		}
	}
	return docID, nil
}

// TitleFromURL makes a stand-in title from a page's address, for a page added
// without one: the last segment of its path, de-slugged ("jamming-ideas" →
// "Jamming ideas"), or the site's name for a home page. The reader is
// expected to replace it.
func TitleFromURL(pageURL string) string {
	u, err := url.Parse(pageURL)
	if err != nil {
		return pageURL
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	seg := ""
	for p := strings.Trim(u.Path, "/"); p != "" && p != "."; p = path.Dir(p) {
		seg = path.Base(p)
		seg = strings.TrimSuffix(seg, path.Ext(seg))
		if s := strings.ToLower(seg); s != "" && s != "index" && s != "default" {
			break
		}
		seg = ""
	}
	if unescaped, err := url.PathUnescape(seg); err == nil {
		seg = unescaped
	}
	seg = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || r == '+' {
			return ' '
		}
		return r
	}, seg))
	// A bare id ("12345", "a1b2c3d4…") says nothing; the site does.
	if seg == "" || !strings.ContainsFunc(seg, unicode.IsLetter) || (len(seg) > 16 && !strings.Contains(seg, " ")) {
		if host == "" {
			return pageURL
		}
		return host
	}
	r := []rune(strings.Join(strings.Fields(seg), " "))
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}
