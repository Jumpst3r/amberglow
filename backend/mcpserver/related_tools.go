package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/dedup"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

type findRelatedWorkArgs struct {
	Limit int `json:"limit,omitempty" jsonschema:"maximum number of results to return (default 20, max 100)"`
}

// relatedWork is one external paper after every spelling of it is merged.
type relatedWork struct {
	title, authors, year, dblpRec, doi string
	citing                             map[string]bool
	spellings                          int
}

func registerFindRelatedWork(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "find_related_work",
		Description: "Find the papers your library cites most that are not yet in it, ranked by how many of your documents cite them, with DOI and dblp links where known. " +
			"Different spellings of one reference are counted as one paper, and papers you already have (by DOI or title) are left out. " +
			"To add one, download its PDF yourself and send it with upload_document.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args findRelatedWorkArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 20
		}
		if limit > 100 {
			limit = 100
		}

		groups, err := db.ListExternalCitationGroups(user.Email)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp find_related_work: %v", err)
			return errResult("failed to query citations"), nil, nil
		}
		if len(groups) == 0 {
			return textResult("No external citations found. Ingest some documents first — citations are extracted automatically."), nil, nil
		}
		library, err := db.ListDocumentsByUserID(user.Email)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp find_related_work: library: %v", err)
			return errResult("failed to list documents"), nil, nil
		}

		works := mergeCitationGroups(groups)
		works = dropWorksInLibrary(works, library)
		var ranked []*relatedWork
		for _, w := range works {
			if len(w.citing) >= 2 {
				ranked = append(ranked, w)
			}
		}
		sort.SliceStable(ranked, func(i, j int) bool {
			if len(ranked[i].citing) != len(ranked[j].citing) {
				return len(ranked[i].citing) > len(ranked[j].citing)
			}
			return ranked[i].title < ranked[j].title
		})
		if len(ranked) > limit {
			ranked = ranked[:limit]
		}
		if len(ranked) == 0 {
			return textResult("No paper outside your library is cited by two or more of your documents."), nil, nil
		}

		var b strings.Builder
		fmt.Fprintf(&b, "Top %d most-cited external papers (not yet in your library):\n\n", len(ranked))
		for i, w := range ranked {
			if w.dblpRec == "" {
				w.dblpRec = lookupDblpKey(w.title)
			}
			fmt.Fprintf(&b, "%d. %s\n", i+1, w.title)
			if w.authors != "" {
				fmt.Fprintf(&b, "   Authors: %s\n", w.authors)
			}
			if w.year != "" {
				fmt.Fprintf(&b, "   Year: %s\n", w.year)
			}
			fmt.Fprintf(&b, "   Cited by: %d document(s) in your library\n", len(w.citing))
			if w.dblpRec != "" {
				fmt.Fprintf(&b, "   dblp: https://dblp.org/rec/%s\n", w.dblpRec)
			}
			if w.doi != "" {
				fmt.Fprintf(&b, "   DOI: https://doi.org/%s\n", w.doi)
			}
			b.WriteString("\n")
		}
		return textResult(b.String()), nil, nil
	})
}

// mergeCitationGroups folds the spellings of one reference together: two
// groups are the same work when they share a DOI or a normalised title. The
// most-cited spelling names the work, and the citing documents are a union,
// so a paper cited once as "Controlled-Channel Attacks" and once as
// "Controlled-channel attacks" counts as cited twice.
func mergeCitationGroups(groups []db.ExternalCitationGroup) []*relatedWork {
	byKey := map[string]*relatedWork{}
	var all []*relatedWork
	best := map[*relatedWork]int{}
	for _, g := range groups {
		doi := strings.ToLower(strings.TrimSpace(g.DOI))
		title := dedup.NormaliseTitle(g.Title)
		var w *relatedWork
		if doi != "" {
			w = byKey["doi:"+doi]
		}
		if w == nil && len(title) >= 12 {
			w = byKey["title:"+title]
		}
		if w == nil {
			w = &relatedWork{citing: map[string]bool{}}
			all = append(all, w)
		}
		if doi != "" {
			byKey["doi:"+doi] = w
		}
		if len(title) >= 12 {
			byKey["title:"+title] = w
		}
		for _, d := range g.CitingDocs {
			w.citing[d] = true
		}
		w.spellings++
		if len(g.CitingDocs) > best[w] {
			best[w] = len(g.CitingDocs)
			w.title, w.authors, w.year = g.Title, g.Authors, g.Year
		}
		if w.doi == "" {
			w.doi = strings.TrimSpace(g.DOI)
		}
		if w.dblpRec == "" {
			w.dblpRec = g.DblpRec
		}
	}
	return all
}

// dropWorksInLibrary removes works the library already holds, by DOI or by a
// title close enough to be the same paper — the journal version of a
// conference paper has a different DOI but the same title, and recommending
// it as missing is noise.
func dropWorksInLibrary(works []*relatedWork, library []db.Document) []*relatedWork {
	dois := map[string]bool{}
	var titles []string
	exact := map[string]bool{}
	for _, d := range library {
		if doi := strings.ToLower(strings.TrimSpace(d.DOI)); doi != "" {
			dois[doi] = true
		}
		if t := dedup.NormaliseTitle(d.Description); len(t) >= 12 {
			titles = append(titles, t)
			exact[t] = true
		}
	}
	var out []*relatedWork
	for _, w := range works {
		if w.doi != "" && dois[strings.ToLower(w.doi)] {
			continue
		}
		t := dedup.NormaliseTitle(w.title)
		if exact[t] {
			continue
		}
		// The fuzzy comparison is only worth running for works that can make
		// the list at all.
		held := false
		if len(w.citing) >= 2 && len(t) >= 12 {
			for _, lt := range titles {
				if dedup.TitleSimilarity(t, lt) >= 0.92 {
					held = true
					break
				}
			}
		}
		if !held {
			out = append(out, w)
		}
	}
	return out
}

// lookupDblpKey finds a work's dblp record by title in the local index, when
// the citation extractor did not record one. Only an exact normalised-title
// match is taken: a near miss would link a different paper.
var lookupDblpKey = func(title string) string {
	info, err := rag.SearchDblpDetailed(title)
	if err != nil || info == nil {
		return ""
	}
	want := dedup.NormaliseTitle(title)
	for _, r := range info.Results {
		if dedup.NormaliseTitle(r.Title) == want {
			return r.Key
		}
	}
	return ""
}
