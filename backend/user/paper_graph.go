package user

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// The citation map: every paper the user can see, and the citations between
// them, as one graph.
//
//	GET /api/user/paper-graph
//
// and two questions the drawn map cannot answer on its own, because it draws
// only each paper's best few citers:
//
//	GET /api/user/paper-graph/citers?id=DOC      every citer of one paper
//	GET /api/user/paper-graph/common?ids=A,B     what a set of papers shares
//
// It sits beside discovery rather than inside it. Discovery is scoped to one
// collection on purpose — a recommendation drawn across a whole library ranks
// unrelated fields against each other — but a *picture* of a library of
// collections is only interesting where they meet, so this route is scoped to
// the library and colours by collection instead of filtering by it.
//
// The response is shaped for a force-directed drawing rather than for a table:
// one flat node list, one flat link list, and every link pointing the way the
// citation does (source cites target). Nothing here is paginated, because half
// a graph is not a smaller graph — it is a wrong one. What bounds the payload
// instead is the citer cap (see db.PaperGraphOptions), and the response says
// what cap it used so the surface can explain the edges it is not drawing.

const (
	// defaultCiterCap is how many outside citers one library paper brings with
	// it. Twelve is about where a well-cited paper still reads as a paper with
	// a halo rather than as a grey disc with the library lost inside it.
	defaultCiterCap = 12
	// maxCiterCap bounds what a caller may ask for, so the query cannot be
	// talked into materialising an entire citation cloud.
	maxCiterCap = 60
)

// citerNodePrefix namespaces outside papers, which are identified by DOI, away
// from library papers, which are identified by document UUID. Without it a
// DOI-shaped id and a document id would share one namespace and a collision
// would silently merge two papers into one node.
const citerNodePrefix = "doi:"

// paperMapNode is one paper on the map.
type paperMapNode struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// InLibrary separates the two kinds of node the map draws: the user's own
	// papers, coloured by collection, and the outside papers citing them,
	// which are grey because they belong to no collection.
	InLibrary bool `json:"in_library"`
	// Collection is empty for outside papers, and is the unfiled bucket's own
	// (empty) name for library papers filed under nothing — the two are told
	// apart by InLibrary, not by this field.
	Collection string `json:"collection"`
	// Collections is, for a library paper, every collection it is filed
	// under; Collection is the first, which colours it.
	Collections []string `json:"collections,omitempty"`
	Year        string   `json:"year,omitempty"`
	Authors     string   `json:"authors,omitempty"`
	DOI         string   `json:"doi,omitempty"`
	// CitedBy is how many papers are known to cite this one. For a library
	// paper it is the uncapped total, so the hover reports the real count even
	// when most of those citers were not drawn; for an outside paper it is
	// how many library papers cite it — non-zero only for a reference the
	// library leans on without holding.
	CitedBy int `json:"cited_by"`
	// Reach is, for an outside paper, how many library papers it cites before
	// the per-paper cap trimmed its edges. It is what the map sizes outside
	// papers by. Zero for library papers.
	Reach int    `json:"reach,omitempty"`
	Venue string `json:"venue,omitempty"`
	// Status is "published" for a peer-reviewed venue, "preprint" for a
	// preprint server, and absent when neither is known. Absent is a third
	// answer, not a default: a filter that wants preprints must not be handed
	// every paper nobody has looked up.
	Status string `json:"status,omitempty"`
	// Citations is the paper's own global citation count: an outside paper's
	// from its lookup, a library paper's the one its library pane shows. A
	// pointer so that a looked-up zero is sent and a never-looked-up paper
	// sends nothing.
	Citations *int `json:"citations,omitempty"`
}

// paperMapLink is one citation. Source cites target.
type paperMapLink struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

type paperMapResponse struct {
	Nodes []paperMapNode `json:"nodes"`
	Links []paperMapLink `json:"links"`
	// CiterCap is the per-paper limit the response was built under, so the
	// surface can explain a paper whose drawn citers fall short of its
	// cited_by rather than leaving the gap looking like a bug.
	CiterCap int `json:"citer_cap"`
	// Total is, on the on-demand routes, how many papers answered the question
	// before the response was cut to size. Zero on the map itself.
	Total int `json:"total,omitempty"`
}

