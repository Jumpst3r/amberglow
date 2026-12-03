// Package egressgateway is the ingestion worker's only way out of its network.
//
// The ingestion worker parses untrusted PDFs, so docker-compose.yml keeps it
// on an internal network with no route out. Its outbound requests go through
// this gateway, which sits on that network and on one with a route out. It
// takes two kinds of request.
//
// Model calls, by path, each forwarded to one configured upstream:
//
//	/chat/...       OPENAI_BASE_URL (default https://api.openai.com/v1)
//	/embedding/...  EMBEDDING_BASE_URL (default OPENAI_BASE_URL)
//	/rerank/...     RERANK_URL, when set
//
// These are the variables, with the defaults, that package aiprovider reads;
// the worker is pointed at the paths instead. A model server may be private
// (Ollama on the host), so these are not held to the egress allowlist.
//
// Proxy requests (CONNECT, or an absolute URL), from the worker's metadata
// and open-access lookups, which set EGRESS_PROXY to this gateway. Each is
// dialed through netegress.DialContext: the same allowlist and address checks
// the worker would apply, built from this process's EGRESS_ALLOWED_HOSTS and
// endpoint variables. HTTPS stays end to end: a CONNECT is a byte tunnel.
//
// Requests pass through as they are, credentials included: the gateway holds
// no keys. Hosts are resolved per connection through the system resolver, so
// a host from /etc/hosts (host.docker.internal) works and a public API whose
// addresses change is followed.
package egressgateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/Jumpst3r/amberglow/backend/netegress"
)

// dial opens proxied connections: the egress checks, then the connection.
// Tests replace it, since the checks refuse the loopback test servers.
var dial = netegress.DialContext

// Route forwards requests under Prefix to Target.
type Route struct {
	// Prefix is the path the worker calls, without a trailing slash
	// ("/chat").
	Prefix string
	// Target is the upstream base URL (".../v1").
	Target *url.URL
}

// RoutesFromEnv reads the model upstreams from the environment (see the
// package comment).
func RoutesFromEnv() ([]Route, error) {
	base := strings.TrimRight(envOr("OPENAI_BASE_URL", "https://api.openai.com/v1"), "/")
	ups := []struct{ prefix, env, raw string }{
		{"/chat", "OPENAI_BASE_URL", base},
		{"/embedding", "EMBEDDING_BASE_URL", strings.TrimRight(envOr("EMBEDDING_BASE_URL", base), "/")},
	}
	if u := strings.TrimSpace(os.Getenv("RERANK_URL")); u != "" {
		// As aiprovider does: the rerank client appends /v2/rerank itself.
		ups = append(ups, struct{ prefix, env, raw string }{"/rerank", "RERANK_URL",
			strings.TrimRight(strings.TrimSuffix(strings.TrimRight(u, "/"), "/v2/rerank"), "/")})
	}
	routes := make([]Route, 0, len(ups))
	for _, u := range ups {
		target, err := parseUpstream(u.raw)
		if err != nil {
			return nil, fmt.Errorf("%s=%q: %w", u.env, u.raw, err)
		}
		routes = append(routes, Route{Prefix: u.prefix, Target: target})
	}
	return routes, nil
}

func parseUpstream(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("want an http:// or https:// URL")
	}
	if u.Host == "" {
		return nil, errors.New("no host")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("want a base URL without query or fragment")
	}
	return u, nil
}

