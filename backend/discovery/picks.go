package discovery

import "strings"

// ── Telling the reader about new top picks ──────────────────────────────────
//
// A scheduled ranking pass runs while nobody is looking, so the one thing it
// finds that is worth interrupting someone for — a paper the model rates
// highly that it has not put in front of them before — would otherwise wait
// until they happened to open that collection's feed. NewTopPicks decides which
// papers, if any, are worth a notification.
//
// It is deliberately stingy. A notification that lists ten papers is a feed,
// and the feed already exists; the inbox gets the two or three the reader
// would most regret missing, and only when they are new.

const (
	// MaxNotifiedPicks caps how many papers one notification names.
	MaxNotifiedPicks = 3

	// topPickWindow is how far down the ranked feed a paper may sit and still
	// count as a top pick. Past the first screenful a recommendation is one the
	// reader will see in passing, not one to be told about.
	topPickWindow = 5

	// TopPickWindow is topPickWindow for the other surfaces that show top
	// picks (the library's strip): one bar for "a top pick" everywhere.
	TopPickWindow = topPickWindow

	// MinNotifiedRelevance is the model rating a paper needs to be announced.
	// Below this the model picked it but would not stake much on it.
	MinNotifiedRelevance = 75
)

// NewTopPicks returns the papers worth a notification after a ranking pass:
// those near the top of the feed once next is applied, rated at least
// MinNotifiedRelevance, that prev had not already picked and that are not in
// alreadyNotified (lower-cased DOIs). At most MaxNotifiedPicks, best first.
//
// A nil prev is a collection's first ranking, where every top pick is new.
func NewTopPicks(feed []Item, prev, next *Ranking, alreadyNotified map[string]bool) []Item {
	if next == nil || len(next.Picks) == 0 {
		return nil
	}
	ranked := Apply(feed, next)
	var out []Item
	for i, it := range ranked {
		if i >= topPickWindow || len(out) >= MaxNotifiedPicks {
			break
		}
		doi := strings.ToLower(it.DOI)
		if doi == "" || it.Reason == "" || it.LLMRelevance < MinNotifiedRelevance {
			continue
		}
		if alreadyNotified[doi] {
			continue
		}
		if prev != nil {
			if _, seen := prev.Picks[doi]; seen {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}
