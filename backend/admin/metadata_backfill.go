package admin

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/reqlog"
	"github.com/Jumpst3r/amberglow/backend/user"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

// backfillPhase names the stage a run is in. A run walks them in this order,
// and the order matters: the DBLP stage is what fills in a paper's DOI, and a
// DOI is the only key the citation indexes can be asked by — so a paper matched
// in the first stage is enriched by the two that follow within the same run,
// instead of waiting for the next one.
type backfillPhase string

const (
	phaseIdle       backfillPhase = ""
	phaseRevert     backfillPhase = "revert"
	phaseDblp       backfillPhase = "dblp"
	phaseTitle      backfillPhase = "title"
	phaseCreators   backfillPhase = "creators"
	phaseReferences backfillPhase = "references"
	phaseCitedBy    backfillPhase = "cited_by"
	phaseTypes      backfillPhase = "types"
)

// creatorCounters records what the creator stage did. Refreshed counts the
// papers whose names were re-taken from the DBLP record they are matched to,
// and Parsed the ones that had to be read out of the author string; Names is
// how many rows the two came to between them, which is the figure that says
// whether the parse found a list or a single mangled name.
type creatorCounters struct {
	Total     int `json:"total"`
	Processed int `json:"processed"`
	Refreshed int `json:"refreshed"`
	Parsed    int `json:"parsed"`
	Names     int `json:"names"`
	Skipped   int `json:"skipped"` // an author string nothing could be read out of
	Errors    int `json:"errors"`
}

// dblpCounters records what the DBLP stage did. Ran is false when no offline
// index was loaded and the stage was skipped, which is the difference between
// "nothing matched" and "nothing was looked up".
type dblpCounters struct {
	Ran       bool `json:"ran"`
	Total     int  `json:"total"`
	Processed int  `json:"processed"`
	Matched   int  `json:"matched"`   // papers with no entry that a search found a record for
	Upgraded  int  `json:"upgraded"`  // papers whose @misc placeholder a record replaced
	Relinked  int  `json:"relinked"`  // papers with no entry, resolved from their stored key
	Unmatched int  `json:"unmatched"` // papers the index had nothing for
	Skipped   int  `json:"skipped"`   // no title, or the owner opted out of DBLP
	Errors    int  `json:"errors"`
}

// revertCounters records what the revert step did: title matches made on
// papers whose DBLP record (or typed BibTeX entry) was already authoritative.
type revertCounters struct {
	Total     int `json:"total"`
	Processed int `json:"processed"`
	Reverted  int `json:"reverted"` // DOI and title restored, index data dropped
	Skipped   int `json:"skipped"`  // the DOI was changed by hand since
	Errors    int `json:"errors"`
}

// titleCounters records what the title-search stage did: papers with no DOI
// looked up by title on Crossref, then OpenAlex.
type titleCounters struct {
	Total     int `json:"total"`
	Processed int `json:"processed"`
	Matched   int `json:"matched"`   // a verified DOI was adopted
	Crossref  int `json:"crossref"`  // … of which Crossref found
	OpenAlex  int `json:"openalex"`  // … of which OpenAlex found
	Records   int `json:"records"`   // Crossref records cached for the new DOIs
	Changed   int `json:"changed"`   // papers whose citation the match changed
	Unmatched int `json:"unmatched"` // both sources answered, nothing verified
	Skipped   int `json:"skipped"`   // the owner switched both sources off
	Errors    int `json:"errors"`    // no source answered; retried next run
}

// referenceCounters records what the reference stage did. Filled counts the
// papers that ended the stage at or above db.MinReferencesForComplete — the
// ones the stage actually finished, as opposed to merely re-asked about.
type referenceCounters struct {
	Total     int `json:"total"`
	Processed int `json:"processed"`
	Fetched   int `json:"fetched"` // papers at least one source answered for
	Stored    int `json:"stored"`  // reference rows written
	Filled    int `json:"filled"`  // papers now at or above the threshold
	Skipped   int `json:"skipped"` // owner opted out of every citation source
	Errors    int `json:"errors"`
}

// citedByCounters records what the cited-by stage did: counts refreshed and
// citing-paper lists cached, which fail independently of each other.
type citedByCounters struct {
	Total     int `json:"total"`
	Processed int `json:"processed"`
	Counts    int `json:"counts"` // papers whose cited-by count was written
	Citing    int `json:"citing"` // papers whose citing-papers list was cached
	Skipped   int `json:"skipped"`
	Errors    int `json:"errors"`
}

// backfillMetadataState tracks a single in-flight metadata backfill run. Only
// one can be active at a time across the process, in the same way as the
// citation refresh passes in handlers.go.
var backfillMetadataState struct {
	sync.Mutex
	running      bool
	phase        backfillPhase
	startedAt    time.Time
	finishedAt   time.Time
	indexVersion string // build of the DBLP index the run matched against
	runID        string // the run's id in the change log ("" in unit tests)
	revert       revertCounters
	dblp         dblpCounters
	title        titleCounters
	creators     creatorCounters
	refs         referenceCounters
	cited        citedByCounters
	types        typeCounters
}