// Handler serves the model routes through modelTransport (a clone of
// http.DefaultTransport when nil, so HTTPS_PROXY is honoured), proxy requests
// through netegress, and /healthz. Anything else is 404.
func Handler(routes []Route, modelTransport http.RoundTripper) http.Handler {
	if modelTransport == nil {
		modelTransport = http.DefaultTransport.(*http.Transport).Clone()
	}
	mux := http.NewServeMux()
	for _, r := range routes {
		mux.Handle(r.Prefix+"/", modelProxy(r, modelTransport))
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	egress := egressProxy()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect || r.URL.IsAbs() {
			egress.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func modelProxy(r Route, transport http.RoundTripper) http.Handler {
	upstream := r.Target.Redacted()
	return &httputil.ReverseProxy{
		// Rewrite (not Director) drops the client's X-Forwarded-* headers and
		// adds none, so upstreams see nothing of the internal network.
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, r.Prefix)
			pr.Out.URL.RawPath = ""
			pr.SetURL(r.Target) // also sends the upstream's Host
		},
		Transport: transport,
		// Streamed chat completions reach the worker as they arrive.
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			slog.Warn("model upstream unreachable", "route", r.Prefix, "upstream", upstream, "error", err)
			w.WriteHeader(http.StatusBadGateway)
		},
	}
}

// egressProxy handles CONNECT tunnels and plain-HTTP proxy requests, dialing
// each through netegress.DialContext.
func egressProxy() http.Handler {
	plain := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			u := *pr.In.URL
			pr.Out.URL = &u
			pr.Out.Host = ""
		},
		// No Proxy: this is the way out. No redirects are followed here; the
		// worker's client follows them, each through the proxy again.
		Transport: &http.Transport{
			DialContext:         func(ctx context.Context, n, a string) (net.Conn, error) { return dial(ctx, n, a) },
			TLSHandshakeTimeout: http.DefaultTransport.(*http.Transport).TLSHandshakeTimeout,
			IdleConnTimeout:     http.DefaultTransport.(*http.Transport).IdleConnTimeout,
			MaxIdleConns:        http.DefaultTransport.(*http.Transport).MaxIdleConns,
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			w.WriteHeader(dialStatus(r.URL.Host, err))
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			tunnel(w, r)
			return
		}
		if r.URL.Scheme != "http" {
			http.Error(w, "proxy takes CONNECT or http:// requests", http.StatusBadRequest)
			return
		}
		if !netegress.Allowed(r.URL.Host) {
			blocked(w, r.URL.Host)
			return
		}
		plain.ServeHTTP(w, r)
	})
}

// tunnel serves a CONNECT: it dials the target and then copies bytes both
// ways until either side closes.
func tunnel(w http.ResponseWriter, r *http.Request) {
	target := r.Host
	if _, _, err := net.SplitHostPort(target); err != nil {
		http.Error(w, "CONNECT wants host:port", http.StatusBadRequest)
		return
	}
	if !netegress.Allowed(target) {
		blocked(w, target)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "cannot tunnel", http.StatusInternalServerError)
		return
	}
	upstream, err := dial(r.Context(), "tcp", target)
	if err != nil {
		w.WriteHeader(dialStatus(target, err))
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		upstream.Close()
		return
	}
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n")); err != nil {
		client.Close()
		upstream.Close()
		return
	}
	var once sync.Once
	closeBoth := func() { client.Close(); upstream.Close() }
	// From buf, not client: it may already hold bytes sent after the CONNECT.
	go func() { io.Copy(upstream, buf.Reader); once.Do(closeBoth) }()
	io.Copy(client, upstream)
	once.Do(closeBoth)
}

func blocked(w http.ResponseWriter, host string) {
	slog.Warn("egress refused", "host", host, "reason", "not on the allowlist")
	http.Error(w, "host not on the egress allowlist", http.StatusForbidden)
}

// dialStatus is 403 for a host the egress checks refuse (off the allowlist,
// or resolving to a private address), 502 for one that could not be reached.
func dialStatus(host string, err error) int {
	var b *netegress.ErrBlocked
	var d *netegress.ErrDisallowedAddress
	if errors.As(err, &b) || errors.As(err, &d) {
		slog.Warn("egress refused", "host", host, "error", err)
		return http.StatusForbidden
	}
	slog.Warn("egress upstream unreachable", "host", host, "error", err)
	return http.StatusBadGateway
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}
