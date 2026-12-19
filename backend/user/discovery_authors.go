package user

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/openalex"
	"github.com/Jumpst3r/amberglow/backend/reqlog"
)

// ── Following authors ───────────────────────────────────────────────────────
//
// A reader can follow an author from the author lookup, which already knows
// which OpenAlex profile a byline belongs to. Their recent works are looked up
// when the follow is made and then daily, by the API tier's sweeper; a work
// that was not there the day before is announced in the inbox, and every one
// of them is offered in the feed of each collection the author belongs to
// (the author lane, see discovery.AuthorLane).
//
//	GET    /api/user/discovery-authors      who the reader follows, and their recent works
//	POST   /api/user/discovery-authors      follow {author_id, name, affiliation?}
//	DELETE /api/user/discovery-authors/:id  unfollow

const (
	// maxFollowedAuthors caps follows per reader: one lookup covers 100.
	maxFollowedAuthors = 100
	// followCheckInterval is how often a followed author is looked up.
	followCheckInterval = 24 * time.Hour
	// followWindow is how far back an author's works are read. A first look
	// shows the past year; after that, anything new inside it is news.
	followWindow = 365 * 24 * time.Hour
	// followScan caps the works one lookup reads.
	followScan = 200
	// followNewsAge is how recently a newly seen work must have been
	// published to be announced: OpenAlex indexes some work late, and a
	// paper from last spring is not news this winter.
	followNewsAge = 60 * 24 * time.Hour
	// followSweepUsers is how many readers one sweep looks up.
	followSweepUsers = 50
	// followedWorksShown caps the works the GET returns.
	followedWorksShown = 100
)

// recentWorksByAuthors is the OpenAlex call behind follows. Tests set it to nil.
var recentWorksByAuthors = openalex.DefaultClient.RecentWorksByAuthors

type followAuthorRequest struct {
	AuthorID    string `json:"author_id"`
	Name        string `json:"name"`
	Affiliation string `json:"affiliation"`
}

type followedAuthorsResponse struct {
	Authors []db.FollowedAuthor     `json:"authors"`
	Works   []db.FollowedAuthorWork `json:"works"`
}

func followedAuthorsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	resp, err := followedAuthorsPayload(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery-authors] listing follows for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load followed authors"})
		return
	}
	c.JSON(http.StatusOK, resp)
}

func followedAuthorsPayload(userID string) (followedAuthorsResponse, error) {
	authors, err := db.ListFollowedAuthors(userID)
	if err != nil {
		return followedAuthorsResponse{}, err
	}
	works, err := db.ListFollowedAuthorWorks(userID, followedWorksShown)
	if err != nil {
		return followedAuthorsResponse{}, err
	}
	if works == nil {
		works = []db.FollowedAuthorWork{}
	}
	return followedAuthorsResponse{Authors: authors, Works: works}, nil
}

func followAuthorHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var req followAuthorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	req.AuthorID = strings.ToUpper(strings.TrimSpace(req.AuthorID))
	if !openalex.ValidAuthorID(req.AuthorID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "author_id must be an OpenAlex author ID"})
		return
	}
	req.Name = clipRunes(strings.TrimSpace(req.Name), 200)
	req.Affiliation = clipRunes(strings.TrimSpace(req.Affiliation), 300)
	if req.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name is required"})
		return
	}

	existing, err := db.ListFollowedAuthors(user.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to follow"})
		return
	}
	already := false
	for _, a := range existing {
		if a.AuthorID == req.AuthorID {
			already = true
		}
	}
	if !already && len(existing) >= maxFollowedAuthors {
		c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("you can follow up to %d authors", maxFollowedAuthors)})
		return
	}
	// A follow is of a person, not for a collection: their new work reaches
	// the feeds of whichever collections hold their papers, and this page.
	err = db.FollowAuthorUpTo(user.Email, req.AuthorID, req.Name, req.Affiliation, nil, maxFollowedAuthors)
	if errors.Is(err, db.ErrFollowLimit) {
		c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("you can follow up to %d authors", maxFollowedAuthors)})
		return
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery-authors] following for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to follow"})
		return
	}

	// Look the new author up now, so their recent work is there when the
	// reader next opens a feed. Best-effort and short: the daily sweep
	// catches up on anything this misses.
	if !already {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		refreshFollows(ctx, user.Email, []string{req.AuthorID}, false)
		cancel()
	}

	resp, err := followedAuthorsPayload(user.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load followed authors"})
		return
	}
	c.JSON(http.StatusOK, resp)
}

func unfollowAuthorHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := strings.ToUpper(strings.TrimSpace(c.Param("id")))
	if !openalex.ValidAuthorID(id) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid author id"})
		return
	}
	if _, err := db.UnfollowAuthor(user.Email, id); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery-authors] unfollowing for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to unfollow"})
		return
	}
	resp, err := followedAuthorsPayload(user.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load followed authors"})
		return
	}
	c.JSON(http.StatusOK, resp)
}