// paperGraphHandler serves the whole map for the signed-in user.
func paperGraphHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	citerCap := defaultCiterCap
	if raw := strings.TrimSpace(c.Query("citer_cap")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "citer_cap must be a positive number"})
			return
		}
		if n > maxCiterCap {
			n = maxCiterCap
		}
		citerCap = n
	}

	graph, err := db.GetPaperGraph(user.Email, db.PaperGraphOptions{MaxCitersPerPaper: citerCap})
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[paper-graph] building the map for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load the citation map"})
		return
	}

	c.JSON(http.StatusOK, buildPaperMap(graph, citerCap))
}

// buildPaperMap turns the three row sets into the one node-and-link payload the
// drawing takes.
//
// It is a plain function over plain data so the parts worth getting right can
// be tested without a database: that an edge is only drawn when both of its
// ends exist as nodes, that a citer's node is not emitted when every paper it
// cites has gone, and that a library paper still reports its real citer count
// rather than the handful of citers that survived the cap.
func buildPaperMap(g db.PaperGraph, citerCap int) paperMapResponse {
	out := paperMapResponse{
		Nodes:    make([]paperMapNode, 0, len(g.Papers)+len(g.Citers)),
		Links:    make([]paperMapLink, 0, len(g.Refs)+len(g.Citers)),
		CiterCap: citerCap,
	}

	// Which library papers exist, so an edge can never point at a node that
	// was never emitted — a dangling link is what makes a force layout throw
	// nodes off the canvas rather than draw them.
	known := make(map[string]bool, len(g.Papers))
	for _, p := range g.Papers {
		known[p.ID] = true
	}

	// In-library citations count towards a paper's total too. The citer cache
	// they were derived from usually already names the citing paper, but not
	// always — a reference matched by the parser and never looked up upstream
	// is an edge the cache has no row for — so a paper's count is the larger of
	// what the cache counted and what the map actually draws into it.
	inDegree := make(map[string]int, len(g.Papers))
	for _, r := range g.Refs {
		if !known[r.From] || !known[r.To] {
			continue
		}
		out.Links = append(out.Links, paperMapLink{Source: r.From, Target: r.To})
		inDegree[r.To]++
	}

	for _, l := range addOutsidePapers(&out, g.Citers, g.Missing, known) {
		// Only a citer's edges count towards a library paper's total: a
		// reference's edge points the other way.
		if known[l.Target] {
			inDegree[l.Target]++
		}
	}

	for _, p := range g.Papers {
		cited := p.Citers
		if d := inDegree[p.ID]; d > cited {
			cited = d
		}
		out.Nodes = append(out.Nodes, paperMapNode{
			ID:          p.ID,
			Title:       strings.TrimSpace(p.Title),
			InLibrary:   true,
			Collection:  p.Collection,
			Year:        p.Year,
			Authors:     p.Authors,
			DOI:         p.DOI,
			Venue:       p.Venue,
			Status:      discovery.VenueStatus(p.VenueType, p.DOI),
			CitedBy:     cited,
			Citations:   p.CitationCount,
			Collections: p.Collections,
		})
	}

	return out
}

