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
	"github.com/Jumpst3r/amberglow/backend/workerauth"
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

	// A deployment that requires Landlock (parserexec.RequireLandlock, or
	// PARSER_SANDBOX=strict) does not start without it: every parse would be
	// refused, and queued work is better left in the queue for a worker that
	// can do it than failed one job at a time.
	if err := parserexec.CheckSandbox(); err != nil {
		slog.Error("PDF parser sandbox: Landlock is required but unavailable; not starting",
			"status", parserexec.SandboxStatus(), "error", err)
		os.Exit(1)
	}

	shutdown := bootstrap.InitInfra(bootstrap.Options{})
	defer shutdown()

	// This is the tier that runs poppler and qpdf over untrusted uploads. If
	// prlimit is missing the parsers still run with a scrubbed environment and
	// a timeout, but an allocation bomb becomes a container-wide OOM instead of
	// one failed job — worth a loud line rather than a silent downgrade.
	status := parserexec.SandboxStatus()
	switch {
	case status != "seccomp+landlock":
		slog.Error("PDF parser sandbox is degraded: without Landlock a compromised parser can read other parsers' /proc entries and any file this UID can; set PARSER_SANDBOX=strict to refuse to parse instead",
			"status", status)
	case parserexec.LandlockRequired():
		slog.Info("PDF parser sandbox active (required)", "status", status)
	default:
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

	// Small HTTP server. POST /wake is a no-op: on a platform that scales the
	// worker to zero, the request itself is what starts it (see workerwake),
	// and the polling loops above then claim queue rows on their own. The
	// same listener serves PDF inspections for the API tier, which does not
	// run a parser itself (see pdfinspect).
	workerauth.WarnIfUnset("ingestion-worker")
	wakeServer := newWakeServer()
	logging.Go("main.startWakeServer", func() {
		if err := wakeServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logging.Fatalf("wake server: %v", err)
		}
	})

	logging.Infof("ingestion-worker started")

	// Block until SIGINT/SIGTERM, then drain the ingestion pipelines: let the
	// PDF jobs in progress finish, and hand back the claims of any that do not
	// in time (see rag.StopWorker). An autoscaler may stop a worker mid-job,
	// and a claim left behind by the last worker would never be reclaimed.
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

// shutdownDrainTimeout is how long a stopping worker waits for its running
// PDF jobs. It must end before the platform's termination grace period does
// (SIGKILL follows), so set WORKER_SHUTDOWN_DRAIN_SECONDS to fit that period;
// the default assumes a 30 s grace period.
func shutdownDrainTimeout() time.Duration {
	if v, err := strconv.Atoi(os.Getenv("WORKER_SHUTDOWN_DRAIN_SECONDS")); err == nil && v >= 0 {
		return time.Duration(v) * time.Second
	}
	return 20 * time.Second
}

func newWakeServer() *http.Server {
	mux := http.NewServeMux()
	// The internal endpoints take the shared WORKER_INTERNAL_TOKEN when one
	// is set (see workerauth); the health check stays open for the platform's
	// probes.
	mux.Handle("/wake", workerauth.Require(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle(pdfinspect.Path, workerauth.Require(pdfinspect.Handler()))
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