// backfillMetadataHandler starts a background pass that makes every research
// paper's record as complete as the upstream sources allow, in five stages:
//
//  1. DBLP. Every paper whose bibliographic metadata is missing or is a @misc
//     placeholder is re-checked against the offline index, and the metadata of
//     whatever it matches is written. Papers reach that state for reasons that
//     later go away: they were ingested while DBLP_INDEX_DIR was unset, or
//     before the paper had been indexed at all (a preprint that has since
//     appeared at a venue), or with a title the extractor read badly that has
//     since been corrected by hand. A @misc entry is the same situation
//     recorded rather than left blank — the fallback a .bib import uses for an
//     entry it could not type — so a DBLP record for the same paper replaces
//     it, carrying the placeholder's cite key over so existing \cite commands
//     keep resolving. Entries of any other type are a real claim about what the
//     work is and are never touched, so metadata curated by hand survives.
//
//     1b. Title search. Every paper still without a DOI — outside DBLP's
//     coverage, with none printed on its first page — is looked up by title on
//     Crossref, then OpenAlex, and a verified match's DOI is adopted with the
//     citation sources' metadata and the Crossref record (runBackfillTitle).
//
//  2. Creators. Every paper matched to a DBLP record whose stored names did not
//     come from that record has them re-taken from it, and every document left
//     carrying only an author string is given structured creator rows parsed
//     from that string. The record comes first because it is exact: an author
//     string read off a PDF's first page routinely carries an affiliation as
//     one more name, and a paper matched before this table existed has that
//     mistake frozen into its rows, its display string and every citation
//     rendered from them. It runs after the DBLP stage so a paper that stage
//     has just matched is re-read from its new record in the same pass.
//
//  3. References. Every paper with a DOI holding fewer than
//     db.MinReferencesForComplete references is re-asked of OpenCitations and
//     OpenAlex, and the merged answer is stored. A bibliography that thin is
//     nearly always an artefact of how the rows were collected rather than a
//     paper that really cites four works.
//
//  4. Cited-by. Every paper with a DOI whose cited-by count was never fetched,
//     or which reports citers but has no cached citer list, gets both refreshed.
//
//  5. Types. Every row without an item type gets one: from its BibTeX entry,
//     CSL record or venue type, else (for a stored PDF that is not a research
//     paper, up to maxClassifiedPerRun a run) from its first page, as uploads
//     are now typed (runBackfillTypes).
//
// Every citation the DBLP, title and creator stages change is logged field by
// field, with the match behind it, in the change log the citation backfill
// uses (run kind "metadata").
//
// The stages run in that order because the first two supply the DOI the citation
// stages need, and the names the creator stage would otherwise have to guess at.
// Each stage picks its own candidates when it starts rather than up front, so a
// paper the DBLP stage has just given a DOI is enriched in the same run.
//
// The pass is idempotent: a paper leaves a stage's candidate set the moment that
// stage's data lands. The one paper that does not is the one whose real
// bibliography is shorter than the threshold — both indexes agree it cites three
// works, so every run asks again and stores nothing. That is deliberate: a short
// list and a truncated one are indistinguishable from here, and recording "this
// is all there is" would freeze out the index update that later proves
// otherwise.
func backfillMetadataHandler(c *gin.Context) {
	startedBy := ""
	if u := middleware.GetUser(c); u != nil {
		startedBy = u.Email
	}
	resp, err := startMetadataBackfill("manual", startedBy)
	if err != nil {
		startError(c, "backfill-metadata", err)
		return
	}
	c.JSON(http.StatusAccepted, resp)
}

// metadataJob records the metadata backfill's runs so every replica sees them.
var metadataJob = &managedJob{kind: "backfill-metadata", snapshot: metadataSnapshot}

// metadataSnapshot is the run's progress as the status endpoint reports it.
func metadataSnapshot() gin.H {
	backfillMetadataState.Lock()
	defer backfillMetadataState.Unlock()
	resp := gin.H{
		"phase":      string(backfillMetadataState.phase),
		"revert":     backfillMetadataState.revert,
		"dblp":       backfillMetadataState.dblp,
		"title":      backfillMetadataState.title,
		"creators":   backfillMetadataState.creators,
		"references": backfillMetadataState.refs,
		"cited_by":   backfillMetadataState.cited,
		"types":      backfillMetadataState.types,
	}
	if v := backfillMetadataState.indexVersion; v != "" {
		resp["run_index_version"] = v
	}
	if v := backfillMetadataState.runID; v != "" {
		resp["run_id"] = v
	}
	return resp
}

// startMetadataBackfill starts a run, manual or scheduled. It fails with
// db.ErrAdminJobRunning when a run is live on any replica.
func startMetadataBackfill(trigger, startedBy string) (gin.H, error) {
	idx := rag.DblpIndexInfo()

	// Only the first stage needs the offline index; the citation stages talk to
	// the upstream APIs. A missing index therefore narrows the run rather than
	// blocking it — and the stage reports itself as not having run, so a pass
	// that matched nothing still reads as a missing mount rather than as
	// evidence that the library is unmatchable.
	var docs []db.Document
	if idx.Available {
		var err error
		if docs, err = db.ListResearchPapersMissingMetadata(); err != nil {
			return nil, fmt.Errorf("list documents: %w", err)
		}
	}

	if err := metadataJob.begin(trigger, startedBy, gin.H{}); err != nil {
		return nil, err
	}
	runID, err := db.CreateCitationBackfillRun(db.BackfillKindMetadata, startedBy)
	if err != nil {
		metadataJob.end()
		return nil, fmt.Errorf("create change-log run: %w", err)
	}

	backfillMetadataState.Lock()
	backfillMetadataState.running = true
	backfillMetadataState.runID = runID
	backfillMetadataState.phase = phaseIdle
	backfillMetadataState.startedAt = time.Now()
	backfillMetadataState.finishedAt = time.Time{}
	backfillMetadataState.indexVersion = idx.Version
	backfillMetadataState.dblp = dblpCounters{Ran: idx.Available, Total: len(docs)}
	backfillMetadataState.revert = revertCounters{}
	backfillMetadataState.title = titleCounters{}
	backfillMetadataState.creators = creatorCounters{}
	backfillMetadataState.refs = referenceCounters{}
	backfillMetadataState.cited = citedByCounters{}
	backfillMetadataState.types = typeCounters{}
	backfillMetadataState.Unlock()

	logging.Go("admin.runBackfillMetadata", func() {
		defer metadataJob.end()
		runBackfillMetadata(docs, idx.Available)
	})

	return gin.H{
		"status":        "started",
		"run_id":        runID,
		"total":         len(docs),
		"index_version": idx.Version,
		"dblp_skipped":  !idx.Available,
	}, nil
}

