package oafetch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/Jumpst3r/amberglow/backend/fairshare"
)

// Every PDF this server downloads goes through Get, which paces requests per
// host and backs off when a host says it is overloaded. One-click imports,
// URL imports and the batch importers (Zotero, .bib/.ris) all share the same
// limiters, so a large batch import cannot exceed a host's guidance and a
// click made during one simply waits its turn.
//
// The limiters live in this process. With several backend instances each
// paces itself, so the combined rate is the per-host rate times the instance
// count.
//
// A host's budget is shared between accounts, not handed out first come,
// first served: the requests waiting for a host take turns by account (see
// ForRequester), so one account's thousand-entry .bib takes every other turn
// at most while someone else is waiting, instead of the whole budget for
// hours. The host's own rate is unchanged: the turns only decide who goes
// next.

// hostRates is how often each host may be asked for a PDF. arXiv asks
// automated clients for no more than one request every three seconds;
// bioRxiv and medRxiv publish no figure, so they get one a second.
var hostRates = map[string]rate.Limit{
	"arxiv.org":   rate.Every(3 * time.Second),
	"biorxiv.org": rate.Every(time.Second),
	"medrxiv.org": rate.Every(time.Second),
}

// defaultRate paces a host with no entry in hostRates. Swappable in tests.
var defaultRate = rate.Every(time.Second)

const (
	// maxRetries is how many times a 429 or 503 is retried.
	maxRetries = 2
	// maxRetryWait is the longest Retry-After we are willing to sit out; a
	// host asking for longer is treated as unavailable for now.
	maxRetryWait = 60 * time.Second
)

// baseBackoff is the first wait when a host sends no Retry-After; it doubles
// on each retry. Swappable in tests.
var baseBackoff = 5 * time.Second

// ErrBusy means the host could not be asked in time: either the queue for it
// is longer than the request's deadline allows, or it asked us to back off
// for longer than we will wait.
var ErrBusy = errors.New("the open-access host is busy; try again shortly")

var (
	limitersMu sync.Mutex
	limiters   = map[string]*rate.Limiter{}
	// turns admits one waiter per host to its limiter at a time, chosen by
	// account in turn.
	turns = map[string]*fairshare.Gate{}
)

type requesterKey struct{}

// ForRequester returns ctx carrying the account a download is made for. Get
// shares each host's budget between the accounts waiting for it; requests
// without one share a single turn.
func ForRequester(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, requesterKey{}, userID)
}

func requester(ctx context.Context) string {
	s, _ := ctx.Value(requesterKey{}).(string)
	return s
}

// hostKey folds a host's aliases together so they share one limiter:
// www.arxiv.org and export.arxiv.org are the same service as arxiv.org.
func hostKey(host string) string {
	h := strings.ToLower(host)
	for base := range hostRates {
		if h == base || strings.HasSuffix(h, "."+base) {
			return base
		}
	}
	return h
}

func turnFor(host string) *fairshare.Gate {
	key := hostKey(host)
	limitersMu.Lock()
	defer limitersMu.Unlock()
	g, ok := turns[key]
	if !ok {
		g = fairshare.NewGate(1)
		turns[key] = g
	}
	return g
}

// waitTurn waits until this request may go to host: first for its account's
// turn among the requests waiting for the host, then for the host's rate.
// Like rate.Limiter.Wait, it fails at once when the requests ahead of it
// would outlast ctx's deadline.
func waitTurn(ctx context.Context, host string) error {
	lim, turn := limiterFor(host), turnFor(host)
	if dl, ok := ctx.Deadline(); ok && lim.Limit() != rate.Inf {
		if ahead := turn.Waiting(); ahead > 0 {
			perTurn := time.Duration(float64(time.Second) / float64(lim.Limit()))
			if time.Until(dl) < time.Duration(ahead)*perTurn {
				return ErrBusy
			}
		}
	}
	release, err := turn.Acquire(ctx, requester(ctx))
	if err != nil {
		return err
	}
	defer release()
	return lim.Wait(ctx)
}

func limiterFor(host string) *rate.Limiter {
	key := hostKey(host)
	limitersMu.Lock()
	defer limitersMu.Unlock()
	l, ok := limiters[key]
	if !ok {
		r, known := hostRates[key]
		if !known {
			r = defaultRate
		}
		l = rate.NewLimiter(r, 1)
		limiters[key] = l
	}
	return l
}

// Get downloads rawURL with client, waiting for the host's turn first (see
// ForRequester for how turns are shared) and
// retrying a 429 or 503 after the wait the host asked for (or an exponential
// backoff when it named none). header is copied onto each attempt and may be
// nil. The caller closes the returned body. A response other than 429/503 is
// returned as is, whatever its status; so is the last 429/503 once retries
// run out.
func Get(ctx context.Context, client *http.Client, rawURL string, header http.Header) (*http.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		if err := waitTurn(ctx, u.Hostname()); err != nil {
			if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, ctx.Err()
			}
			return nil, ErrBusy
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		for k, v := range header {
			req.Header[k] = v
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if (resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable) || attempt == maxRetries {
			return resp, nil
		}
		wait := retryWait(resp.Header.Get("Retry-After"), attempt)
		resp.Body.Close()
		if wait > maxRetryWait {
			return nil, fmt.Errorf("%w (%s asked us to wait %s)", ErrBusy, u.Hostname(), wait.Round(time.Second))
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ErrBusy
		case <-t.C:
		}
	}
}

// retryWait reads a Retry-After header, in seconds or as an HTTP date, and
// falls back to baseBackoff doubled per attempt when there is none.
func retryWait(h string, attempt int) time.Duration {
	h = strings.TrimSpace(h)
	if h != "" {
		if s, err := strconv.Atoi(h); err == nil && s >= 0 {
			return time.Duration(s) * time.Second
		}
		if t, err := http.ParseTime(h); err == nil {
			if d := time.Until(t); d > 0 {
				return d
			}
			return 0
		}
	}
	return baseBackoff << attempt
}
