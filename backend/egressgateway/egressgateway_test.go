package egressgateway

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/netegress"
)

func TestRoutesFromEnvDefaults(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("EMBEDDING_BASE_URL", "")
	t.Setenv("RERANK_URL", "")
	routes, err := RoutesFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"/chat":      "https://api.openai.com/v1",
		"/embedding": "https://api.openai.com/v1",
	}
	assertRoutes(t, routes, want)
}

func TestRoutesFromEnvAll(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "http://host.docker.internal:11434/v1/")
	t.Setenv("EMBEDDING_BASE_URL", "http://embed.local:8000/v1")
	t.Setenv("RERANK_URL", "https://api.cohere.com/v2/rerank")
	routes, err := RoutesFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	assertRoutes(t, routes, map[string]string{
		"/chat":      "http://host.docker.internal:11434/v1",
		"/embedding": "http://embed.local:8000/v1",
		"/rerank":    "https://api.cohere.com",
	})
}

func TestRoutesFromEnvRejectsBadURL(t *testing.T) {
	for _, bad := range []string{"host.docker.internal:11434/v1", "ftp://x/v1", "http:///v1", "http://x/v1?a=b"} {
		t.Setenv("OPENAI_BASE_URL", bad)
		if _, err := RoutesFromEnv(); err == nil {
			t.Errorf("OPENAI_BASE_URL=%q: want an error", bad)
		}
	}
}

func assertRoutes(t *testing.T, routes []Route, want map[string]string) {
	t.Helper()
	if len(routes) != len(want) {
		t.Fatalf("got %d routes, want %d: %+v", len(routes), len(want), routes)
	}
	for _, r := range routes {
		if got := r.Target.String(); got != want[r.Prefix] {
			t.Errorf("%s -> %q, want %q", r.Prefix, got, want[r.Prefix])
		}
	}
}

func TestHandlerForwards(t *testing.T) {
	type seen struct{ path, query, host, auth, xff, body string }
	var got seen
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = seen{r.URL.Path, r.URL.RawQuery, r.Host, r.Header.Get("Authorization"), r.Header.Get("X-Forwarded-For"), string(b)}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	target, _ := url.Parse(upstream.URL + "/v1")
	gw := httptest.NewServer(Handler([]Route{{Prefix: "/embedding", Target: target}}, nil))
	defer gw.Close()

	req, _ := http.NewRequest("POST", gw.URL+"/embedding/embeddings?x=1", strings.NewReader(`{"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer k")
	req.Header.Set("X-Forwarded-For", "10.0.0.9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode != 200 || string(body) != `{"ok":true}` {
		t.Fatalf("response %d %q", resp.StatusCode, body)
	}
	want := seen{"/v1/embeddings", "x=1", target.Host, "Bearer k", "", `{"input":"hi"}`}
	if got != want {
		t.Errorf("upstream saw %+v, want %+v", got, want)
	}
}

func TestHandlerUnknownPathAndHealth(t *testing.T) {
	target, _ := url.Parse("http://127.0.0.1:1/v1")
	gw := httptest.NewServer(Handler([]Route{{Prefix: "/chat", Target: target}}, nil))
	defer gw.Close()

	for path, want := range map[string]int{
		"/healthz":               http.StatusNoContent,
		"/rerank/v2/rerank":      http.StatusNotFound,
		"/v1/chat/completions":   http.StatusNotFound,
		"/chat/chat/completions": http.StatusBadGateway, // nothing listens on :1
	} {
		resp, err := http.Get(gw.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("GET %s: %d, want %d", path, resp.StatusCode, want)
		}
	}
}

// The egress tests share one allowlist: netegress builds it once per process.
func TestMain(m *testing.M) {
	os.Setenv("EGRESS_ALLOWED_HOSTS", "allowed.test")
	os.Exit(m.Run())
}

// fakeDial stands in for netegress.DialContext: it applies the allowlist and
// sends allowed.test to addr, the loopback test server the real checks refuse.
func fakeDial(t *testing.T, addr string, err error) {
	t.Helper()
	prev := dial
	dial = func(ctx context.Context, network, target string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(target)
		if !netegress.Allowed(host) {
			return nil, &netegress.ErrBlocked{Host: host}
		}
		if err != nil {
			return nil, err
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	t.Cleanup(func() { dial = prev })
}

// TestWorkerLookupThroughGateway runs the whole path: a netegress client with
// EGRESS_PROXY set, as the worker's metadata clients are, through the
// gateway's CONNECT tunnel to an HTTPS server.
func TestWorkerLookupThroughGateway(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "record for "+r.URL.Path)
	}))
	defer upstream.Close()
	fakeDial(t, upstream.Listener.Addr().String(), nil)

	gw := httptest.NewServer(Handler(nil, nil))
	defer gw.Close()
	t.Setenv("EGRESS_PROXY", gw.URL)

	client := netegress.Client(5 * time.Second)
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // test cert

	resp, err := client.Get("https://allowed.test/works/10.1000/x")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "record for /works/10.1000/x" {
		t.Fatalf("got %d %q", resp.StatusCode, body)
	}

	// Refused by the worker's own check, before reaching the gateway.
	var blocked *netegress.ErrBlocked
	if _, err := client.Get("https://evil.example/"); !errors.As(err, &blocked) {
		t.Fatalf("off-allowlist host: err %v, want ErrBlocked", err)
	}
}

func TestEgressRefusals(t *testing.T) {
	fakeDial(t, "127.0.0.1:1", nil)
	gw := httptest.NewServer(Handler(nil, nil))
	defer gw.Close()
	gwURL, _ := url.Parse(gw.URL)

	// A client that skips the worker-side check, as a compromised worker
	// might: the gateway must refuse on its own.
	raw := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(gwURL)}}

	for _, target := range []string{"https://evil.example/", "http://evil.example/"} {
		resp, err := raw.Get(target)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s: %d, want 403", target, resp.StatusCode)
			}
		} else if !strings.Contains(err.Error(), "Forbidden") {
			t.Errorf("%s: %v, want 403", target, err)
		}
	}
}

func TestEgressDialFailures(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{&netegress.ErrDisallowedAddress{Host: "allowed.test", Addr: "10.0.0.1"}, http.StatusForbidden},
		{errors.New("connection refused"), http.StatusBadGateway},
	} {
		fakeDial(t, "", tc.err)
		gw := httptest.NewServer(Handler(nil, nil))
		req, _ := http.NewRequest(http.MethodConnect, gw.URL, nil)
		req.Host = "allowed.test:443"
		resp, err := http.DefaultClient.Do(req)
		gw.Close()
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("dial error %v: %d, want %d", tc.err, resp.StatusCode, tc.want)
		}
	}
}

func TestEgressPlainHTTP(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.Host+r.URL.Path)
	}))
	defer upstream.Close()
	fakeDial(t, upstream.Listener.Addr().String(), nil)
	gw := httptest.NewServer(Handler(nil, nil))
	defer gw.Close()
	gwURL, _ := url.Parse(gw.URL)

	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(gwURL)}}
	resp, err := c.Get("http://allowed.test/abs/2101.00001")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "allowed.test/abs/2101.00001" {
		t.Fatalf("got %d %q", resp.StatusCode, body)
	}
}