// backfillMetadataStatusHandler reports the state of the last or current run,
// plus how many papers each stage would work on right now and which index the
// DBLP stage would match them against — everything the dashboard needs to
// decide whether a pass is worth starting.
func backfillMetadataStatusHandler(c *gin.Context) {
	idx := rag.DblpIndexInfo()

	resp, err := metadataJob.status()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("backfill-metadata: status: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load status"})
		return
	}
	resp["min_references"] = db.MinReferencesForComplete
	resp["index_available"] = idx.Available
	resp["index_version"] = idx.Version
	resp["index_records"] = idx.Records
	resp["schedule"] = scheduleFor(c, metadataJob.kind)
	running, _ := resp["running"].(bool)

	// The candidate counts are only meaningful between runs: mid-run they drop
	// as papers are backfilled, which would read as the queue shrinking under
	// the progress bar. Each stage's own total covers that case. They are
	// counted outside the lock so a poll never stalls the run it is reporting
	// on.
	if !running {
		candidates := gin.H{}
		if n, err := db.CountResearchPapersMissingMetadata(); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("backfill-metadata: CountResearchPapersMissingMetadata: %v", err)
		} else {
			candidates["dblp"] = n
		}
		if todo, err := titleMatchesToRevert(); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("backfill-metadata: titleMatchesToRevert: %v", err)
		} else {
			candidates["revert"] = len(todo)
		}
		if n, err := db.CountResearchPapersForTitleLookup(); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("backfill-metadata: CountResearchPapersForTitleLookup: %v", err)
		} else {
			candidates["title"] = n
		}
		if n, err := db.CountDocumentsMissingCreators(); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("backfill-metadata: CountDocumentsMissingCreators: %v", err)
		} else {
			candidates["creators"] = n
		}
		// Reported apart from the parse candidates rather than summed: they are
		// different work on different papers, and the two sets overlap (a paper
		// with a record and no rows at all is in both, and leaves the second
		// the moment the first writes its names).
		if n, err := db.CountDocumentsWithStaleDblpCreators(); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("backfill-metadata: CountDocumentsWithStaleDblpCreators: %v", err)
		} else {
			candidates["creators_dblp"] = n
		}
		if n, err := db.CountResearchPapersWithSparseReferences(db.MinReferencesForComplete); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("backfill-metadata: CountResearchPapersWithSparseReferences: %v", err)
		} else {
			candidates["references"] = n
		}
		if n, err := db.CountResearchPapersMissingCitedBy(); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("backfill-metadata: CountResearchPapersMissingCitedBy: %v", err)
		} else {
			candidates["cited_by"] = n
		}
		if n, err := db.CountTypeCandidates(); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("backfill-metadata: CountTypeCandidates: %v", err)
		} else {
			candidates["types"] = n
		}
		resp["candidates"] = candidates
	}

	runs, err := db.ListCitationBackfillRuns(db.BackfillKindMetadata, 10)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("backfill-metadata: list runs: %v", err)
	}
	if runs == nil {
		runs = []db.CitationBackfillRun{}
	}
	resp["runs"] = runs

	c.JSON(http.StatusOK, resp)
}

// setBackfillPhase records which stage the run has reached, so the dashboard
// can label the progress it is showing.
func setBackfillPhase(p backfillPhase) {
	backfillMetadataState.Lock()
	backfillMetadataState.phase = p
	backfillMetadataState.Unlock()
}

// runBackfillMetadata walks the three stages in order. docs is the DBLP stage's
// candidate list, picked before the run started so the trigger response could
// report it; runDblp is false when no index was loaded, in which case that
// stage is skipped and the citation stages still run.
func runBackfillMetadata(docs []db.Document, runDblp bool) {
	defer func() {
		backfillMetadataState.Lock()
		backfillMetadataState.running = false
		backfillMetadataState.phase = phaseIdle
		backfillMetadataState.finishedAt = time.Now()
		logging.Infof("backfill-metadata: done — dblp=%+v title=%+v creators=%+v references=%+v cited_by=%+v",
			backfillMetadataState.dblp, backfillMetadataState.title, backfillMetadataState.creators, backfillMetadataState.refs, backfillMetadataState.cited)
		runID := backfillMetadataState.runID
		counters := gin.H{
			"revert":     backfillMetadataState.revert,
			"dblp":       backfillMetadataState.dblp,
			"title":      backfillMetadataState.title,
			"creators":   backfillMetadataState.creators,
			"references": backfillMetadataState.refs,
			"cited_by":   backfillMetadataState.cited,
			"types":      backfillMetadataState.types,
		}
		backfillMetadataState.Unlock()
		if runID != "" {
			if err := db.FinishCitationBackfillRun(runID, counters); err != nil {
				logging.Errorf("backfill-metadata: finish run %s: %v", runID, err)
			}
		}
	}()

	// First, undo title matches made on papers that should never have been
	// searched, so the stages below see their real (DOI-less) state.
	setBackfillPhase(phaseRevert)
	runRevertTitleMatches()

	if metadataJob.cancelled() {
		return
	}
	if runDblp {
		setBackfillPhase(phaseDblp)
		runBackfillDblp(docs)
	} else {
		logging.Warnf("backfill-metadata: no DBLP index loaded; skipping the DBLP stage")
	}

	// After DBLP, which is offline and exact for what it covers; before the
	// creators and citation stages, which a newly found DOI feeds.
	if metadataJob.cancelled() {
		return
	}
	setBackfillPhase(phaseTitle)
	runBackfillTitle()

	// After the DBLP stage, so a paper it has just matched is read for its
	// names here in the same pass.
	if metadataJob.cancelled() {
		return
	}
	setBackfillPhase(phaseCreators)
	runBackfillCreators(runDblp)

	if metadataJob.cancelled() {
		return
	}
	setBackfillPhase(phaseReferences)
	runBackfillReferences()

	if metadataJob.cancelled() {
		return
	}
	setBackfillPhase(phaseCitedBy)
	runBackfillCitedBy()

	// Last: it changes nothing the stages above read, and the first-page
	// reads are the slowest step per row.
	if metadataJob.cancelled() {
		return
	}
	setBackfillPhase(phaseTypes)
	runBackfillTypes()
}

