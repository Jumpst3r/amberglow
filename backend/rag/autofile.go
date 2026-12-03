package rag

import (
	"context"
	"net/url"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/autofile"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// autofileTimeout bounds the worker's classifier call. It runs alongside
// embedding, so in practice it adds nothing to an import; the bound is for
// a model that hangs.
const autofileTimeout = 10 * time.Second

// autoOutcome is the worker's auto-filing decision for one job.
type autoOutcome struct {
	suggestion autofile.Suggestion
	action     autofile.Action
	// file is true when the paper is to be filed into suggestion.
	file bool
}

type pendingAutofile struct {
	done chan autoOutcome
}

// wait returns the outcome, or the zero outcome when auto-filing was not
// requested.
func (p *pendingAutofile) wait() autoOutcome {
	if p == nil {
		return autoOutcome{}
	}
	return <-p.done
}

// startAutofile starts the classifier for a job that asked for an automatic
// destination. It returns nil when the job did not ask, already names a
// collection, is not a fresh insert, or the account has auto-filing off.
func startAutofile(ctx context.Context, job *jobs.Job, docItems []DocItem, meta Metadata, pdfPath string) *pendingAutofile {
	if !meta.AutoCollection || meta.Collection != "" || meta.CollectionID != "" ||
		meta.Reembed || meta.AttachExisting || meta.DocID == "" {
		return nil
	}
	mode := db.GetAutoFileMode(meta.UserID)
	if mode == db.AutoFileOff {
		return nil
	}
	signal := autofile.PaperSignal{
		Title:      meta.Description,
		Authors:    meta.Authors,
		Year:       meta.PublicationYear,
		Abstract:   ExtractAbstract(docItems),
		SourceHost: hostOf(meta.SourceURL),
		CacheKey:   meta.ContentHash,
	}
	if signal.Title == "" {
		signal.Title = meta.FileName
	}

	p := &pendingAutofile{done: make(chan autoOutcome, 1)}
	go func() {
		// Ingestion waits on p.done, so a panic still delivers an outcome:
		// leave the paper where it is.
		defer func() {
			if r := recover(); r != nil {
				logging.LogPanic(ctx, "rag.autofile", r)
				p.done <- autoOutcome{action: autofile.Ignore}
			}
		}()
		if signal.Abstract == "" && pdfPath != "" {
			if text, err := ExtractFirstPageText(pdfPath); err == nil {
				signal.PageText = text
			}
		}
		cctx, cancel := context.WithTimeout(
			aiusage.WithAttribution(ctx, meta.UserID, "ingestion_autofile", job.ID()), autofileTimeout)
		defer cancel()
		s, err := autofile.Suggest(cctx, meta.UserID, signal)
		if err != nil {
			logging.Ctx(ctx).Errorf("[job %s] autofile: %v", job.ID(), err)
		}
		action := autofile.Decide(s, mode)
		// The suggestion may have been cached before a collection was
		// deleted or a share revoked: re-check write access before acting.
		if action != autofile.Ignore {
			if ok, err := db.UserHasCollectionAccess(meta.UserID, s.ID, "write"); err != nil || !ok {
				action = autofile.Ignore
			}
		}
		p.done <- autoOutcome{suggestion: s, action: action, file: action == autofile.File}
	}()
	return p
}

// recordAutofile stores the decision for a freshly inserted paper and
// reports it on the job, so the paper's detail pane can offer Undo or a
// one-click "File it", and the upload surfaces can say where it went.
func recordAutofile(job *jobs.Job, meta Metadata, auto autoOutcome, filedPath string) {
	if auto.action == autofile.Ignore {
		return
	}
	status := db.AutoFileStatusSuggested
	path := auto.suggestion.Path
	if auto.file {
		status = db.AutoFileStatusFiled
		if filedPath != "" {
			path = filedPath
		}
	}
	if err := db.UpsertDocumentAutofile(db.DocumentAutofile{
		DocumentID:   meta.DocID,
		CollectionID: auto.suggestion.ID,
		Confidence:   string(auto.suggestion.Confidence),
		Shared:       auto.suggestion.Shared,
		Status:       status,
		Route:        meta.AutoRoute,
	}); err != nil {
		logging.Errorf("[job %s] autofile: record decision: %v", job.ID(), err)
		return
	}
	job.SetExtraLocal("auto_file_collection_id", auto.suggestion.ID)
	job.SetExtraLocal("auto_file_path", path)
	job.SetExtraLocal("auto_file_shared", auto.suggestion.Shared)
	job.SetExtra("auto_file_status", status)
	logging.Infof("[job %s] autofile: %s doc %s (confidence=%s shared=%v)",
		job.ID(), status, meta.DocID, auto.suggestion.Confidence, auto.suggestion.Shared)
}

func hostOf(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// AutofileWebPage files a web page added by its address the way an import
// asking for an automatic destination is filed: from its title and site, as
// the account's auto-filing mode allows. It runs after the row exists, so
// the page is in the library at once and moves into its collection (or gets
// a suggestion) a moment later. Nothing is fetched from the page.
func AutofileWebPage(userID, docID, title, pageURL string) {
	logging.Go("rag.AutofileWebPage", func() {
		mode := db.GetAutoFileMode(userID)
		if mode == db.AutoFileOff {
			return
		}
		ctx, cancel := context.WithTimeout(
			aiusage.WithAttribution(context.Background(), userID, "ingestion_autofile", docID), autofileTimeout)
		defer cancel()
		s, err := autofile.Suggest(ctx, userID, autofile.PaperSignal{Title: title, SourceHost: hostOf(pageURL)})
		if err != nil {
			logging.Ctx(ctx).Errorf("[add-web-page] autofile %s: %v", docID, err)
		}
		action := autofile.Decide(s, mode)
		if action == autofile.Ignore {
			return
		}
		if ok, err := db.UserHasCollectionAccess(userID, s.ID, "write"); err != nil || !ok {
			return
		}
		status := db.AutoFileStatusSuggested
		if action == autofile.File && !s.Shared {
			if err := db.SyncDocumentCollectionID(docID, s.ID); err != nil {
				logging.Ctx(ctx).Errorf("[add-web-page] autofile %s into %s: %v", docID, s.ID, err)
				return
			}
			path := s.Path
			if p, err := db.CollectionPath(s.ID); err == nil && p != "" {
				path = p
			}
			if err := db.UpdateDocumentFields(docID, map[string]string{"collection": path}); err != nil {
				logging.Ctx(ctx).Errorf("[add-web-page] autofile %s path: %v", docID, err)
			}
			status = db.AutoFileStatusFiled
		}
		if err := db.UpsertDocumentAutofile(db.DocumentAutofile{
			DocumentID: docID, CollectionID: s.ID, Confidence: string(s.Confidence), Shared: s.Shared, Status: status,
		}); err != nil {
			logging.Ctx(ctx).Errorf("[add-web-page] autofile %s record: %v", docID, err)
		}
	})
}
