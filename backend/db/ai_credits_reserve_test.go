package db

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// An allowance reads as used up once what is left cannot cover one answer,
// which is when the hold before the answer starts refusing it, and the
// warning comes a fifth of the allowance before that.
func TestCreditsFromJudgesByTheAnswerReserve(t *testing.T) {
	const limit = 1000                    // credits
	const reserve = 126 * MicrosPerCredit // one answer at most
	cases := []struct {
		name            string
		spent           int64
		warn, exhausted bool
	}{
		{"fresh", 0, false, false},
		{"under the warning", 600_000, false, false},
		{"warned before the bar reaches 80%", 700_000, true, false},
		{"an answer still fits", 874_000, true, false},
		{"too little left for an answer", 875_000, true, true},
		{"spent", 1_000_000, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := creditsFrom(limit, c.spent, reserve)
			if b.Warn != c.warn || b.Exhausted != c.exhausted {
				t.Fatalf("warn=%v exhausted=%v, want %v %v", b.Warn, b.Exhausted, c.warn, c.exhausted)
			}
			if b.ReserveCredits != 126 || b.LimitCredits != limit {
				t.Fatalf("reserve=%d limit=%d", b.ReserveCredits, b.LimitCredits)
			}
		})
	}
	// An allowance smaller than one answer can never answer, and says so.
	if b := creditsFrom(100, 0, reserve); !b.Exhausted {
		t.Fatalf("100-credit allowance with a 126-credit answer: not exhausted")
	}
	// No limit: nothing to warn about or run out of.
	if b := creditsFrom(0, 5_000_000, reserve); b.Warn || b.Exhausted || b.ReserveCredits != 0 {
		t.Fatalf("unlimited: %+v", b)
	}
	// Without a reserve (no priced answer model) the limit itself decides.
	if b := creditsFrom(limit, 999_999, 0); b.Exhausted {
		t.Fatalf("no reserve, a sliver left: exhausted")
	}
}

func TestAICreditsRefusalMessage(t *testing.T) {
	if got := AICreditsRefusalMessage(ErrAICreditsExhausted); !strings.HasPrefix(got, "You have used this month's AI credits.") {
		t.Fatalf("plain refusal: %q", got)
	}
	got := AICreditsRefusalMessage(&CreditsShortError{LeftMicros: 40_500})
	if !strings.Contains(got, "too few AI credits left for this (40 credits)") || !strings.Contains(got, "renew on") {
		t.Fatalf("short refusal: %q", got)
	}
	if got := AICreditsRefusalMessage(&CreditsShortError{LeftMicros: 1_200}); !strings.Contains(got, "(1 credit)") {
		t.Fatalf("one credit: %q", got)
	}
	if got := AICreditsRefusalMessage(&CreditsShortError{LeftMicros: 300}); !strings.HasPrefix(got, "You have used") {
		t.Fatalf("less than a credit left reads as used up: %q", got)
	}
	if !errors.Is(&CreditsShortError{}, ErrAICreditsExhausted) {
		t.Fatal("CreditsShortError does not match ErrAICreditsExhausted")
	}
}