// runBackfillCreators is stage 2: make every document's structured creator list
// the best one available, from the DBLP record it is matched to where there is
// one and from its author string otherwise.
//
// The two passes run in that order because they are not equally good. A DBLP
// record holds the author list split into names, exactly as the paper prints
// them. The author string is whatever the first-page extractor made of the
// title block, and for a research paper that regularly means an affiliation
// carried along as one more author — the "and Google" at the end of a two-author
// paper's citation. Re-reading the record fixes the rows, the display string
// they are rendered into, and therefore every citation, BibTeX entry and
// bibliography the app emits for that paper.
//
// Idempotent: a paper leaves the refresh set once its rows carry source 'dblp',
// and leaves the parse set as soon as it has rows at all. A document whose
// author string yields nothing parseable is counted as skipped and re-offered
// next run — the string may yet be corrected.
//
// runDblp is false when no offline index is loaded, in which case there is
// nothing to re-read records from and only the parse pass runs.
func runBackfillCreators(runDblp bool) {
	if runDblp {
		refreshDblpCreators()
	} else {
		logging.Infof("backfill-metadata: no DBLP index loaded; creators are parsed only")
	}
	parseMissingCreators()
}

// refreshDblpCreators re-takes the names of every paper matched to a DBLP
// record whose stored creators did not come from that record.
func refreshDblpCreators() {
	docs, err := db.ListDocumentsWithStaleDblpCreators()
	if err != nil {
		logging.Errorf("backfill-metadata: ListDocumentsWithStaleDblpCreators: %v", err)
		backfillMetadataState.Lock()
		backfillMetadataState.creators.Errors++
		backfillMetadataState.Unlock()
		return
	}

	// The stage's total is accumulated rather than set: the parse pass picks its
	// own candidates only after this one has run, precisely so a paper this pass
	// fixes is not then re-guessed from its author string.
	backfillMetadataState.Lock()
	backfillMetadataState.creators.Total += len(docs)
	backfillMetadataState.Unlock()
	logging.Infof("backfill-metadata: creators stage — %d paper(s) to re-read from their DBLP record", len(docs))

	dblpDisabled := newDblpOptOutCheck()

	bump := func(f func()) {
		backfillMetadataState.Lock()
		backfillMetadataState.creators.Processed++
		f()
		backfillMetadataState.Unlock()
	}

	wrote := false
	for _, d := range docs {
		if metadataJob.cancelled() {
			break
		}
		if dblpDisabled(d.UserID) {
			bump(func() { backfillMetadataState.creators.Skipped++ })
			continue
		}

		_, _, rec, err := rag.LookupDblpBibtex(d.DblpRec)
		if err != nil {
			// A key stored months ago can be absent from a newer dump because
			// the record was merged or withdrawn upstream. The paper keeps the
			// names it has and stays a candidate for the next run.
			logging.Errorf("backfill-metadata: creators for doc %s: lookup %s: %v", d.ID, d.DblpRec, err)
			bump(func() { backfillMetadataState.creators.Errors++ })
			continue
		}
		creators := rag.DblpCreators(rec)
		if len(creators) == 0 {
			bump(func() { backfillMetadataState.creators.Skipped++ })
			continue
		}

		before := citationSnapshot(d.ID)
		ok, err := db.ReplaceCreatorsFromSource(d.ID, creators, db.CreatorSourceDblp)
		switch {
		case err != nil:
			logging.Errorf("backfill-metadata: creators for doc %s: %v", d.ID, err)
			bump(func() { backfillMetadataState.creators.Errors++ })
		case !ok:
			// Names a person typed: theirs stand.
			bump(func() { backfillMetadataState.creators.Skipped++ })
		default:
			wrote = true
			recordMetadataChange(phaseCreators, before, "Author names re-taken from DBLP record "+d.DblpRec, false)
			logging.Infof("backfill-metadata: doc %s: %d name(s) re-taken from %s", d.ID, len(creators), d.DblpRec)
			bump(func() {
				backfillMetadataState.creators.Refreshed++
				backfillMetadataState.creators.Names += len(creators)
			})
		}
	}

	// Writing the rows rewrites documents.authors and queues the matching
	// Qdrant payload update; one nudge at the end of the pass is what gets the
	// worker draining that queue now rather than on its next poll.
	if wrote {
		workerwake.Notify()
	}
}

// parseMissingCreators gives every document still carrying only an author
// string a set of structured creator rows, parsed from that string.
//
// The parse is the old heuristic, run once and stored rather than re-run on
// every export. That is the point: a stored row can be corrected in the detail
// pane and can be replaced wholesale by a later DBLP or Crossref match, neither
// of which is true of a string that is re-guessed at read time.
func parseMissingCreators() {
	docs, err := db.ListDocumentsMissingCreators()
	if err != nil {
		logging.Errorf("backfill-metadata: ListDocumentsMissingCreators: %v", err)
		backfillMetadataState.Lock()
		backfillMetadataState.creators.Errors++
		backfillMetadataState.Unlock()
		return
	}

	backfillMetadataState.Lock()
	backfillMetadataState.creators.Total += len(docs)
	backfillMetadataState.Unlock()
	logging.Infof("backfill-metadata: creators stage — %d document(s) to parse from their author string", len(docs))

	bump := func(f func()) {
		backfillMetadataState.Lock()
		backfillMetadataState.creators.Processed++
		f()
		backfillMetadataState.Unlock()
	}

	wrote := false
	for _, d := range docs {
		if metadataJob.cancelled() {
			break
		}
		creators := bibgen.CreatorsFromAuthorString(d.Authors, db.CreatorSourceParsed)
		if len(creators) == 0 {
			bump(func() { backfillMetadataState.creators.Skipped++ })
			continue
		}
		ok, err := db.ReplaceCreatorsFromSource(d.ID, creators, db.CreatorSourceParsed)
		switch {
		case err != nil:
			logging.Errorf("backfill-metadata: creators for doc %s: %v", d.ID, err)
			bump(func() { backfillMetadataState.creators.Errors++ })
		case !ok:
			bump(func() { backfillMetadataState.creators.Skipped++ })
		default:
			wrote = true
			bump(func() {
				backfillMetadataState.creators.Parsed++
				backfillMetadataState.creators.Names += len(creators)
			})
		}
	}

	if wrote {
		workerwake.Notify()
	}
}

