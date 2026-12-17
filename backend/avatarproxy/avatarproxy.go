// Package avatarproxy serves profile pictures from the app's own origin.
//
// Avatars come from the sign-in provider, as an image URL on its host.
// Shown as-is, every viewer's browser would fetch the picture from that host
// and reveal the viewer's IP address, including visitors to a public share
// page who never signed in. Proxied, only the server talks to those hosts.
//
// The proxy is deliberately narrow: https only, the listed avatar hosts only,
// images only, size-capped, and cached so repeat views cost nothing upstream.
package avatarproxy

import (
	"container/list"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/netegress"

	"github.com/gin-gonic/gin"
)

// Hosts are the avatar hosts the proxy will fetch from; none unless a
// deployment sets them (from an init function), along with the frontend's
// HostedApp.avatarHosts. netegress must allow them too.
var Hosts []string

const (
	maxBytes = 512 << 10
	cacheTTL = 24 * time.Hour
	// maxCacheBytes bounds the cache's memory, whatever URLs are asked for:
	// the API runs in a small container, and the cache key is part of the
	// request. Least recently used entries go first.
	maxCacheBytes = 32 << 20
)

var allowedTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
}

type entry struct {
	src         string
	body        []byte
	contentType string
	fetched     time.Time
}

var (
	mu         sync.Mutex
	cache      = map[string]*list.Element{}
	order      = list.New() // front: most recently used
	cacheBytes int
	client     = netegress.Client(10 * time.Second)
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
	el, ok := cache[src]
	if !ok {
		return entry{}, false
	}
	e := el.Value.(entry)
	if time.Since(e.fetched) > cacheTTL {
		removeLocked(el)
		return entry{}, false
	}
	order.MoveToFront(el)
	return e, true
}

func store(src string, e entry) {
	mu.Lock()
	defer mu.Unlock()
	if el, ok := cache[src]; ok {
		removeLocked(el)
	}
	e.src = src
	cache[src] = order.PushFront(e)
	cacheBytes += len(e.body)
	for cacheBytes > maxCacheBytes && order.Len() > 1 {
		removeLocked(order.Back())
	}
}

func removeLocked(el *list.Element) {
	e := order.Remove(el).(entry)
	delete(cache, e.src)
	cacheBytes -= len(e.body)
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
