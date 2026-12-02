package discovery

import (
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// ── Learning from what the reader decided ───────────────────────────────────
//
// Hiding and saving used to do one thing: take a paper off the feed. But a
// verdict says more than "not this one". A reader who has hidden three papers
// from one venue in this collection, or saved two papers by one author, has
// told the ranking something about the next paper from that venue or author.
//
// The lesson is kept small and local on purpose. It is learnt from one
// collection's verdicts and applied to that collection's feed only, it nudges
// a paper within its overlap tier rather than across tiers, and a single
// verdict about a venue teaches nothing: one hidden CVPR paper is a verdict on
// that paper, three are a pattern.

const (
	// feedbackAuthorStep is what each earlier verdict on one of a paper's
	// authors moves its score, capped at feedbackAuthorCap either way.
	feedbackAuthorStep = 4.0
	feedbackAuthorCap  = 8.0

	// feedbackVenueStep applies per verdict beyond the first on a venue, so a
	// venue needs at least two verdicts to count; feedbackVenueCap bounds it.
	feedbackVenueStep = 2.5
	feedbackVenueCap  = 7.5

	// FeedbackSignalLimit is how many recent verdicts a lesson is learnt from.
	FeedbackSignalLimit = 200

	// promptFeedbackExamples is how many saved and hidden titles each are shown
	// to the model as examples of what this reader wants here.
	promptFeedbackExamples = 6
)

// Feedback is what one collection's verdicts teach the ranking.
type Feedback struct {
	// author and venue map a normalised name to (saved - hidden) verdicts.
	author map[string]int
	venue  map[string]int
	// Saved and Hidden are recent titles, newest first, for the prompt.
	Saved  []string
	Hidden []string
}

// LearnFeedback turns a collection's recent verdicts into a Feedback.
func LearnFeedback(signals []db.DiscoveryFeedbackSignal) *Feedback {
	if len(signals) == 0 {
		return nil
	}
	f := &Feedback{author: map[string]int{}, venue: map[string]int{}}
	for _, s := range signals {
		delta := 1
		if s.State == db.DiscoveryHidden {
			delta = -1
		}
		for _, a := range splitAuthors(s.Authors) {
			f.author[a] += delta
		}
		if v := normaliseVenue(s.Venue); v != "" {
			f.venue[v] += delta
		}
		if t := strings.TrimSpace(s.Title); t != "" {
			switch {
			case s.State == db.DiscoveryHidden && len(f.Hidden) < promptFeedbackExamples:
				f.Hidden = append(f.Hidden, t)
			case s.State == db.DiscoverySaved && len(f.Saved) < promptFeedbackExamples:
				f.Saved = append(f.Saved, t)
			}
		}
	}
	return f
}

// adjust is the score change and the signal (if any) the lesson gives one
// candidate. Only a positive lesson is explained on the row: "you hid papers
// like this" is not a reason anyone reads a paper for.
func (f *Feedback) adjust(c db.DiscoveryCandidate) (float64, string) {
	if f == nil {
		return 0, ""
	}
	var authorNet int
	for _, a := range splitAuthors(c.Authors) {
		authorNet += f.author[a]
	}
	authorDelta := clamp(float64(authorNet)*feedbackAuthorStep, feedbackAuthorCap)

	var venueDelta float64
	if n := f.venue[normaliseVenue(c.Venue)]; n >= 2 || n <= -2 {
		sign := 1.0
		if n < 0 {
			sign, n = -1, -n
		}
		venueDelta = sign * clamp(float64(n-1)*feedbackVenueStep, feedbackVenueCap)
	}

	var signal string
	switch {
	case authorDelta > 0:
		signal = "By an author whose papers you saved from this feed"
	case venueDelta > 0:
		signal = "From a venue you keep saving papers from"
	}
	return authorDelta + venueDelta, signal
}

func clamp(v, limit float64) float64 {
	if v > limit {
		return limit
	}
	if v < -limit {
		return -limit
	}
	return v
}

// splitAuthors turns a "; "-separated author list into normalised names.
func splitAuthors(authors string) []string {
	var out []string
	for _, a := range strings.Split(authors, ";") {
		a = strings.ToLower(strings.Join(strings.Fields(a), " "))
		if a != "" {
			out = append(out, a)
		}
	}
	return out
}