// newDblpOptOutCheck returns a cached "has this owner turned DBLP off" lookup,
// so a user's whole library costs a single prefs lookup rather than one per
// paper. A lookup that fails reads as not opted out — the same answer a user
// with no stored prefs gets.
func newDblpOptOutCheck() func(userID string) bool {
	optedOut := make(map[string]bool)
	return func(userID string) bool {
		if v, ok := optedOut[userID]; ok {
			return v
		}
		_, disableDBLP, _, _, err := db.GetIntegrationPrefs(userID)
		if err != nil {
			logging.Errorf("backfill-metadata: GetIntegrationPrefs(%s): %v", logsafe.User(userID), err)
		}
		optedOut[userID] = disableDBLP
		return disableDBLP
	}
}

// runBackfillDblp is stage 1: re-check every paper whose bibliographic metadata
// is missing or a placeholder against the offline DBLP index.
func runBackfillDblp(docs []db.Document) {
	logging.Infof("backfill-metadata: dblp stage starting — total=%d", len(docs))

	dblpDisabled := newDblpOptOutCheck()

	// Counters go through this one helper so every path out of the loop body
	// advances `processed` exactly once.
	bump := func(f func()) {
		backfillMetadataState.Lock()
		backfillMetadataState.dblp.Processed++
		f()
		backfillMetadataState.Unlock()
	}

	for _, d := range docs {
		if metadataJob.cancelled() {
			break
		}
		if d.Description == "" || dblpDisabled(d.UserID) {
			bump(func() { backfillMetadataState.dblp.Skipped++ })
			continue
		}

		// Anything selected that still has an entry has a @misc placeholder:
		// that is the only non-empty raw_bibtex the candidate query admits.
		// Replacing one is an upgrade rather than a fill, and its cite key is
		// carried over onto whatever replaces it.
		placeholder := rag.IsPlaceholderBibtex(d.RawBibtex)
		store := func(key string, viaStoredKey bool) bool {
			before := citationSnapshot(d.ID)
			var ok bool
			if placeholder {
				ok = rag.StoreDblpBibtexMetaKeepingKey(d.ID, key, d.RawBibtex)
			} else {
				ok = rag.StoreDblpBibtexMeta(d.ID, key)
			}
			if ok {
				note := "DBLP match → " + key
				switch {
				case placeholder:
					note += "; replaced the @misc placeholder, cite key kept"
				case viaStoredKey:
					note += " (re-rendered from the key stored by an earlier match)"
				}
				recordMetadataChange(phaseDblp, before, note, true)
			}
			return ok
		}
		// A replaced placeholder counts as an upgrade whichever path found the
		// record: it is the one case where the pass overwrote something, which
		// makes it the number worth watching.
		countWrite := func(viaStoredKey bool) func() {
			return func() {
				switch {
				case placeholder:
					backfillMetadataState.dblp.Upgraded++
				case viaStoredKey:
					backfillMetadataState.dblp.Relinked++
				default:
					backfillMetadataState.dblp.Matched++
				}
			}
		}

		// A paper that already carries a key did match once; only the bibtex
		// render failed, so re-render it rather than paying for a search.
		if d.DblpRec != "" {
			if store(d.DblpRec, true) {
				bump(countWrite(true))
			} else {
				// The stored key can be one an upstream merge withdrew, in
				// which case the paper stays a candidate for the next run.
				logging.Infof("backfill-metadata: doc %s: stored key %s yielded no bibtex", d.ID, d.DblpRec)
				bump(func() { backfillMetadataState.dblp.Errors++ })
			}
			continue
		}

		key := rag.BestDblpMatch(d.Description, d.Authors)
		if key == "" {
			// A search the index could not answer comes back empty too, so
			// check that it is still there before calling this a miss:
			// otherwise an index that went away mid-run would stamp every
			// remaining paper as checked-and-unmatched.
			if !rag.DblpIndexInfo().Available {
				logging.Infof("backfill-metadata: doc %s: DBLP index became unavailable mid-run", d.ID)
				bump(func() { backfillMetadataState.dblp.Errors++ })
				continue
			}
			// Record the attempt even though nothing changed, so the library
			// shows when the paper was last looked for.
			if err := db.MarkDblpChecked(d.ID); err != nil {
				logging.Errorf("backfill-metadata: MarkDblpChecked(%s): %v", d.ID, err)
			}
			bump(func() { backfillMetadataState.dblp.Unmatched++ })
			continue
		}

		if err := db.SetDocumentDblpRec(d.ID, key); err != nil {
			logging.Errorf("backfill-metadata: SetDocumentDblpRec(%s, %s): %v", d.ID, key, err)
			bump(func() { backfillMetadataState.dblp.Errors++ })
			continue
		}
		if !store(key, false) {
			// The key is stored, so the next run takes the relink path above
			// instead of searching again.
			logging.Errorf("backfill-metadata: doc %s matched %s but bibtex store failed", d.ID, key)
			bump(func() { backfillMetadataState.dblp.Errors++ })
			continue
		}
		logging.Infof("backfill-metadata: doc %s matched %s (%q, placeholder=%v)",
			d.ID, key, d.Description, placeholder)
		bump(countWrite(false))
	}
}

