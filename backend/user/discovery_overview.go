package user

import (
	"net/http"
	"sort"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// ── The overview: every collection's best papers on one screen ──────────────
//
// The phone's Discover tab opens on papers rather than on a list of
// collections. It shows, for the collections the reader works in most, the
// top few papers of each feed as the feed itself would rank them, and how
// many arrived since that feed was last open.
//
//	GET /api/user/discovery-overview
//
// Each collection is still ranked on its own (see discovery.go): the overview
// puts several answers side by side and never ranks one collection's papers
// against another's. It reads what is stored: no model call, no upstream
// lookup, and no visit is recorded, so opening the overview does not clear
// any feed's "new" markers.

const (
	// overviewPerCollection is how many papers each collection shows.
	overviewPerCollection = 3
	// overviewCollections caps how many feeds one request builds.
	overviewCollections = 8
)

type overviewCollection struct {
	Name string `json:"name"`
	// Total is how many papers the collection's feed holds now.
	Total int `json:"total"`
	// NewCount is how many of them arrived since the feed was last opened.
	// Zero for a feed never opened: nothing can be called new yet.
	NewCount int `json:"new_count"`
	// Items are the feed's first overviewPerCollection papers, in the feed's
	// own order (the cached ranking when it still stands).
	Items []discovery.Item `json:"items"`
}

type overviewResponse struct {
	Collections []overviewCollection `json:"collections"`
	// NewTotal is NewCount summed over Collections.
	NewTotal int `json:"new_total"`
	// More is how many collections with candidates were left out by the cap.
	More int `json:"more"`
}

func discoveryOverviewHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	out, err := buildOverview(user.Email, time.Now())
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery] building the overview for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load discoveries"})
		return
	}
	c.JSON(http.StatusOK, out)
}

// buildOverview picks the collections worth showing (the ones with something
// to recommend, the reader's most active first) and reads each one's feed.
// Sections with new papers come first, most new first; the rest keep the
// activity order.
func buildOverview(userID string, now time.Time) (overviewResponse, error) {
	out := overviewResponse{Collections: []overviewCollection{}}
	cols, err := db.GetDiscoveryCollections(userID)
	if err != nil {
		return out, err
	}
	other, err := db.GetDiscoveryLaneCounts(userID)
	if err != nil {
		logging.Errorf("[discovery] counting lanes for %s: %v", logsafe.User(userID), err)
	}
	withCandidates := cols[:0]
	for _, col := range cols {
		if col.Candidates > 0 || other[col.Name] > 0 {
			withCandidates = append(withCandidates, col)
		}
	}
	cols = withCandidates

	activity, err := db.CollectionInteraction(userID, now.Add(-digestInteractionWindow))
	if err != nil {
		logging.Errorf("[discovery] reading collection activity for %s: %v", logsafe.User(userID), err)
	}
	rankDigestCollections(cols, activity)

	visits, err := db.GetDiscoveryVisits(userID)
	if err != nil {
		// Without the visits nothing is marked new; the papers still show.
		logging.Errorf("[discovery] reading visits for %s: %v", logsafe.User(userID), err)
	}

	built := 0
	for _, col := range cols {
		if built >= overviewCollections {
			out.More++
			continue
		}
		built++
		sec, ok := overviewSection(userID, col.Name, visits[col.Name])
		if !ok {
			continue
		}
		out.Collections = append(out.Collections, sec)
		out.NewTotal += sec.NewCount
	}
	sort.SliceStable(out.Collections, func(i, j int) bool {
		return out.Collections[i].NewCount > out.Collections[j].NewCount
	})
	return out, nil
}

// overviewSection reads one collection's feed as the reader would see it now
// and keeps its head. It reports false for a feed with nothing in it.
func overviewSection(userID, collection string, lastOpened time.Time) (overviewCollection, bool) {
	feed, resp, err := buildFeedWith(userID, collection, false)
	if err != nil || len(feed) == 0 {
		if err != nil && err != errUnknownCollection {
			logging.Errorf("[discovery] overview feed for %s/%q: %v", logsafe.User(userID), collection, err)
		}
		return overviewCollection{}, false
	}
	cached, err := db.GetDiscoveryInsights(userID, collection)
	if err != nil {
		logging.Errorf("[discovery] cached ranking for %s/%q: %v", logsafe.User(userID), collection, err)
	}
	if !applyCachedRanking(&resp, feed, cached) {
		resp.Items = feed
	}
	items := resp.Items

	sec := overviewCollection{Name: collection, Total: len(items)}
	if !lastOpened.IsZero() {
		for i := range items {
			if items[i].FirstSeenAt.After(lastOpened) {
				items[i].IsNew = true
				sec.NewCount++
			}
		}
	}
	head := items
	if len(head) > overviewPerCollection {
		head = head[:overviewPerCollection]
	}
	sec.Items = append([]discovery.Item(nil), head...)
	return sec, true
}