// addOutsidePapers appends the papers outside the library — citers, and the
// references the library leans on — to a response, with their edges, and
// returns the edges it added.
//
// `known` is the set of library papers an edge may touch. The map passes its
// own paper list, so that an edge can never point at a node that was never
// emitted. The on-demand routes pass nil and send every edge: their answer is
// merged into a map the client already holds, and the client knows better than
// this function which papers are on it.
//
// A citer's edge points from the citer to the library paper; a reference's
// points from the library paper to the reference. That is how the surface
// tells the two kinds of outside paper apart. A paper can be both (it cites
// the library and the library cites it); it is then one node carrying both
// sets of edges, not two dots for one paper.
func addOutsidePapers(out *paperMapResponse, citers []db.PaperGraphCiter, refs []db.PaperGraphReference, known map[string]bool) []paperMapLink {
	var added []paperMapLink
	// Where each outside paper's node sits, so a second mention of the same
	// DOI adds to it instead of starting another.
	outside := make(map[string]int, len(citers)+len(refs))

	for _, cit := range citers {
		id := citerNodePrefix + strings.ToLower(cit.DOI)
		var links []paperMapLink
		for _, target := range cit.Cites {
			if known != nil && !known[target] {
				continue
			}
			links = append(links, paperMapLink{Source: id, Target: target})
		}
		// A citer with nothing left to point at would be a floating grey dot
		// with no explanation, so it is left off the map.
		if len(links) == 0 {
			continue
		}
		added = append(added, links...)
		out.Nodes = append(out.Nodes, paperMapNode{
			ID:        id,
			Title:     citerTitle(cit),
			InLibrary: false,
			Year:      cit.Year,
			Authors:   cit.Authors,
			DOI:       cit.DOI,
			Venue:     cit.Venue,
			Status:    discovery.VenueStatus(cit.VenueType, cit.DOI),
			Citations: cit.CitedByCount,
			Reach:     max(cit.Reach, len(links)),
		})
		outside[id] = len(out.Nodes) - 1
	}

	for _, ref := range refs {
		id := citerNodePrefix + strings.ToLower(ref.DOI)
		var links []paperMapLink
		for _, source := range ref.CitedBy {
			if known != nil && !known[source] {
				continue
			}
			links = append(links, paperMapLink{Source: source, Target: id})
		}
		if len(links) == 0 {
			continue
		}
		added = append(added, links...)
		if i, ok := outside[id]; ok {
			out.Nodes[i].CitedBy += len(links)
			continue
		}
		out.Nodes = append(out.Nodes, paperMapNode{
			ID:        id,
			Title:     citerTitle(db.PaperGraphCiter{DOI: ref.DOI, Title: ref.Title, Authors: ref.Authors, Year: ref.Year}),
			InLibrary: false,
			Year:      ref.Year,
			Authors:   ref.Authors,
			DOI:       ref.DOI,
			// A reference has never been looked up, so the DOI's registrant
			// is all there is to go on: enough to recognise an arXiv id.
			Status:  discovery.VenueStatus("", ref.DOI),
			CitedBy: len(links),
		})
		outside[id] = len(out.Nodes) - 1
	}

	out.Links = append(out.Links, added...)
	return added
}

// paperGraphCitersHandler serves every outside citer of one library paper.
//
// The map draws each paper's best few citers and says how many it left out;
// this is what answers "show me the rest" — for the one paper the reader asked
// about, rather than by raising the cap for the whole library and burying it.
func paperGraphCitersHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id := strings.TrimSpace(c.Query("id"))
	if _, err := uuid.Parse(id); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "id must be a paper in your library"})
		return
	}

	citers, total, err := db.GetPaperCiters(user.Email, id)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[paper-graph] citers of %s for %s: %v", id, logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load the citing papers"})
		return
	}

	out := paperMapResponse{Nodes: []paperMapNode{}, Links: []paperMapLink{}, Total: total}
	addOutsidePapers(&out, citers, nil, nil)
	c.JSON(http.StatusOK, out)
}

// paperGraphCommonHandler serves what a handful of library papers share: the
// outside papers citing all of them, and the unowned references all of them
// cite.
//
// Papers in the library that do either are not repeated here. Citations
// between library papers are never capped, so the map the client already holds
// has every one of them.
func paperGraphCommonHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	seen := map[string]bool{}
	var ids []string
	for _, raw := range strings.Split(c.Query("ids"), ",") {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" || seen[id] {
			continue
		}
		if _, err := uuid.Parse(id); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ids must be papers in your library"})
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) < 2 || len(ids) > db.MaxCommonPapers {
		c.JSON(http.StatusBadRequest, gin.H{"error": "choose between 2 and " + strconv.Itoa(db.MaxCommonPapers) + " papers"})
		return
	}

	citers, total, err := db.GetCommonCiters(user.Email, ids)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[paper-graph] common citers for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load the shared citations"})
		return
	}
	refs, err := db.GetSharedReferences(user.Email, ids)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[paper-graph] shared references for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load the shared citations"})
		return
	}

	out := paperMapResponse{Nodes: []paperMapNode{}, Links: []paperMapLink{}, Total: total}
	addOutsidePapers(&out, citers, refs, nil)
	c.JSON(http.StatusOK, out)
}

// citerTitle names an outside paper for a tooltip.
//
// Upstream citation data is frequently missing a title, and a node whose
// tooltip reads "" is a node the reader cannot ask anything about. Falling back
// to the authors and then to the bare DOI at least says which paper it is.
//
// The title is passed through whole rather than through rag.CleanDisplayTitle:
// that cleaner exists to rescue a title parsed out of a reference string, and
// its 60-character truncation would cut the one thing a hover is for.
func citerTitle(c db.PaperGraphCiter) string {
	if t := strings.TrimSpace(c.Title); t != "" {
		return t
	}
	if c.Authors != "" {
		if c.Year != "" {
			return c.Authors + " (" + c.Year + ")"
		}
		return c.Authors
	}
	return c.DOI
}
