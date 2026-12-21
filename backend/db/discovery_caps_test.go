package db

import (
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
)

// Requests sent together cannot each find room for one more watch or follow.
func TestDiscoveryCapsHoldUnderConcurrentRequests(t *testing.T) {
	requireTestDB(t)
	user := "caps-" + uuid.NewString()
	t.Cleanup(func() {
		_, _ = DB.Exec(`DELETE FROM discovery_watches WHERE user_id = $1`, user)
		_, _ = DB.Exec(`DELETE FROM followed_authors WHERE user_id = $1`, user)
	})
	const max, tries = 5, 30

	var wg sync.WaitGroup
	errs := make(chan error, 2*tries)
	for i := range tries {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := CreateDiscoveryWatchUpTo(user, "", fmt.Sprintf("topic %d", i), max); err != nil && err != ErrWatchLimit {
				errs <- err
			}
		}()
		go func() {
			defer wg.Done()
			if err := FollowAuthorUpTo(user, fmt.Sprintf("A%d", i), "Someone", "", nil, max); err != nil && err != ErrFollowLimit {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if n, err := CountDiscoveryWatches(user); err != nil || n != max {
		t.Fatalf("watches = %d (%v), want %d", n, err, max)
	}
	var follows int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM followed_authors WHERE user_id = $1`, user).Scan(&follows); err != nil || follows != max {
		t.Fatalf("follows = %d (%v), want %d", follows, err, max)
	}

	// At the cap, an author already followed is still refreshed.
	var first string
	if err := DB.QueryRow(`SELECT author_id FROM followed_authors WHERE user_id = $1 LIMIT 1`, user).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if err := FollowAuthorUpTo(user, first, "Renamed", "", nil, max); err != nil {
		t.Fatalf("refreshing a followed author at the cap: %v", err)
	}
}