// runBackfillReferences is stage 2: re-ask both citation sources for the
// bibliography of every paper holding fewer than db.MinReferencesForComplete
// references, and store the merged answer.
//
// The candidates are listed here rather than by the caller so the stage sees
// the DOIs the DBLP stage has just written.
func runBackfillReferences() {
	docs, err := db.ListResearchPapersWithSparseReferences(db.MinReferencesForComplete)
	if err != nil {
		logging.Errorf("backfill-metadata: ListResearchPapersWithSparseReferences: %v", err)
		backfillMetadataState.Lock()
		backfillMetadataState.refs.Errors++
		backfillMetadataState.Unlock()
		return
	}

	backfillMetadataState.Lock()
	backfillMetadataState.refs.Total = len(docs)
	backfillMetadataState.Unlock()

	logging.Infof("backfill-metadata: references stage starting — total=%d (threshold=%d)",
		len(docs), db.MinReferencesForComplete)

	resolveSources := newSourceResolver("backfill-metadata/references")

	bump := func(f func()) {
		backfillMetadataState.Lock()
		backfillMetadataState.refs.Processed++
		f()
		backfillMetadataState.Unlock()
	}

	for _, d := range docs {
		if metadataJob.cancelled() {
			break
		}
		src := resolveSources(d.UserID)
		if d.DOI == "" || src.none() {
			bump(func() { backfillMetadataState.refs.Skipped++ })
			continue
		}

		// Tag the context so each document's upstream requests are logged with
		// their exact URLs, attributed to this pass and paper.
		tagged := reqlog.WithTag(context.Background(),
			fmt.Sprintf("backfill-metadata references doc=%s doi=%s", d.ID, d.DOI))
		ctx, cancel := context.WithTimeout(tagged, 10*time.Minute)
		// RefetchCitations rather than ExtractAndStoreCitations: when both
		// sources answer, the merged list is the complete picture and replaces
		// the thin one that made this paper a candidate; when only one answers,
		// it tops the stored rows up instead, so what the unreachable index
		// contributed on an earlier run survives.
		res, err := rag.RefetchCitations(ctx, d.ID, d.UserID, d.DOI, src.useOC, src.useOA)
		cancel()

		if err != nil {
			logging.Ctx(ctx).Errorf("backfill-metadata: references doc %s (doi %s): %v", d.ID, d.DOI, err)
			bump(func() { backfillMetadataState.refs.Errors++ })
			continue
		}

		// Whether the paper actually cleared the bar is worth more than how
		// many rows were written: a fetch that answered "this paper cites two
		// works" is a complete answer the next run should not re-ask.
		filled := false
		if n, err := db.CountCitationsByDocID(d.ID); err != nil {
			logging.Ctx(ctx).Errorf("backfill-metadata: CountCitationsByDocID(%s): %v", d.ID, err)
		} else {
			filled = n >= db.MinReferencesForComplete
		}

		bump(func() {
			backfillMetadataState.refs.Fetched++
			backfillMetadataState.refs.Stored += res.Stored
			if filled {
				backfillMetadataState.refs.Filled++
			}
		})
	}
}

// runBackfillCitedBy is stage 3: refresh the cited-by count and the cached
// citing-papers list of every paper missing either. It mirrors the standalone
// refresh-cited-by job, narrowed to the papers that have a gap.
func runBackfillCitedBy() {
	docs, err := db.ListResearchPapersMissingCitedBy()
	if err != nil {
		logging.Errorf("backfill-metadata: ListResearchPapersMissingCitedBy: %v", err)
		backfillMetadataState.Lock()
		backfillMetadataState.cited.Errors++
		backfillMetadataState.Unlock()
		return
	}

	backfillMetadataState.Lock()
	backfillMetadataState.cited.Total = len(docs)
	backfillMetadataState.Unlock()

	logging.Infof("backfill-metadata: cited-by stage starting — total=%d", len(docs))

	resolveSources := newSourceResolver("backfill-metadata/cited-by")

	for _, d := range docs {
		if metadataJob.cancelled() {
			break
		}
		src := resolveSources(d.UserID)
		if d.DOI == "" || src.none() {
			backfillMetadataState.Lock()
			backfillMetadataState.cited.Processed++
			backfillMetadataState.cited.Skipped++
			backfillMetadataState.Unlock()
			continue
		}

		tagged := reqlog.WithTag(context.Background(),
			fmt.Sprintf("backfill-metadata cited-by doc=%s doi=%s", d.ID, d.DOI))

		// Step 1: global cited-by count. The 30s timeout matches the standalone
		// job; the shared limiters inside FetchCitationCount serialise calls so
		// this loop cannot exceed the upstream rate caps.
		ctx, cancel := context.WithTimeout(tagged, 30*time.Second)
		count, err := user.FetchCitationCount(ctx, d.DOI, src.useOC, src.useOA)
		cancel()

		countErr := err != nil
		if countErr {
			logging.Ctx(ctx).Errorf("backfill-metadata: cited-by count doc %s (doi %s): %v", d.ID, d.DOI, err)
		} else if err := db.SetDocumentCitationCount(d.ID, count); err != nil {
			countErr = true
			logging.Ctx(ctx).Errorf("backfill-metadata: SetDocumentCitationCount(%s): %v", d.ID, err)
		}

		// Step 2: citing-papers list, which feeds the discovery page. A wider
		// 90s timeout matches the standalone job, since enriching the citers can
		// issue several upstream calls. An empty result leaves any existing
		// cache untouched rather than wiping it.
		cctx, ccancel := context.WithTimeout(tagged, 90*time.Second)
		papers := user.FetchCitingPapers(cctx, d.DOI, src.useOC, src.useOA)
		ccancel()
		citingErr := false
		if len(papers) > 0 {
			if err := db.UpsertCitingPapers(d.ID, papers); err != nil {
				citingErr = true
				logging.Ctx(ctx).Errorf("backfill-metadata: UpsertCitingPapers(%s): %v", d.ID, err)
			}
		}

		backfillMetadataState.Lock()
		backfillMetadataState.cited.Processed++
		if !countErr {
			backfillMetadataState.cited.Counts++
		}
		if len(papers) > 0 && !citingErr {
			backfillMetadataState.cited.Citing++
		}
		if countErr || citingErr {
			backfillMetadataState.cited.Errors++
		}
		backfillMetadataState.Unlock()
	}
}

