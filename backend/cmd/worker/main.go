package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Jumpst3r/amberglow/backend/bootstrap"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/parserexec"
	"github.com/Jumpst3r/amberglow/backend/pdfinspect"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/refimport"
	"github.com/Jumpst3r/amberglow/backend/rerank"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"github.com/Jumpst3r/amberglow/backend/user"
	"github.com/Jumpst3r/amberglow/backend/zotero"
)

func main() {
	logging.Init("ingestion-worker")
	bootstrap.MustHaveEnv(bootstrap.CommonRequired...)

	// Before anything stages a file: from here on every temp file this
	// process makes lands in the unlistable staging root.
	if err := staging.Init(); err != nil {
		slog.Error("staging area not private; staged uploads stay in the shared temp directory", "error", err)
	}

	// Before anything else holds a secret in memory worth protecting: a parser
	// child runs as this UID and could otherwise read this process's
	// environment and heap through /proc.
	if err := parserexec.HardenProcess(); err != nil {
		slog.Error("could not mark the process non-dumpable; a parser child could read this process's environment", "error", err)
	}

	shutdown := bootstrap.InitInfra(bootstrap.Options{})
	defer shutdown()

	// This is the tier that runs poppler and qpdf over untrusted uploads. If
	// prlimit is missing the parsers still run with a scrubbed environment and
	// a timeout, but an allocation bomb becomes a container-wide OOM instead of
	// one failed job — worth a loud line rather than a silent downgrade.
	if status := parserexec.SandboxStatus(); status != "seccomp+landlock" {
		slog.Warn("PDF parser sandbox is degraded", "status", status)
	} else {
		slog.Info("PDF parser sandbox active", "status", status)
	}
	if !parserexec.LimitsEnforced() {
		slog.Warn("prlimit(1) not found: PDF parser resource limits are NOT enforced")
	}

	// Fail the in-process jobs a previous run left behind. PDF jobs are not
	// among them: the work queue owns their recovery (see RecoverInterrupted).
	jobs.R.RecoverInterrupted()

	// Summary + citation enrichment use the LLM client and (optionally) the
	// reranker; both must be initialized before StartWorker spawns goroutines.
	llm.Init()
	rerank.Init()

	// Wire PDF job completion callback so citation refresh is triggered after
	// a paper finishes processing. Runs in the worker goroutine.
	rag.OnPDFJobCompleted = func(userID string) {
		if !rag.HasActivePDFJobsForUser(userID) {
			user.StartCitationCountRefresh(userID) //nolint:errcheck — best-effort
			// A finished import is the most likely moment for a collection to
			// cross the ranking thresholds, and the least welcome moment to
			// make the user wait a sweep interval to find out.
			user.EnqueueDiscoveryRankingForUser(userID)
		}
	}

	rag.StartWorker()
	rag.StartCleanupWorker()
	rag.StartPayloadSyncWorker()
	// Purges trashed documents once their retention window closes, handing the
	// chunks and the blob to the cleanup worker above.
	rag.StartTrashReaper()
	zotero.StartWorker()
	refimport.StartWorker()

	// Discovery rankings are queued by the API tier's scheduler and drained
	// here, where a model call costs nobody's page load.
	user.StartDiscoveryRankingWorker()

	// Tiny HTTP server so the API tier can wake this replica out of
	// scale-to-zero with a POST /wake. The handler itself is a no-op —
	// just receiving the request causes ACA to provision a replica;
	// the polling loops above then claim queue rows on their own.
	//
	// The same listener serves PDF inspections for the API tier, which no
	// longer runs a parser itself (see pdfinspect).
	wakeServer := newWakeServer()
	logging.Go("main.startWakeServer", func() {
		if err := wakeServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logging.Fatalf("wake server: %v", err)
		}
	})

	logging.Infof("ingestion-worker started")

	// Block until SIGINT/SIGTERM, then drain the ingestion pipelines: let the
	// PDF jobs in progress finish, and hand back the claims of any that do not
	// in time (see rag.StopWorker). The autoscaler removes replicas while they
	// are working, and a claim left behind by the last one is never reclaimed.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	drain := shutdownDrainTimeout()
	logging.Infof("ingestion-worker shutting down (draining up to %s)", drain)
	// Let in-flight inspections answer while the pipelines drain.
	httpDone := make(chan struct{})
	go func() {
		defer close(httpDone)
		ctx, cancel := context.WithTimeout(context.Background(), drain)
		defer cancel()
		_ = wakeServer.Shutdown(ctx)
	}()
	rag.StopWorker(drain)
	<-httpDone
}

// shutdownDrainTimeout is how long a stopping replica waits for its running
// PDF jobs. It must end before the platform's termination grace period does
// (SIGKILL follows), so it is set from WORKER_SHUTDOWN_DRAIN_SECONDS next to
// that period; the default fits ACA's default 30s grace period.
func shutdownDrainTimeout() time.Duration {
	if v, err := strconv.Atoi(os.Getenv("WORKER_SHUTDOWN_DRAIN_SECONDS")); err == nil && v >= 0 {
		return time.Duration(v) * time.Second
	}
	return 20 * time.Second
}

func newWakeServer() *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/wake", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle(pdfinspect.Path, pdfinspect.Handler())
	return &http.Server{
		Addr:              ":8080",
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		// Room for a 200 MB upload over the internal network, then the parse.
		ReadTimeout:  3 * time.Minute,
		WriteTimeout: 5 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}
}
