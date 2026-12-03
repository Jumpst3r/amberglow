package user

import (
	"fmt"
	"testing"
	"time"
)

func TestEnrichmentCache(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := newEnrichmentCache(time.Hour, 3)
	c.now = func() time.Time { return now }

	if _, ok := c.get("10.1/a"); ok {
		t.Fatal("empty cache hit")
	}
	c.put("10.1/A", paperEnrichment{Title: "A"})
	if v, ok := c.get(" 10.1/a "); !ok || v.Title != "A" {
		t.Fatalf("lookup is not case/space-insensitive: %+v %t", v, ok)
	}

	now = now.Add(2 * time.Hour)
	if _, ok := c.get("10.1/a"); ok {
		t.Fatal("expired entry served")
	}

	for i := range 10 {
		c.put(fmt.Sprintf("10.1/%d", i), paperEnrichment{})
	}
	if n := len(c.entries); n > 3 {
		t.Fatalf("cache grew to %d entries past its cap of 3", n)
	}
	if _, ok := c.get("10.1/9"); !ok {
		t.Fatal("the entry just stored was evicted")
	}
}