// ── Change log ────────────────────────────────────────────────

// metadataRunID is the current run's id in the change log, or "" when nothing
// is being logged (the stage functions run directly in unit tests).
func metadataRunID() string {
	backfillMetadataState.Lock()
	defer backfillMetadataState.Unlock()
	return backfillMetadataState.runID
}

// citationSnapshot loads a document as it stands, for a before/after diff of
// its citation. nil when no run is being logged or the read fails.
func citationSnapshot(id string) *db.Document {
	if metadataRunID() == "" {
		return nil
	}
	d, err := db.GetDocument(id)
	if err != nil {
		return nil
	}
	return d
}

// recordMetadataChange diffs a document's citation against the snapshot taken
// before a stage touched it, and logs the change under the stage. A match is
// logged even when no field moved (always), so every paper a stage matched is
// in the log with the evidence for it; a refresh is logged only if it changed
// something. Returns whether any citation field changed.
func recordMetadataChange(stage backfillPhase, before *db.Document, note string, always bool) bool {
	runID := metadataRunID()
	if runID == "" || before == nil {
		return false
	}
	after, err := db.GetDocument(before.ID)
	if err != nil {
		logging.Errorf("backfill-metadata: reload %s for the change log: %v", before.ID, err)
		return false
	}
	beforeRef := bibgen.FromDocument(*before)
	fields := bibgen.DiffCitations(beforeRef, bibgen.FromDocument(*after))
	if len(fields) == 0 && !always {
		return false
	}
	if err := db.RecordCitationChangeNote(runID, string(stage), before.ID, before.UserID, beforeRef.Title, note, fields); err != nil {
		logging.Errorf("backfill-metadata: record %s change for %s: %v", stage, before.ID, err)
	}
	return len(fields) > 0
}

// ── Revert ────────────────────────────────────────────────────

// revertItem is a title match to undo: the change that made it and what to
// restore.
type revertItem struct {
	db.TitleMatchToRevert
	adoptedDOI  string
	adoptedName string // the title the match wrote, "" if it left the title alone
	beforeName  string
}

