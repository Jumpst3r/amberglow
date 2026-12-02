package user

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

// ── Refreshing the looked-up lanes ──────────────────────────────────────────
//
// Two lanes are looked up from OpenAlex rather than read from caches the rest
// of the app keeps: papers sharing the collection's references (bibliographic
// coupling) and papers OpenAlex lists as related to the collection's papers.
// Both are refreshed per collection by the ranking worker, at most weekly, in
// a handful of batched requests, before the pass builds the feed it ranks.

const (
	// laneRefreshInterval is how long a collection's looked-up lanes stand.
	laneRefreshInterval = 7 * 24 * time.Hour
	// laneRefreshTimeout bounds one collection's lookups.
	laneRefreshTimeout = 90 * time.Second

	// couplingRefs is how many of the collection's references are asked
	// about; the most widely cited within the collection come first.
	couplingRefs = 80
	// couplingWindow is how far back the coupling lane looks: it exists to
	// find new parallel work, not the field's back catalogue.
	couplingWindow = 3 * 365 * 24 * time.Hour
	// couplingScan is how many recent works citing any of those references
	// are read to find the ones sharing several.
	couplingScan = 400
	// couplingMinShared is how many references a work must share with the
	// collection to count; couplingMinSharedSmall applies to collections
	// with few known references, where three is out of reach.
	couplingMinShared      = 3
	couplingMinSharedSmall = 2
	couplingSmallRefs      = 20

	// relatedSources is how many of the collection's papers (newest first)
	// have their related works read.
	relatedSources = 100
	// laneKeep is how many rows each lane keeps per collection.
	laneKeep = 80
)

// The OpenAlex calls behind the lanes. Tests set them to nil so a ranking
// pass never leaves the process.
var (
	laneResolveIDs   = openalex.DefaultClient.ResolveWorkIDs
	laneCitingAny    = openalex.DefaultClient.WorksCitingAny
	laneRelatedIDs   = openalex.DefaultClient.RelatedWorkIDs
	laneWorksByIDs   = openalex.DefaultClient.WorksByIDs
	laneLookupsReady = func() bool { return laneResolveIDs != nil }
)

// lanesDue reports whether a collection's looked-up lanes are older than
// laneRefreshInterval (or were never looked up).
func lanesDue(userID, collection string) bool {
	at, err := db.DiscoveryLanesRefreshedAt(userID, collection)
	if err != nil {
		logging.Errorf("[discovery-lanes] reading refresh time for %s/%q: %v", logsafe.User(userID), collection, err)
		return false
	}
	return at.IsZero() || time.Since(at) >= laneRefreshInterval
}

// refreshCollectionLanes looks up the coupling and related lanes for one
// collection and stores them. A lane whose lookup fails keeps what it had: an
// outage must not empty a feed. Returns whether anything was stored.
func refreshCollectionLanes(ctx context.Context, userID, collection string) bool {
	if !laneLookupsReady() {
		return false
	}
	if _, _, _, disableOA, err := db.GetIntegrationPrefs(userID); err == nil && disableOA {
		// The reader opted out of OpenAlex; the lanes stay empty, and are not
		// asked about again for a week.
		_ = db.MarkDiscoveryLanesRefreshed(userID, collection)
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, laneRefreshTimeout)
	defer cancel()

	papers, err := db.ListCollectionPapers(userID, collection)
	if err != nil {
		logging.Errorf("[discovery-lanes] listing papers for %s/%q: %v", logsafe.User(userID), collection, err)
		return false
	}
	own := map[string]bool{}
	for _, p := range papers {
		if p.DOI != "" {
			own[p.DOI] = true
		}
	}

	stored := false
	if items, ok := lookupCoupling(ctx, userID, collection, own); ok {
		if err := db.ReplaceLaneItems(userID, collection, db.LaneCoupling, items); err != nil {
			logging.Errorf("[discovery-lanes] storing coupling for %s/%q: %v", logsafe.User(userID), collection, err)
		} else {
			stored = true
		}
	}
	if items, ok := lookupRelated(ctx, papers, own); ok {
		if err := db.ReplaceLaneItems(userID, collection, db.LaneRelated, items); err != nil {
			logging.Errorf("[discovery-lanes] storing related for %s/%q: %v", logsafe.User(userID), collection, err)
		} else {
			stored = true
		}
	}
	if err := db.MarkDiscoveryLanesRefreshed(userID, collection); err != nil {
		logging.Errorf("[discovery-lanes] stamping refresh for %s/%q: %v", logsafe.User(userID), collection, err)
	}
	return stored
}

