package pdfinspect

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/Jumpst3r/amberglow/backend/fairshare"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/staging"
)

// defaultConcurrency is how many inspections one worker process parses at
// once. Each is a sub-second pdfinfo + pdftotext over a few pages, and the
// worker's ingestion pipelines need the CPU too.
const defaultConcurrency = 2

// maxSlotWait bounds how long a request waits for a slot before the worker
// answers 503. The caller (an upload dialog, an import) is told to try again
// rather than held for minutes behind a backlog.
var maxSlotWait = 90 * time.Second

// Handler serves POST Path on the worker: the request body is the PDF, the
// pages query parameter how many pages of text to return. Mount it only on the
// worker's internal listener.
//
// The slots are shared between accounts (the AccountHeader the API sends):
// a freed slot goes to the waiting account with the fewest inspections
// running, so one account's burst of uploads waits behind itself, not in
// front of everyone else. Requests without the header share one turn.
func Handler() http.Handler {
	n := defaultConcurrency
	if v, err := strconv.Atoi(os.Getenv("PDF_INSPECT_CONCURRENCY")); err == nil && v > 0 {
		n = v
	}
	return &handler{gate: fairshare.NewGate(n)}
}

type handler struct {
	gate *fairshare.Gate
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	pages := 1
	if v := r.URL.Query().Get("pages"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxPages {
			http.Error(w, "pages must be between 1 and "+strconv.Itoa(MaxPages), http.StatusBadRequest)
			return
		}
		pages = n
	}
	if r.ContentLength > MaxPDFBytes {
		http.Error(w, "PDF too large", http.StatusRequestEntityTooLarge)
		return
	}

	// Wait for a slot before staging: a queue of callers should not each hold
	// a 200 MB file on this worker's disk while they wait.
	waitCtx, cancelWait := context.WithTimeout(r.Context(), maxSlotWait)
	release, err := h.gate.Acquire(waitCtx, r.Header.Get(AccountHeader))
	cancelWait()
	if err != nil {
		if r.Context().Err() == nil {
			w.Header().Set("Retry-After", "10")
			http.Error(w, "PDF inspection is busy; try again shortly", http.StatusServiceUnavailable)
		}
		return
	}
	defer release()

	tmp, err := staging.CreateTemp("techno-rag-inspect-*.pdf")
	if err != nil {
		logging.Errorf("[pdfinspect] create temp file: %v", err)
		http.Error(w, "could not stage PDF", http.StatusInternalServerError)
		return
	}
	defer os.Remove(tmp.Name())
	body := http.MaxBytesReader(w, r.Body, MaxPDFBytes)
	if _, err := io.Copy(tmp, body); err != nil {
		tmp.Close()
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "PDF too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "could not read PDF", http.StatusBadRequest)
		return
	}
	if err := tmp.Close(); err != nil {
		logging.Errorf("[pdfinspect] write temp file: %v", err)
		http.Error(w, "could not stage PDF", http.StatusInternalServerError)
		return
	}

	res := inspectFile(r.Context(), tmp.Name(), pages, r.URL.Query().Get("last") == "1")
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(res); err != nil {
		logging.Warnf("[pdfinspect] write response: %v", err)
	}
}