// titleMatchesToRevert lists the title matches on authoritative papers that
// still stand: the paper's DOI is still the one the match adopted. A DOI
// changed since, by hand or by an upgrade, is someone's decision and is kept.
func titleMatchesToRevert() ([]revertItem, error) {
	rows, err := db.ListTitleMatchesToRevert()
	if err != nil {
		return nil, err
	}
	var out []revertItem
	for _, r := range rows {
		it := revertItem{TitleMatchToRevert: r}
		for _, f := range r.Change.Fields {
			switch f.Field {
			case "DOI":
				it.adoptedDOI = f.After
			case "title":
				it.adoptedName, it.beforeName = f.After, f.Before
			}
		}
		if it.adoptedDOI == "" || !strings.EqualFold(strings.TrimSpace(r.DOI), strings.TrimSpace(it.adoptedDOI)) {
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

// runRevertTitleMatches undoes the title matches the first version of the
// title stage made on papers matched to DBLP (or carrying a typed BibTeX
// entry). Those records are authoritative and often rightly DOI-less — USENIX
// registers none — so the search found the arXiv preprint, and its DOI made
// every styled citation a preprint citation while the BibTeX named the venue.
//
// For each, the DOI and title the match replaced are restored, and everything
// fetched against the wrong DOI is dropped: the Crossref record, references,
// cited-by count and citing papers. Each revert is logged with the citation
// fields it moved back.
func runRevertTitleMatches() {
	todo, err := titleMatchesToRevert()
	if err != nil {
		logging.Errorf("backfill-metadata: list title matches to revert: %v", err)
		backfillMetadataState.Lock()
		backfillMetadataState.revert.Errors++
		backfillMetadataState.Unlock()
		return
	}
	backfillMetadataState.Lock()
	backfillMetadataState.revert.Total = len(todo)
	backfillMetadataState.Unlock()
	logging.Infof("backfill-metadata: revert step — %d title match(es) on DBLP-matched papers", len(todo))

	bump := func(f func(k *revertCounters)) {
		backfillMetadataState.Lock()
		f(&backfillMetadataState.revert)
		backfillMetadataState.Unlock()
	}

	wrote := false
	for _, it := range todo {
		if metadataJob.cancelled() {
			break
		}
		before, err := db.GetDocument(it.Change.DocumentID)
		if err != nil || before == nil {
			bump(func(k *revertCounters) { k.Processed++; k.Errors++ })
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(before.DOI), strings.TrimSpace(it.adoptedDOI)) {
			bump(func(k *revertCounters) { k.Processed++; k.Skipped++ })
			continue
		}

		// The DOI goes back to what the authoritative entry says — usually
		// none. Not the change log's "before", which is the rendered citation's
		// DOI and can be one the renderer derived (an arXiv eprint's).
		restoreDOI := rag.ParseBibtex(before.RawBibtex).DOI
		if strings.EqualFold(strings.TrimSpace(restoreDOI), strings.TrimSpace(it.adoptedDOI)) {
			// The authoritative entry names the same DOI: nothing was wrong.
			bump(func(k *revertCounters) { k.Processed++; k.Skipped++ })
			continue
		}
		if err := db.SetDocumentDOI(before.ID, restoreDOI); err != nil {
			logging.Errorf("backfill-metadata: revert DOI of %s: %v", before.ID, err)
			bump(func(k *revertCounters) { k.Processed++; k.Errors++ })
			continue
		}
		// The title only goes back if the match's title is still there: one
		// edited since is someone's correction.
		if it.adoptedName != "" && it.beforeName != "" && strings.TrimSpace(before.Description) == strings.TrimSpace(it.adoptedName) {
			if err := db.UpdateDocumentFields(before.ID, map[string]string{"description": it.beforeName}); err != nil {
				logging.Errorf("backfill-metadata: revert title of %s: %v", before.ID, err)
			}
		}
		if err := db.ClearCitationIndexData(before.ID); err != nil {
			logging.Errorf("backfill-metadata: clear index data of %s: %v", before.ID, err)
			bump(func(k *revertCounters) { k.Processed++; k.Errors++ })
			continue
		}
		wrote = true

		record := before.DblpRec
		if record == "" {
			record = "its imported BibTeX entry"
		} else {
			record = "DBLP record " + record
		}
		note := fmt.Sprintf("Reverted title match → %s: the paper is matched to %s, which is authoritative; the Crossref record, references and cited-by fetched for that DOI were dropped", it.adoptedDOI, record)
		recordMetadataChange(phaseDblp, before, note, true)
		logging.Infof("backfill-metadata: doc %s: reverted title match %s", before.ID, it.adoptedDOI)
		bump(func(k *revertCounters) { k.Processed++; k.Reverted++ })
	}
	if wrote {
		workerwake.Notify()
	}
}

// ── Title search ──────────────────────────────────────────────

// titleSearchTimeout bounds one paper's title search across both sources,
// retries and rate-limit waits included.
const titleSearchTimeout = 60 * time.Second

// findDOIByTitle and storeTitleCrossrefRecord are the upstream steps,
// swappable in tests.
var (
	findDOIByTitle           = rag.LookupDOIByTitle
	adoptDOI                 = rag.AdoptDOI
	storeTitleCrossrefRecord = rag.StoreCrossrefRecord
)

// runBackfillTitle looks up, by title, every research paper that still has no
// DOI: the papers DBLP does not cover whose first page prints none. Crossref's
// reference matcher is asked first, OpenAlex second, and a hit is adopted only
// when its title, authors and year agree with the paper (see rag.FindDOIByTitle).
// An adopted DOI gets the same treatment as one read off the first page at
// ingest: the citation sources fill empty fields, and the Crossref record is
// cached. Every match is logged with its evidence and the citation fields it
// changed.
//
// A search that got an answer is stamped on the paper, matched or not, so the
// next run leaves it alone for a while; one no source answered is retried.
func runBackfillTitle() {
	docs, err := db.ListResearchPapersForTitleLookup()
	if err != nil {
		logging.Errorf("backfill-metadata: ListResearchPapersForTitleLookup: %v", err)
		backfillMetadataState.Lock()
		backfillMetadataState.title.Errors++
		backfillMetadataState.Unlock()
		return
	}
	backfillMetadataState.Lock()
	backfillMetadataState.title.Total = len(docs)
	backfillMetadataState.Unlock()
	logging.Infof("backfill-metadata: title stage starting — total=%d", len(docs))

	bump := func(f func(k *titleCounters)) {
		backfillMetadataState.Lock()
		f(&backfillMetadataState.title)
		backfillMetadataState.Unlock()
	}

	type prefs struct{ oc, crossref, oa bool }
	byUser := map[string]prefs{}
	prefsFor := func(userID string) prefs {
		if p, ok := byUser[userID]; ok {
			return p
		}
		disableOC, _, disableCrossref, disableOA, err := db.GetIntegrationPrefs(userID)
		// An unreadable preference reads as an opt-out of everything: sending a
		// title someone asked us not to send is the worse mistake.
		p := prefs{oc: !disableOC, crossref: !disableCrossref, oa: !disableOA}
		if err != nil {
			logging.Errorf("backfill-metadata: GetIntegrationPrefs(%s): %v", logsafe.User(userID), err)
			p = prefs{}
		}
		byUser[userID] = p
		return p
	}

	for i := range docs {
		if metadataJob.cancelled() {
			break
		}
		d := &docs[i]
		// The candidate query already excludes these; this catches a paper
		// matched or imported between the listing and its turn.
		if rag.HasAuthoritativeRecord(d) {
			bump(func(k *titleCounters) { k.Processed++; k.Skipped++ })
			continue
		}
		p := prefsFor(d.UserID)
		if !p.crossref && !p.oa {
			bump(func(k *titleCounters) { k.Processed++; k.Skipped++ })
			continue
		}

		before := *d
		tagged := reqlog.WithTag(context.Background(), fmt.Sprintf("backfill-metadata title doc=%s", d.ID))
		ctx, cancel := context.WithTimeout(tagged, titleSearchTimeout)
		m, ok, err := findDOIByTitle(ctx, "backfill-metadata", d.ID, rag.TitleQueryFor(d), p.crossref, p.oa)
		cancel()
		if err != nil {
			bump(func(k *titleCounters) { k.Processed++; k.Errors++ })
			continue
		}
		if err := db.MarkDOILookup(d.ID); err != nil {
			logging.Errorf("backfill-metadata: MarkDOILookup(%s): %v", d.ID, err)
		}
		if !ok {
			bump(func(k *titleCounters) { k.Processed++; k.Unmatched++ })
			continue
		}

		actx, acancel := context.WithTimeout(tagged, 2*titleSearchTimeout)
		if err := adoptDOI(actx, "backfill-metadata", d.ID, m.DOI, p.oc, p.oa); err != nil {
			acancel()
			logging.Errorf("backfill-metadata: adopt DOI %s for %s: %v", m.DOI, d.ID, err)
			bump(func(k *titleCounters) { k.Processed++; k.Errors++ })
			continue
		}
		record := false
		if p.crossref {
			record = storeTitleCrossrefRecord(actx, d.ID, m.DOI)
		}
		acancel()

		changed := recordMetadataChange(phaseTitle, &before, m.Describe(), true)
		bump(func(k *titleCounters) {
			k.Processed++
			k.Matched++
			if m.Source == "openalex" {
				k.OpenAlex++
			} else {
				k.Crossref++
			}
			if record {
				k.Records++
			}
			if changed {
				k.Changed++
			}
		})
	}
	// A new DOI and title are queued for the Qdrant payload; wake the worker.
	if docs != nil {
		workerwake.Notify()
	}
}
