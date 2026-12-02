// Package avatarproxy serves profile pictures from the app's own origin.
//
// Avatars come from the sign-in provider: a GitHub or Google image URL. Shown
// as-is, every viewer's browser fetches the picture from GitHub or Google,
// which tells them the viewer's IP address, including visitors to a public
// share page who never signed in. Fetched here instead, only the server ever
// talks to those hosts, and the Privacy Policy can say so.
//
// The proxy is deliberately narrow: https only, the two avatar hosts only,
// images only, size-capped, and cached so repeat views cost nothing upstream.
package avatarproxy

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/netegress"

	"github.com/gin-gonic/gin"
)

// Hosts are the avatar hosts the proxy will fetch from. netegress allows them
// too.
var Hosts = []string{
	"avatars.githubusercontent.com",
	"lh3.googleusercontent.com",
}

const (
	maxBytes   = 512 << 10
	cacheTTL   = 24 * time.Hour
	maxEntries = 1000
)

var allowedTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
}

type entry struct {
	body        []byte
	contentType string
	fetched     time.Time
}

var (
	mu     sync.Mutex
	cache  = map[string]entry{}
	client = netegress.Client(10 * time.Second)
)

// Allowed reports whether raw is an avatar URL the proxy serves.
func Allowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	for _, h := range Hosts {
		if u.Hostname() == h {
			return true
		}
	}
	return false
}

// Handler serves GET /api/avatar?src=<avatar URL>.
func Handler(c *gin.Context) {
	src := c.Query("src")
	if !Allowed(src) {
		c.Status(http.StatusNotFound)
		return
	}
	e, ok := lookup(src)
	if !ok {
		var err error
		e, err = fetch(c, src)
		if err != nil {
			c.Status(http.StatusBadGateway)
			return
		}
		store(src, e)
	}
	c.Header("Cache-Control", "public, max-age=86400")
	c.Data(http.StatusOK, e.contentType, e.body)
}

func lookup(src string) (entry, bool) {
	mu.Lock()
	defer mu.Unlock()
	e, ok := cache[src]
	if ok && time.Since(e.fetched) > cacheTTL {
		delete(cache, src)
		return entry{}, false
	}
	return e, ok
}

func store(src string, e entry) {
	mu.Lock()
	defer mu.Unlock()
	if len(cache) >= maxEntries {
		// Drop everything stale, and if that frees nothing, start over: a
		// cache this size refills from a handful of requests.
		for k, v := range cache {
			if time.Since(v.fetched) > cacheTTL {
				delete(cache, k)
			}
		}
		if len(cache) >= maxEntries {
			cache = map[string]entry{}
		}
	}
	cache[src] = e
}

type errUpstream string

func (e errUpstream) Error() string { return string(e) }

func fetch(c *gin.Context, src string) (entry, error) {
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, src, nil)
	if err != nil {
		return entry{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return entry{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return entry{}, errUpstream("avatar: upstream " + resp.Status)
	}
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]))
	if !allowedTypes[ct] {
		return entry{}, errUpstream("avatar: not an image: " + ct)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return entry{}, err
	}
	if len(body) > maxBytes {
		return entry{}, errUpstream("avatar: too large")
	}
	return entry{body: body, contentType: ct, fetched: time.Now()}, nil
}
