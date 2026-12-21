package avatarproxy

import (
	"container/list"
	"fmt"
	"testing"
	"time"
)

func TestAllowedOnlyAvatarHosts(t *testing.T) {
	old := Hosts
	Hosts = []string{"avatars.example.test", "img.example.test"}
	t.Cleanup(func() { Hosts = old })

	ok := []string{
		"https://avatars.example.test/u/123?v=4",
		"https://img.example.test/a/abc=s96-c",
	}
	bad := []string{
		"http://avatars.example.test/u/123",
		"https://evil-avatars.example.test/u/1",
		"https://avatars.example.test.evil.test/u/1",
		"https://user@avatars.example.test/u/1",
		"https://avatars.example.test:8443/u/1",
		"https://example.com/a.png",
		"/api/avatar?src=x",
		"",
	}
	for _, u := range ok {
		if !Allowed(u) {
			t.Errorf("Allowed(%q) = false, want true", u)
		}
	}
	for _, u := range bad {
		if Allowed(u) {
			t.Errorf("Allowed(%q) = true, want false", u)
		}
	}
}

func TestNoHostsByDefault(t *testing.T) {
	if Allowed("https://avatars.githubusercontent.com/u/1") {
		t.Error("core proxies a provider's avatars without a deployment asking")
	}
}

func TestCacheStaysWithinItsByteBound(t *testing.T) {
	t.Cleanup(func() {
		mu.Lock()
		cache, cacheBytes = map[string]*list.Element{}, 0
		order.Init()
		mu.Unlock()
	})
	body := make([]byte, maxBytes)
	n := 3 * maxCacheBytes / maxBytes
	for i := 0; i < n; i++ {
		store(fmt.Sprintf("https://avatars.example.test/u/1?x=%d", i), entry{body: body, contentType: "image/png", fetched: time.Now()})
		if cacheBytes > maxCacheBytes {
			t.Fatalf("after %d entries the cache holds %d bytes, over %d", i+1, cacheBytes, maxCacheBytes)
		}
	}
	if len(cache) != order.Len() {
		t.Fatalf("index has %d entries, list %d", len(cache), order.Len())
	}
	// The newest is kept, the oldest went first.
	if _, ok := lookup(fmt.Sprintf("https://avatars.example.test/u/1?x=%d", n-1)); !ok {
		t.Error("the most recent entry was evicted")
	}
	if _, ok := lookup("https://avatars.example.test/u/1?x=0"); ok {
		t.Error("the oldest entry survived")
	}
}

func TestLookupRefreshesRecency(t *testing.T) {
	t.Cleanup(func() {
		mu.Lock()
		cache, cacheBytes = map[string]*list.Element{}, 0
		order.Init()
		mu.Unlock()
	})
	body := make([]byte, maxBytes)
	per := maxCacheBytes / maxBytes
	store("keep", entry{body: body, fetched: time.Now()})
	for i := 1; i < per; i++ {
		store(fmt.Sprintf("k%d", i), entry{body: body, fetched: time.Now()})
	}
	if _, ok := lookup("keep"); !ok {
		t.Fatal("entry missing before eviction")
	}
	store("one-more", entry{body: body, fetched: time.Now()})
	if _, ok := lookup("keep"); !ok {
		t.Error("a recently read entry was evicted before older ones")
	}
}