// lookupCoupling finds recent works sharing several references with the
// collection. ok is false when the lookup failed and the lane should keep its
// previous rows.
func lookupCoupling(ctx context.Context, userID, collection string, own map[string]bool) ([]db.LaneItem, bool) {
	refs, err := db.ListCollectionReferences(userID, collection, couplingRefs*2)
	if err != nil {
		logging.Errorf("[discovery-lanes] listing references for %s/%q: %v", logsafe.User(userID), collection, err)
		return nil, false
	}
	// The collection's own papers are not references to couple on: a paper
	// citing them is the "cites" lane's.
	var dois []string
	seedsOf := map[string][]db.DiscoverySeed{}
	for _, r := range refs {
		if own[r.DOI] || len(dois) >= couplingRefs {
			continue
		}
		dois = append(dois, r.DOI)
		seedsOf[r.DOI] = r.Seeds
	}
	if len(dois) < couplingMinSharedSmall {
		return []db.LaneItem{}, true
	}
	minShared := couplingMinShared
	if len(dois) < couplingSmallRefs {
		minShared = couplingMinSharedSmall
	}

	ids, err := laneResolveIDs(ctx, dois)
	if err != nil && len(ids) == 0 {
		logging.Ctx(ctx).Warnf("[discovery-lanes] resolving references: %v", err)
		return nil, false
	}
	refOf := make(map[string]string, len(ids))
	idList := make([]string, 0, len(ids))
	for _, d := range dois {
		if id, ok := ids[d]; ok {
			refOf[id] = d
			idList = append(idList, id)
		}
	}
	from := time.Now().Add(-couplingWindow).Format("2006-01-02")
	works, err := laneCitingAny(ctx, idList, from, couplingScan)
	if err != nil && len(works) == 0 {
		logging.Ctx(ctx).Warnf("[discovery-lanes] works sharing references: %v", err)
		return nil, false
	}

	var out []db.LaneItem
	for _, w := range works {
		if len(w.Cites) < minShared || own[w.DOI] {
			continue
		}
		var seeds []db.DiscoverySeed
		seen := map[string]bool{}
		for _, id := range w.Cites {
			for _, s := range seedsOf[refOf[id]] {
				if !seen[s.DocID] {
					seen[s.DocID] = true
					seeds = append(seeds, s)
				}
			}
		}
		out = append(out, laneItem(w.WorkRef, len(w.Cites), seeds))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Strength > out[j].Strength })
	if len(out) > laneKeep {
		out = out[:laneKeep]
	}
	return out, true
}

// lookupRelated reads OpenAlex's related works for the collection's papers
// and keeps the ones listed for the most of them.
func lookupRelated(ctx context.Context, papers []db.CollectionPaper, own map[string]bool) ([]db.LaneItem, bool) {
	var dois []string
	byDOI := map[string]db.CollectionPaper{}
	for _, p := range papers {
		if p.DOI == "" || len(dois) >= relatedSources {
			continue
		}
		if _, dup := byDOI[p.DOI]; dup {
			continue
		}
		dois = append(dois, p.DOI)
		byDOI[p.DOI] = p
	}
	if len(dois) == 0 {
		return []db.LaneItem{}, true
	}
	rel, err := laneRelatedIDs(ctx, dois)
	if err != nil && len(rel) == 0 {
		logging.Ctx(ctx).Warnf("[discovery-lanes] related works: %v", err)
		return nil, false
	}
	sources := map[string][]db.DiscoverySeed{}
	for src, ids := range rel {
		p := byDOI[src]
		for _, id := range ids {
			sources[id] = append(sources[id], db.DiscoverySeed{DocID: p.ID, Title: p.Title})
		}
	}
	ids := make([]string, 0, len(sources))
	for id := range sources {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if len(sources[ids[i]]) != len(sources[ids[j]]) {
			return len(sources[ids[i]]) > len(sources[ids[j]])
		}
		return ids[i] < ids[j]
	})
	// Ask for a few more than are kept: some have no DOI, some are owned.
	if len(ids) > laneKeep+laneKeep/2 {
		ids = ids[:laneKeep+laneKeep/2]
	}
	works, err := laneWorksByIDs(ctx, ids)
	if err != nil && len(works) == 0 {
		logging.Ctx(ctx).Warnf("[discovery-lanes] resolving related works: %v", err)
		return nil, false
	}
	var out []db.LaneItem
	for _, w := range works {
		if own[w.DOI] {
			continue
		}
		seeds := sources[w.ID]
		out = append(out, laneItem(w, len(seeds), seeds))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Strength > out[j].Strength })
	if len(out) > laneKeep {
		out = out[:laneKeep]
	}
	return out, true
}

func laneItem(w openalex.WorkRef, strength int, seeds []db.DiscoverySeed) db.LaneItem {
	cited := -1
	if w.HasCitedBy {
		cited = w.CitedByCount
	}
	return db.LaneItem{
		DOI: strings.ToLower(w.DOI), Title: w.Title, Authors: w.Authors, PubYear: w.PubYear,
		Venue: w.Venue, VenueType: w.VenueType, CitedBy: cited, Strength: strength, Seeds: seeds,
	}
}
