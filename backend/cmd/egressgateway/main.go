// Command egressgateway is the ingestion worker's way out of its network:
// its model calls and its metadata lookups (see package egressgateway and
// docker-compose.yml). Run as "app host-relay", it is the host relay instead
// (package hostrelay).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Jumpst3r/amberglow/backend/egressgateway"
	"github.com/Jumpst3r/amberglow/backend/hostrelay"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

func main() {
	// The same image serves as the host relay (docker-compose.yml).
	if len(os.Args) > 1 && os.Args[1] == "host-relay" {
		hostRelay()
		return
	}
	logging.Init("egress-gateway")

	routes, err := egressgateway.RoutesFromEnv()
	if err != nil {
		logging.Fatalf("model gateway: %v", err)
	}
	for _, r := range routes {
		slog.Info("forwarding", "route", r.Prefix, "upstream", r.Target.Redacted())
	}
	slog.Info("proxying allowlisted hosts", "extra", os.Getenv("EGRESS_ALLOWED_HOSTS"))

	srv := &http.Server{
		Addr:              ":8080",
		Handler:           egressgateway.Handler(routes, nil),
		ReadHeaderTimeout: 10 * time.Second,
		// No read, write or idle-response timeouts: a local model can take
		// minutes over a long completion, and the worker sets its own.
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("model gateway stopped", "error", err)
		os.Exit(1)
	}
}

// hostRelay runs package hostrelay: it lets the containers reach a model
// server listening only on the host's loopback.
func hostRelay() {
	logging.Init("host-relay")
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := hostrelay.Run(ctx, hostrelay.PortsFromEnv(), 15*time.Second); err != nil {
		logging.Fatalf("host relay: %v", err)
	}
}