// A refused hold says how much was left, holds in force counted, and the
// committed total a door check reads includes them too.
func TestHoldAICostSaysWhatIsLeft(t *testing.T) {
	requireTestDB(t)
	user := "short-" + uuid.NewString() + "@example.test"
	t.Cleanup(func() {
		_, _ = DB.Exec(`DELETE FROM ai_usage_events WHERE charged_user_id = $1`, user)
		_, _ = DB.Exec(`DELETE FROM ai_credit_holds WHERE user_id = $1`, user)
	})
	ctx := context.Background()
	if _, err := DB.Exec(`INSERT INTO ai_usage_events (charged_user_id, provider, estimated_cost_micros) VALUES ($1, 'test', 900000)`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := HoldAICost(ctx, user, 1_000_000, 30_000, time.Minute); err != nil {
		t.Fatal(err)
	}
	committed, err := AICreditsCommittedMicros(ctx, user)
	if err != nil || committed != 930_000 {
		t.Fatalf("committed = %d, %v; want 930000", committed, err)
	}
	_, err = HoldAICost(ctx, user, 1_000_000, 100_000, time.Minute)
	var short *CreditsShortError
	if !errors.As(err, &short) || short.LeftMicros != 70_000 {
		t.Fatalf("err = %v; want a CreditsShortError with 70000 left", err)
	}
}

// Documents held back for AI credits are claimed once across sweeps, and one
// that waits again for credits does not use up its attempts.
func TestClaimCreditsReindexTargets(t *testing.T) {
	requireTestDB(t)
	user := "reindex-" + uuid.NewString() + "@example.test"
	other := "reindex-other-" + uuid.NewString() + "@example.test"
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM documents WHERE user_id IN ($1, $2)`, user, other) })
	insert := func(owner, blob, skipped string, deleted bool) string {
		t.Helper()
		var id string
		if err := DB.QueryRow(`
			INSERT INTO documents (file_name, description, authors, user_id, pdf_blob_name, embedding_skipped, deleted_at)
			VALUES ('f.pdf', 'A paper', 'A. Author', $1, $2, $3, CASE WHEN $4 THEN NOW() END) RETURNING id::text`,
			owner, blob, skipped, deleted).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	waiting := insert(user, "w.pdf", EmbeddingSkippedAICredits, false)
	insert(user, "big.pdf", EmbeddingSkippedTooLarge, false) // too large: never re-indexed
	insert(user, "t.pdf", EmbeddingSkippedAICredits, true)   // in the trash
	insert(user, "", EmbeddingSkippedAICredits, false)       // no PDF to index
	insert(other, "o.pdf", EmbeddingSkippedAICredits, false)

	owners, err := CreditsReindexOwners(100)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(owners, user) || !contains(owners, other) {
		t.Fatalf("owners = %v; want both accounts", owners)
	}

	got, err := ClaimCreditsReindexTargets(user, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != waiting || got[0].PDFBlobName != "w.pdf" {
		t.Fatalf("claimed %+v; want only %s", got, waiting)
	}
	// Claimed: a second sweep leaves it until the retry interval passes, and
	// so does the reader asking within ten minutes of it.
	if again, _ := ClaimCreditsReindexTargets(user, "", 10); len(again) != 0 {
		t.Fatalf("claimed twice: %+v", again)
	}
	if again, _ := ClaimCreditsReindexTargets(user, waiting, 10); len(again) != 0 {
		t.Fatalf("reader's ask claimed a document queued a moment ago: %+v", again)
	}
	if owners, _ := CreditsReindexOwners(100); contains(owners, user) {
		t.Fatalf("owner still listed while its document is queued")
	}
	// Someone else cannot claim it by id.
	if _, err := DB.Exec(`UPDATE documents SET reindex_requested_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, waiting); err != nil {
		t.Fatal(err)
	}
	if theirs, _ := ClaimCreditsReindexTargets(other, waiting, 10); len(theirs) != 0 {
		t.Fatalf("another account claimed it: %+v", theirs)
	}
	if mine, _ := ClaimCreditsReindexTargets(user, waiting, 10); len(mine) != 1 {
		t.Fatalf("the owner's ask an hour later claimed %d", len(mine))
	}

	attempts := func() int {
		return countRows(t, `SELECT reindex_attempts FROM documents WHERE id = $1`, waiting)
	}
	if n := attempts(); n != 2 {
		t.Fatalf("attempts = %d after two claims", n)
	}
	// The job found the credits short again: it waited, it did not fail.
	if err := SetDocumentEmbeddingSkipped(waiting, EmbeddingSkippedAICredits); err != nil {
		t.Fatal(err)
	}
	if n := attempts(); n != 1 {
		t.Fatalf("attempts = %d after waiting again; want 1", n)
	}
	// Indexed: the count starts afresh and the document is no longer waiting.
	if err := SetDocumentEmbeddingSkipped(waiting, ""); err != nil {
		t.Fatal(err)
	}
	if n := attempts(); n != 0 {
		t.Fatalf("attempts = %d once indexed", n)
	}
	if _, err := DB.Exec(`UPDATE documents SET reindex_requested_at = NULL WHERE id = $1`, waiting); err != nil {
		t.Fatal(err)
	}
	if got, _ := ClaimCreditsReindexTargets(user, "", 10); len(got) != 0 {
		t.Fatalf("an indexed document was claimed: %+v", got)
	}

	// A document whose re-index has failed creditsReindexMaxAttempts times is
	// not claimed again, by a sweep or by the reader asking for it.
	failing := insert(user, "f.pdf", EmbeddingSkippedAICredits, false)
	if _, err := DB.Exec(`UPDATE documents SET reindex_attempts = $2, reindex_requested_at = NOW() - INTERVAL '1 day' WHERE id = $1`,
		failing, creditsReindexMaxAttempts); err != nil {
		t.Fatal(err)
	}
	if got, _ := ClaimCreditsReindexTargets(user, failing, 10); len(got) != 0 {
		t.Fatalf("the reader's ask claimed a document out of attempts: %+v", got)
	}
	if got, _ := ClaimCreditsReindexTargets(user, "", 10); len(got) != 0 {
		t.Fatalf("a sweep claimed a document out of attempts: %+v", got)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