// refreshFollows looks up recent works for the reader's followed authors —
// only, when non-empty; otherwise every author not checked within
// followCheckInterval — and stores them. With notify, works newly seen for an
// author who had been looked up before, and published recently, are announced.
func refreshFollows(ctx context.Context, userID string, only []string, notify bool) {
	if recentWorksByAuthors == nil {
		return
	}
	if _, _, _, disableOA, err := db.GetIntegrationPrefs(userID); err == nil && disableOA {
		return
	}
	authors, err := db.ListFollowedAuthors(userID)
	if err != nil {
		logging.Errorf("[discovery-authors] listing follows for %s: %v", logsafe.User(userID), err)
		return
	}
	want := map[string]bool{}
	for _, id := range only {
		want[id] = true
	}
	checkedBefore := map[string]bool{}
	names := map[string]string{}
	var ids []string
	for _, a := range authors {
		due := a.CheckedAt == nil || time.Since(*a.CheckedAt) >= followCheckInterval
		if (len(want) > 0 && want[a.AuthorID]) || (len(want) == 0 && due) {
			ids = append(ids, a.AuthorID)
			checkedBefore[a.AuthorID] = a.CheckedAt != nil
			names[a.AuthorID] = a.Name
		}
	}
	if len(ids) == 0 {
		return
	}

	from := time.Now().Add(-followWindow).Format("2006-01-02")
	works, err := recentWorksByAuthors(ctx, ids, from, followScan)
	if err != nil {
		// Store nothing and stamp nothing: the next sweep asks again.
		logging.Ctx(ctx).Warnf("[discovery-authors] recent works for %s (%d authors, %d works before failing): %v", logsafe.User(userID), len(ids), len(works), err)
		return
	}
	var rows []db.AuthorWork
	for _, w := range works {
		cited := -1
		if w.HasCitedBy {
			cited = w.CitedByCount
		}
		for _, id := range w.AuthorIDs {
			rows = append(rows, db.AuthorWork{
				AuthorID: id, DOI: w.DOI, Title: w.Title, Authors: w.Authors, PubYear: w.PubYear,
				PubDate: w.PubDate, Venue: w.Venue, VenueType: w.VenueType, CitedBy: cited,
			})
		}
	}
	fresh, err := db.StoreFollowedAuthorWorks(userID, ids, rows)
	if err != nil {
		logging.Errorf("[discovery-authors] storing works for %s: %v", logsafe.User(userID), err)
		return
	}
	if notify {
		announceAuthorWorks(userID, fresh, checkedBefore, names)
	}
}

// announceAuthorWorks sends one inbox notification for the works worth it:
// new for an author already looked up before (a first look-up finds a year
// of back catalogue, which is not news), recently published, and not in the
// library. At most MaxNotifiedPicks are named.
func announceAuthorWorks(userID string, fresh []db.AuthorWork, checkedBefore map[string]bool, names map[string]string) {
	owned, err := db.ListFollowedAuthorWorks(userID, followedWorksLimit)
	if err != nil {
		return
	}
	unowned := map[string]bool{}
	for _, w := range owned {
		unowned[w.DOI] = true
	}
	cutoff := time.Now().Add(-followNewsAge).Format("2006-01-02")
	seen := map[string]bool{}
	var dois, titles []string
	var author, authorID string
	for _, w := range fresh {
		if !checkedBefore[w.AuthorID] || seen[w.DOI] || !unowned[w.DOI] {
			continue
		}
		if w.PubDate != "" && w.PubDate < cutoff {
			continue
		}
		seen[w.DOI] = true
		if author == "" {
			author, authorID = names[w.AuthorID], w.AuthorID
		}
		if len(titles) < 3 {
			dois = append(dois, w.DOI)
			titles = append(titles, w.Title)
		}
	}
	if len(seen) == 0 {
		return
	}
	if err := db.NotifyUser(userID, db.NotifyFollowedAuthorWorks, map[string]any{
		"author": author,
		// Which follow the named author is, so the inbox can open the
		// watching page on them.
		"author_id": authorID,
		"title":     titles[0],
		"count":     strconv.Itoa(len(seen)),
		"titles":    titles,
		"dois":      dois,
	}); err != nil {
		logging.Errorf("[discovery-authors] notifying %s: %v", logsafe.User(userID), err)
	}
}

// sweepFollowedAuthors looks up the followed authors due a check, for readers
// discovery currently serves. It runs in the API tier's sweep, alongside the
// ranking sweep: a few batched requests per reader per day.
func sweepFollowedAuthors() {
	users, err := db.ListUsersWithDueFollows(followCheckInterval, followSweepUsers)
	if err != nil {
		logging.Errorf("[discovery-authors] listing due follows: %v", err)
		return
	}
	for _, userID := range users {
		if active, err := db.IsDiscoveryActiveUser(userID); err != nil || !active {
			continue
		}
		tagged := reqlog.WithTag(context.Background(), fmt.Sprintf("followed-authors user=%s", logsafe.User(userID)))
		ctx, cancel := context.WithTimeout(tagged, 30*time.Second)
		refreshFollows(ctx, userID, nil, true)
		cancel()
	}
}

// clipRunes truncates s to at most n runes.
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
