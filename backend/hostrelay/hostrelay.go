// Package hostrelay lets the containers reach a model server that listens
// only on the host's loopback, as Ollama does by default on Linux, without
// any change to that server's configuration.
//
// The containers reach the host as host.docker.internal, which Docker maps to
// the bridge's address on the host (host-gateway). A server on 127.0.0.1 does
// not listen there. The relay runs in the host's network namespace
// (network_mode: host in docker-compose.yml), listens on that one address,
// and forwards each connection to 127.0.0.1 on the same port. Nothing listens
// on any other interface, so the server stays off the networks the host
// joins.
//
// It stands aside on its own: a port is relayed only while something answers
// on 127.0.0.1 and the bridge address is free. Under Docker Desktop, which
// already forwards host.docker.internal to the host, nothing answers on the
// VM's loopback, and a server already listening on the bridge (or on every
// interface) holds the address.
//
// Under rootless Docker it cannot help: the bridge lives in rootlesskit's own
// network namespace, so the bridge address is not one of the host's and the
// containers' traffic to it never reaches the host. It says so (see
// listenFailure), and README.md ("Rootless Docker") gives the fix.
package hostrelay

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// HostName is the name the containers reach the host by.
const HostName = "host.docker.internal"

// modelURLEnv names the settings that may point at a model server on the
// host.
var modelURLEnv = []string{"OPENAI_BASE_URL", "EMBEDDING_BASE_URL", "RERANK_URL"}

// PortsFromEnv returns the ports of the model URLs that name HostName, each
// once, in order.
func PortsFromEnv() []string {
	seen := map[string]bool{}
	var ports []string
	for _, key := range modelURLEnv {
		raw := strings.TrimSpace(os.Getenv(key))
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(u.Hostname(), HostName) {
			continue
		}
		port := u.Port()
		if port == "" {
			port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
		}
		if port != "" && !seen[port] {
			seen[port] = true
			ports = append(ports, port)
		}
	}
	sort.Strings(ports)
	return ports
}

// Relay forwards connections on Listen to Target while it runs.
type Relay struct {
	Listen string // bridge address:port
	Target string // 127.0.0.1:port
}

// Run relays each port from the host's bridge address (what HostName resolves
// to) to 127.0.0.1, checking every interval whether to start, until ctx is
// done. It returns at once when there is nothing to relay.
func Run(ctx context.Context, ports []string, interval time.Duration) error {
	if len(ports) == 0 {
		slog.Info("no model URL names " + HostName + "; nothing to relay")
		<-ctx.Done()
		return nil
	}
	addrs, err := net.DefaultResolver.LookupHost(ctx, HostName)
	if err != nil || len(addrs) == 0 {
		return errors.New("cannot resolve " + HostName + ": map it to host-gateway (extra_hosts)")
	}
	var wg sync.WaitGroup
	for _, port := range ports {
		r := Relay{Listen: net.JoinHostPort(addrs[0], port), Target: net.JoinHostPort("127.0.0.1", port)}
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.Run(ctx, interval)
		}()
	}
	wg.Wait()
	return nil
}

// Run checks every interval whether to relay, and relays while it can.
func (r Relay) Run(ctx context.Context, interval time.Duration) {
	var lastReason string
	note := func(level slog.Level, reason string) {
		if reason != lastReason {
			slog.Log(ctx, level, "not relaying", "listen", r.Listen, "target", r.Target, "reason", reason)
			lastReason = reason
		}
	}
	for {
		switch {
		case !answers(ctx, r.Target):
			note(slog.LevelInfo, "nothing listens on the host's loopback")
		default:
			ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", r.Listen)
			if err != nil {
				note(listenFailure(err))
				break
			}
			lastReason = ""
			slog.Info("relaying", "listen", r.Listen, "target", r.Target)
			r.serve(ctx, ln)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// listenFailure says why the relay could not listen, and how much it matters.
// A server answers on the host's loopback (checked first), so an address that
// is not the host's at all means rootless Docker: the model server is on this
// machine and the containers cannot reach it.
func listenFailure(err error) (slog.Level, string) {
	if errors.Is(err, syscall.EADDRNOTAVAIL) {
		return slog.LevelWarn, HostName + " is not an address of this host, so the containers can't " +
			"reach the model server on its 127.0.0.1. Docker probably runs rootless: allow it to " +
			"reach the host's loopback and map host-gateway to 10.0.2.2 (README.md, \"Rootless " +
			"Docker\"; scripts/install.sh offers to do it): " + err.Error()
	}
	return slog.LevelInfo, "the address is taken: " + err.Error()
}

// serve accepts and forwards connections until ctx is done or the listener
// fails.
func (r Relay) serve(ctx context.Context, ln net.Listener) {
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	defer ln.Close()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("relay stopped", "listen", r.Listen, "error", err)
			}
			return
		}
		go r.forward(ctx, conn)
	}
}

func (r Relay) forward(ctx context.Context, client net.Conn) {
	defer client.Close()
	upstream, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", r.Target)
	if err != nil {
		slog.Warn("relay: host server unreachable", "target", r.Target, "error", err)
		return
	}
	defer upstream.Close()
	done := make(chan struct{}, 2)
	go func() { io.Copy(upstream, client); closeWrite(upstream); done <- struct{}{} }()
	go func() { io.Copy(client, upstream); closeWrite(client); done <- struct{}{} }()
	<-done
	<-done
}

// closeWrite passes on the end of one direction and keeps the other open,
// as a client that has sent its whole request still waits for the answer.
func closeWrite(c net.Conn) {
	if tc, ok := c.(*net.TCPConn); ok {
		tc.CloseWrite()
		return
	}
	c.Close()
}

// answers reports whether something accepts connections on addr.
func answers(ctx context.Context, addr string) bool {
	c, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	c.Close()
	return true
}
