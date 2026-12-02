package user

import (
	"os"
	"testing"
)

// TestMain keeps the package's tests offline: building a discovery feed would
// otherwise look unknown citation counts up in OpenAlex.
func TestMain(m *testing.M) {
	feedImpactLookup = nil
	windowAbstractLookup = nil
	laneResolveIDs, laneCitingAny, laneRelatedIDs, laneWorksByIDs = nil, nil, nil, nil
	recentWorksByAuthors = nil
	semanticEmbed, semanticDocChunks = nil, nil
	searchRecentWorks, suggestWatchQueries = nil, nil
	os.Exit(m.Run())
}
