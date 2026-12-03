package user

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// ── The watching page ───────────────────────────────────────────────────────
//
// Topic watches and followed authors are standing requests: "tell me when
// there is new work on this, or by them". Each still feeds the discovery
// feeds of the collections it belongs to, but they are managed, and what they
// found is read, on a page of their own.
//
//	GET  /api/user/watchlist         watches, followed authors and their papers
//	GET  /api/user/watchlist/unseen  how many papers arrived since the last visit
//	POST /api/user/watchlist/visit   the reader is on the page now
//
// "New" is drawn against the visit before the current one, as a collection's
// feed draws it, so the papers that were new when a visit began stay marked
// until it ends. The navigation's count is the other line: what arrived since
// the reader was last on the page at all.

// watchlistWatch is a watch with what the page says about it.
type watchlistWatch struct {
	db.DiscoveryWatch
	// New is how many of its matches arrived since the previous visit.
	New int `json:"new"`
}

// watchlistAuthor is a followed author with what the page says about them.
type watchlistAuthor struct {
	db.FollowedAuthor
	// Works is how many of their recent papers are on the page; New, how many
	// of those arrived since the previous visit.
	Works int `json:"works"`
	New   int `json:"new"`
}

type watchlistResponse struct {
	Watches []watchlistWatch   `json:"watches"`
	Authors []watchlistAuthor  `json:"authors"`
	Items   []db.WatchlistItem `json:"items"`
	// Since is the line "new" is drawn at; absent on a first visit.
	Since *time.Time `json:"since,omitempty"`
	// Unseen is how many papers arrived since the reader was last here.
	Unseen int `json:"unseen"`
	// Limits the page states next to its forms.
	MaxWatches int `json:"max_watches"`
	MaxAuthors int `json:"max_authors"`
}

func buildWatchlist(userID string) (watchlistResponse, error) {
	resp := watchlistResponse{MaxWatches: maxTopicWatches, MaxAuthors: maxFollowedAuthors}
	watches, err := db.ListDiscoveryWatches(userID)
	if err != nil {
		return resp, err
	}
	authors, err := db.ListFollowedAuthors(userID)
	if err != nil {
		return resp, err
	}
	items, err := db.ListWatchlistItems(userID)
	if err != nil {
		return resp, err
	}
	visit, err := db.GetWatchlistVisit(userID)
	if err != nil {
		return resp, err
	}
	if !visit.Previous.IsZero() {
		resp.Since = &visit.Previous
	}

	newByWatch := map[int64]int{}
	worksByAuthor, newByAuthor := map[string]int{}, map[string]int{}
	for i := range items {
		it := &items[i]
		it.IsNew = !visit.Previous.IsZero() && it.FirstSeenAt.After(visit.Previous)
		if !visit.SeenAt.IsZero() && it.FirstSeenAt.After(visit.SeenAt) {
			resp.Unseen++
		}
		for _, s := range it.Sources {
			switch s.Kind {
			case "topic":
				if it.IsNew {
					newByWatch[s.WatchID]++
				}
			case "author":
				worksByAuthor[s.AuthorID]++
				if it.IsNew {
					newByAuthor[s.AuthorID]++
				}
			}
		}
	}
	resp.Items = items

	resp.Watches = make([]watchlistWatch, 0, len(watches))
	for _, w := range watches {
		resp.Watches = append(resp.Watches, watchlistWatch{DiscoveryWatch: w, New: newByWatch[w.ID]})
	}
	resp.Authors = make([]watchlistAuthor, 0, len(authors))
	for _, a := range authors {
		resp.Authors = append(resp.Authors, watchlistAuthor{FollowedAuthor: a, Works: worksByAuthor[a.AuthorID], New: newByAuthor[a.AuthorID]})
	}
	return resp, nil
}

func watchlistHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	resp, err := buildWatchlist(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[watchlist] building for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load what you watch"})
		return
	}
	c.JSON(http.StatusOK, resp)
}

type watchlistUnseenResponse struct {
	Unseen int `json:"unseen"`
}

// watchlistUnseenHandler counts the papers that arrived since the reader was
// last on the page: the number on the navigation. A reader who has never
// opened the page has nothing unseen; the inbox tells them about new work
// until they do.
func watchlistUnseenHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	visit, err := db.GetWatchlistVisit(user.Email)
	if err != nil || visit.SeenAt.IsZero() {
		c.JSON(http.StatusOK, watchlistUnseenResponse{})
		return
	}
	items, err := db.ListWatchlistItems(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[watchlist] counting for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusOK, watchlistUnseenResponse{})
		return
	}
	n := 0
	for _, it := range items {
		if it.FirstSeenAt.After(visit.SeenAt) {
			n++
		}
	}
	c.JSON(http.StatusOK, watchlistUnseenResponse{Unseen: n})
}

// watchlistVisitHandler records that the reader is on the page. The page
// calls it when it opens (before reading the list, so the list is marked
// against the right visit) and when it is left, so what turned up while they
// were there is not counted as unseen afterwards.
func watchlistVisitHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if _, err := db.RecordWatchlistVisit(user.Email); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[watchlist] recording a visit for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to record the visit"})
		return
	}
	c.Status(http.StatusNoContent)
}
