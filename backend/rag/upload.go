package rag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/dedup"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/reqlog"
	"github.com/Jumpst3r/amberglow/backend/tracing"
	"github.com/google/uuid"
	pb "github.com/qdrant/go-client/qdrant"

	"golang.org/x/sync/errgroup"
)

// Metadata holds PDF upload metadata.
//
// The PDF bytes are not carried here: the API stores the upload (or, with
// storage off, leaves it at a stable file path) and passes only the locator,
// which keeps the queue payload small and large PDFs out of API memory.
type Metadata struct {
	DocID       string
	FileName    string
	Description string
	Authors     string
	// PublicationYear is page-provided bibliographic metadata. It avoids an
	// unnecessary inference pass for extension/Discover imports.
	PublicationYear string
	Version         string
	UserName        string
	UserID          string
	PageCount       int
	IsResearchPaper bool
	Collection      string
	CollectionID    string
	ContentHash     string
	// BlobName is the storage object name where the PDF lives, set when
	// storage is on. The worker uses it as the document's pdf_blob_name.
	BlobName string
	// Reembed indicates this job is re-embedding an existing document after a
	// Qdrant wipe. The document row in Postgres already exists and must not be
	// re-inserted; only chunk_count is refreshed. Enrichment (summary, DBLP,
	// citations, abstract) is also skipped because that data still lives in
	// Postgres.
	Reembed bool
	// AttachExisting indicates this job ingests a PDF into a document row
	// that already exists without one (a reference added by DOI, or a .bib
	// entry imported with no attachment). The row is updated rather than
	// inserted, so its cite key, edited metadata, tags, notes and collection
	// memberships carry over; DocID names that row.
	AttachExisting bool
	// InferTitle says the row's title is only a placeholder (the file name of
	// a PDF that came with no metadata, such as a standalone attachment in a
	// Zotero export). Title, authors and version are then read off the first
	// page whatever IsResearchPaper says, and the inferred is_research_paper
	// replaces the guess. With AttachExisting, the row is updated only while it
	// still carries the placeholder, so an edit made meanwhile is kept.
	InferTitle bool
	// Page1FurnitureText is the raw text of the first page as returned by
	// pdftotext, populated during extraction. Used as the source for DOI
	// extraction when the DBLP cross-check misses.
	Page1FurnitureText string
	// ReadLater, when true, marks the freshly-inserted document as belonging
	// to the user's read-later list. Used by the browser extension to support
	// one-click "save to read later".
	ReadLater bool
	// SourceURL is the page URL the PDF was imported from when the upload came
	// in via the browser extension. Empty for direct uploads.
	SourceURL string
	// WebCapture marks a job whose file is a web page's HTML, captured by the
	// browser extension, rather than a PDF. The worker turns it into a PDF
	// (package websnapshot, sandboxed, no network) before extraction and
	// stores that PDF in the HTML's place.
	WebCapture bool
	// ItemType, AccessDate, PubDate and Venue describe the work beyond its
	// title and authors: a web page saved from the browser (site, dates), or
	// a report, standard or book whose type was read off its first page. The
	// row is created with them (see storeWorkFields).
	ItemType   string
	AccessDate string
	PubDate    string
	Venue      string
	// Publisher is who issued the work (a report's institution, a standard's
	// body, a book's publisher); Number its report or standard number.
	Publisher string
	Number    string
	// Genre is a report's or thesis's own type ("Datasheet"); ISBN a book's.
	// Both are kept as work fields (CSL "genre", "ISBN").
	Genre string
	ISBN  string
	// WorkExtra holds the type's other facts the leading pages gave
	// (InferredMetadata.Extra): a chapter's book, a talk's event, a book's
	// place and edition, keyed as db.WorkFieldsByType.
	WorkExtra map[string]string
	// titleFromPages says the worker read the title, authors and version
	// off the pages (recorded as such; see markInferredSources). In-process
	// only.
	titleFromPages bool
	// WorkInference is what came of reading the leading pages for the kind
	// of work before the job was submitted (db.WorkInferenceOK, …), "" when
	// nobody tried. The worker reads them itself unless an earlier read
	// settled it (ok or unknown), so a read that failed at upload time is
	// made again here.
	WorkInference string
	// ImportedVia is the ingestion entry point ("extension" for browser
	// extension imports, "mcp" for MCP-server ingests). Empty for the
	// default upload path.
	ImportedVia string
	// FileSizeBytes is the size of the PDF this job is ingesting. The worker
	// fills it in from the file it extracted, whatever route the upload took,
	// and it is stored on the document row as the owner's storage usage.
	FileSizeBytes int64
	// StorageReservation is the key of the storage the submitting route set
	// aside for this job (db.ReserveStorage), which SubmitJob hands to the
	// job; empty when the route reserved nothing, and SubmitJob records the
	// job's footprint itself. Never stored with the job.
	StorageReservation string
	// AutoCollection asks the worker to choose an existing collection for
	// the paper (autofile), because nobody is there to choose one: a
	// quick-save from the extension, an MCP ingest, a URL import. It is
	// exclusive with Collection and CollectionID.
	AutoCollection bool
	// AutoRoute names the route that asked, for the decision record
	// ("extension", "mcp", "web", "url").
	AutoRoute string
}

// adoptInferredWork takes what the leading pages said about the kind of work
// (its type, issuer, number, date, genre and ISBN) where the job did not
// already say. A web page keeps what its capture recorded.
func (meta *Metadata) adoptInferredWork(inferred InferredMetadata) {
	if meta.ItemType != "" || inferred.ItemType == "" {
		return
	}
	meta.ItemType = inferred.ItemType
	// A typed answer settles whether the indexes are asked about it: a
	// datasheet saved from the extension is not looked up in DBLP.
	meta.IsResearchPaper = inferred.IsResearchPaper
	if meta.Publisher == "" {
		meta.Publisher = inferred.Publisher
	}
	if meta.Number == "" {
		meta.Number = inferred.Number
	}
	if meta.PubDate == "" {
		meta.PubDate = inferred.Date
	}
	if meta.Genre == "" {
		meta.Genre = inferred.Genre
	}
	if meta.ISBN == "" {
		meta.ISBN = inferred.ISBN
	}
	if meta.WorkExtra == nil {
		meta.WorkExtra = inferred.Extra
	}
	// A report or dataset fetched from the web is cited at its address, with
	// the day it was read, as a web page is. A paper is cited by its DOI.
	if !db.IsPaperItemType(meta.ItemType) && meta.AccessDate == "" && strings.HasPrefix(strings.ToLower(meta.SourceURL), "http") {
		meta.AccessDate = time.Now().UTC().Format("2006-01-02")
	}
}

// AdoptInference applies a read of the leading pages made before the job is
// submitted (an upload dialog, an MCP or URL import): the kind of work and its
// facts, and the outcome, so the worker does not read the pages again. Title,
// authors and version are the caller's to take.
func (meta *Metadata) AdoptInference(inferred InferredMetadata, err error, hasText bool) {
	meta.WorkInference = WorkInferenceOutcome(inferred, err, hasText)
	if err == nil {
		meta.adoptInferredWork(inferred)
	}
}

// WorkInferenceOutcome is what a read of the leading pages came to, as the
// work_inference column records it.
func WorkInferenceOutcome(inferred InferredMetadata, err error, hasText bool) string {
	switch {
	case !hasText:
		return db.WorkInferenceNoText
	case err != nil:
		return db.WorkInferenceFailed
	case inferred.ItemType == "":
		return db.WorkInferenceUnknown
	default:
		return db.WorkInferenceOK
	}
}

// needsWorkInference says whether the worker should read the leading pages
// for the kind of work: the job does not say it, no earlier read settled it,
// and the row is new (an existing row is typed by its source, except a
// placeholder whose title is read too). A web capture is a web page.
func (meta *Metadata) needsWorkInference() bool {
	if meta.ItemType != "" || meta.WebCapture || meta.Reembed {
		return false
	}
	if meta.WorkInference == db.WorkInferenceOK || meta.WorkInference == db.WorkInferenceUnknown || meta.WorkInference == db.WorkInferenceNoText {
		return false
	}
	return !meta.AttachExisting || meta.InferTitle
}

// needsTitleInference says whether the worker should read the title, authors
// and version off the leading pages: the job came with neither title nor
// authors (an extension save, an upload whose dialog could not read them), or
// its title is only a placeholder. Only a placeholder's are stored on an
// existing row (see ReplacePlaceholderMetadata).
func (meta *Metadata) needsTitleInference() bool {
	if meta.WebCapture || meta.Reembed {
		return false
	}
	if meta.InferTitle {
		return true
	}
	// An existing row keeps its own title; one that is a paper is still read,
	// for the DBLP lookup and the chunks' context.
	return meta.Description == "" && meta.Authors == "" && (meta.IsResearchPaper || !meta.AttachExisting)
}

// discardJobChunks deletes the points this job upserted, for a job that fails
// after the upsert without a document row taking ownership of them. Points are
// deleted by id, so chunks an earlier run of the same document left are kept.
func discardJobChunks(ctx context.Context, job *jobs.Job, docID string, points []*pb.PointStruct) {
	if err := DeleteChunksByJob(docID, points); err != nil {
		logging.Ctx(ctx).Errorf("[job %s] drop this job's chunks for %s: %v", job.ID(), docID, err)
	}
}

// MaxChunksPerDocument is the most chunks a document may have and still be
// embedded. Papers, theses and books stay well under it; a document past it,
// such as a multi-thousand-page standard, is stored without embedding
// (db.EmbeddingSkippedTooLarge).
//
// It counts chunks, not the parser's extracted items: the chunker merges
// items into 800-2,000-character chunks, so a standard with 20,000+ items
// still comes out at a few thousand chunks, which at ~350 tokens each can be
// several minutes of a provider's tokens-per-minute quota.
const MaxChunksPerDocument = 2000

// metadataInferenceTimeout bounds the worker's read of the leading pages,
// retries of a rate-limited model call included.
const metadataInferenceTimeout = 3 * time.Minute

// processIndexing runs the synchronous indexing pipeline: chunk → embed →
// upsert into Qdrant → insert document row into Postgres → fast inline
// abstract extraction. As soon as this returns successfully the document is
// searchable in Qdrant and visible in the user's library; the slow LLM-driven
// enrichment (summary, DBLP, citations) is enqueued and processed
// asynchronously by the enrichment worker.
//
// timings carries the durations of the phases before this one (queue, fetch,
// parser wait, extraction); this function adds metadata, embedding and
// indexing, and records them all with the document row.
//
// pdfPath is the on-disk location of the PDF for this job; used as a fallback
// for first-page text when meta arrived without inferred title / authors
// (extension imports queue immediately with empty fields).
func processIndexing(job *jobs.Job, docItems []DocItem, artifactCandidates []ArtifactCandidate, meta Metadata, pdfPath string, timings db.IngestTimings) error {
	usageCtx := aiusage.WithAttribution(context.Background(), meta.UserID, "ingestion_embedding", job.ID())
	// Everything this job sends to the model is the uploader's paper: the
	// chunk text going out for embedding and the first page going out for
	// metadata inference. Derived contexts below inherit the decision.
	usageCtx = tracing.WithContentConsent(usageCtx, db.TraceContentConsent(meta.UserID), meta.UserID)

	// Title/author inference runs here, not in the upload request (extension
	// imports queue with empty fields), and must finish before the DBLP and
	// citation lookups, which key off meta.Description and meta.Authors. The
	// document row and the chunks' embedding context then use the inferred
	// title rather than the file name.
	metadataStart := time.Now()
	placeholderTitle := meta.Description
	inferredTitle := false
	needTitle, needWork := meta.needsTitleInference(), meta.needsWorkInference()
	if (needTitle || needWork) && pdfPath != "" {
		ctx, cancel := context.WithTimeout(
			aiusage.WithAttribution(usageCtx, meta.UserID, "ingestion_metadata", job.ID()), metadataInferenceTimeout)
		in, err := WorkInputFromFile(ctx, pdfPath)
		if err != nil {
			logging.Ctx(usageCtx).Errorf("[job %s] leading-pages extract for inference failed: %v", job.ID(), err)
			if needWork {
				meta.WorkInference = db.WorkInferenceFailed
			}
		} else {
			inferred, infErr := InferWork(ctx, in)
			if infErr != nil {
				logging.Ctx(ctx).Errorf("[job %s] metadata inference failed: %v", job.ID(), infErr)
			} else if needTitle {
				meta.titleFromPages = true
				if inferred.Description != "" {
					meta.Description = inferred.Description
				}
				if inferred.Authors != "" {
					meta.Authors = inferred.Authors
				}
				if inferred.Version != "" && meta.Version == "" {
					meta.Version = inferred.Version
				}
				if meta.InferTitle {
					meta.IsResearchPaper = inferred.IsResearchPaper
					inferredTitle = inferred.Description != "" || inferred.Authors != ""
				}
			}
			if needWork {
				meta.AdoptInference(inferred, infErr, in.HasText())
			}
		}
		cancel()
	}
	// Auto-filing runs alongside embedding, which is the slow part of this
	// function, and is joined before the points are built: the collection id
	// has to be on the points as they are written.
	timings.MetadataMs = msSince(metadataStart)
	autoResult := startAutofile(usageCtx, job, docItems, meta, pdfPath)

	// Recursive chunking: split by paragraphs → sentences → words with overlap.
	setStage(job, StageEmbedding)
	embeddingStart := time.Now()
	chunks := RecursiveChunk(docItems)
	if len(chunks) == 0 {
		return jobs.Public("no text could be read from this PDF", nil)
	}
	// A document past the chunk limit is kept, PDF and all, but not embedded:
	// it would hold the embedding API for a long time and block every other
	// upload behind it. With no chunks, everything below runs as usual and
	// sends nothing to the model; the row records why.
	logging.Ctx(usageCtx).Infof("[job %s] %d items chunked into %d chunks", job.ID(), len(docItems), len(chunks))
	tooLarge := len(chunks) > MaxChunksPerDocument
	if tooLarge {
		logging.Ctx(usageCtx).Warnf("[job %s] %d chunks is over the %d-chunk limit; storing the document without embedding it",
			job.ID(), len(chunks), MaxChunksPerDocument)
		chunks = nil
	}
	embeddingSkipped := ""
	if tooLarge {
		embeddingSkipped = db.EmbeddingSkippedTooLarge
	}
	// Out of AI credits, the document is stored the same way, readable but
	// not yet searchable, and indexed once the credits can cover it (see
	// credits_reindex.go): refusing the paper outright would lose the
	// reader's upload over the month's answers.
	if len(chunks) > 0 && !EmbeddingsFit(usageCtx, meta.UserID, chunksEmbedBytes(chunks, meta)) {
		logging.Ctx(usageCtx).Infof("[job %s] AI credits cannot cover embedding %d chunks; storing the document to index later",
			job.ID(), len(chunks))
		chunks = nil
		embeddingSkipped = db.EmbeddingSkippedAICredits
	}
	SetChunksCount(job, len(chunks))

	// Embed chunk texts and section headings in parallel. Concurrency across
	// jobs is bounded by WORKER_PIPELINES and the embedding gate.
	//
	// Embedding inputs carry a contextual prefix (document description and
	// section heading) so the vector captures where the chunk sits; the raw
	// chunk text is kept for the BM25 sparse vectors and the payload. See
	// Anthropic, "Contextual Retrieval" (2024).
	//
	// Heading vectors (dense and sparse) exist only for chunks that carry a
	// heading; search fusion treats the absent signal as zero.
	docDesc := meta.Description
	if docDesc == "" {
		docDesc = meta.FileName
	}

	chunkTexts := make([]string, len(chunks))
	for i, c := range chunks {
		if c.Heading != "" {
			chunkTexts[i] = fmt.Sprintf("Document: %s\nSection: %s\n\n%s", docDesc, c.Heading, c.Text)
		} else {
			chunkTexts[i] = fmt.Sprintf("Document: %s\n\n%s", docDesc, c.Text)
		}
	}

	// Collect indices of chunks that have a non-empty heading; only those
	// contribute to heading-vector embedding and the heading sparse vector.
	headingIdx := make([]int, 0, len(chunks))
	headingInputs := make([]string, 0, len(chunks))
	for i, c := range chunks {
		if c.Heading != "" {
			headingIdx = append(headingIdx, i)
			headingInputs = append(headingInputs, c.Heading)
		}
	}

	var textEmbeddings, headingEmbeddingsCompact [][]float32
	var eg errgroup.Group
	eg.Go(func() error {
		var err error
		var embedded atomic.Int64
		reportStageProgress(job, StageEmbedding, "chunks", 0, len(chunkTexts))
		progressCtx := withEmbedProgress(usageCtx, func(n int) {
			reportStageProgress(job, StageEmbedding, "chunks", int(embedded.Add(int64(n))), len(chunkTexts))
		})
		textEmbeddings, err = EmbedTextsCtx(progressCtx, chunkTexts)
		if err != nil {
			return fmt.Errorf("embed chunks: %w", err)
		}
		return nil
	})
	eg.Go(func() error {
		if len(headingInputs) == 0 {
			return nil
		}
		var err error
		headingEmbeddingsCompact, err = EmbedTextsCtx(usageCtx, headingInputs)
		if err != nil {
			return fmt.Errorf("embed headings: %w", err)
		}
		return nil
	})
	if err := eg.Wait(); err != nil {
		// A refusal for an allowance that could not be read is treated
		// the same way: the document waits, and the credits sweep indexes
		// it once the allowance can be read again.
		if !errors.Is(err, aiusage.ErrAICreditsExhausted) && !errors.Is(err, aiusage.ErrAICreditsUnavailable) {
			return err
		}
		// The credits ran out partway (another job spent them meanwhile):
		// stored to index later, as above.
		logging.Ctx(usageCtx).Infof("[job %s] AI credits ran out while embedding; storing the document to index later", job.ID())
		chunks, textEmbeddings, headingEmbeddingsCompact, headingIdx = nil, nil, nil, nil
		embeddingSkipped = db.EmbeddingSkippedAICredits
		SetChunksCount(job, 0)
	}
	if embeddingSkipped != "" {
		// The upload page says why this document is not searchable yet.
		job.SetExtra("embedding_skipped", embeddingSkipped)
	}

	// Expand the compact heading embeddings back into a per-chunk slot
	// (nil for chunks without a heading).
	headingEmbeddings := make([][]float32, len(chunks))
	for j, ci := range headingIdx {
		headingEmbeddings[ci] = headingEmbeddingsCompact[j]
	}

	// Compute BM25 sparse vectors for each chunk (pure CPU, no API call).
	// Heading sparse vectors are only computed for chunks with a heading.
	type sparseEntry struct {
		Indices []uint32
		Values  []float32
	}
	sparseVectors := make([]sparseEntry, len(chunks))
	headingSparseVectors := make([]sparseEntry, len(chunks))
	for i, c := range chunks {
		sparseVectors[i].Indices, sparseVectors[i].Values = TextToSparseVector(c.Text)
		if c.Heading != "" {
			headingSparseVectors[i].Indices, headingSparseVectors[i].Values = TextToSparseVector(c.Heading)
		}
	}

	// Upsert
	timings.EmbeddingMs = msSince(embeddingStart)
	setStage(job, StageIndexing)
	indexingStart := time.Now()

	// Retrieval scoped to a collection filters on the collection id, not its
	// name: collections nest, and a name is only unique among its siblings.
	// The id has to be on the points as they are written, so the collection
	// row is resolved here rather than in the Postgres sync further down,
	// which then reuses it instead of resolving the same name twice.
	auto := autoResult.wait()
	if auto.file {
		if auto.suggestion.Shared {
			// Decide never files into a shared collection unattended; this is
			// a belt-and-braces check on that invariant.
			auto.file = false
		} else {
			meta.Collection = auto.suggestion.Path
		}
	}
	if meta.CollectionID != "" && !db.MayFileInto(meta.UserID, meta.CollectionID) {
		// The uploader has lost write access since the upload was accepted
		// (a retry, or a job that waited): the paper stays theirs, unfiled.
		logging.Ctx(usageCtx).Infof("[job %s] no longer allowed to file into collection %s; keeping the paper unfiled", job.ID(), meta.CollectionID)
		meta.CollectionID = ""
	}
	collectionID := meta.CollectionID
	if collectionID == "" && auto.file {
		collectionID = auto.suggestion.ID
	} else if collectionID == "" && meta.Collection != "" {
		id, err := db.EnsureCollection(meta.UserID, meta.Collection)
		if err != nil {
			logging.Ctx(usageCtx).Errorf("[job %s] resolve collection %q failed: %v", job.ID(), meta.Collection, err)
		} else {
			collectionID = id
		}
	}
	// The document row and the point payload carry the collection's full path,
	// not the leaf name the uploader happened to type: that text is what the
	// library filters on, so a paper filed into a sub-collection has to say
	// which one all the way up, or it drops out of every view above it.
	//
	// Only when the upload named a collection, though. An upload into a
	// collection shared with the uploader carries an id and a deliberately
	// empty name (confirmUploadHandler), because the text is read as a
	// collection in the *uploader's* own library; filling it in from the
	// owner's tree would have their library grow a mirror of it.
	collectionPath := meta.Collection
	if collectionPath != "" && collectionID != "" {
		if path, err := db.CollectionPath(collectionID); err == nil && path != "" {
			collectionPath = path
		}
	}

	points := make([]*pb.PointStruct, len(chunks))
	for i, chunk := range chunks {
		id := uuid.New().String()
		vectors := map[string]*pb.Vector{
			vecText: pb.NewVectorDense(textEmbeddings[i]),
		}
		if headingEmbeddings[i] != nil {
			vectors[vecHeading] = pb.NewVectorDense(headingEmbeddings[i])
		}
		if len(sparseVectors[i].Indices) > 0 {
			vectors[vecTextSparse] = pb.NewVectorSparse(sparseVectors[i].Indices, sparseVectors[i].Values)
		}
		if len(headingSparseVectors[i].Indices) > 0 {
			vectors[vecHeadingSparse] = pb.NewVectorSparse(headingSparseVectors[i].Indices, headingSparseVectors[i].Values)
		}
		points[i] = &pb.PointStruct{
			Id:      pb.NewIDUUID(id),
			Vectors: pb.NewVectorsMap(vectors),
			Payload: map[string]*pb.Value{
				"text":            pb.NewValueString(chunk.Text),
				"doc_id":          pb.NewValueString(meta.DocID),
				"file_name":       pb.NewValueString(meta.FileName),
				"description":     pb.NewValueString(meta.Description),
				"authors":         pb.NewValueString(meta.Authors),
				"version":         pb.NewValueString(meta.Version),
				"user_name":       pb.NewValueString(meta.UserName),
				"user_id":         pb.NewValueString(meta.UserID),
				"collection":      pb.NewValueString(collectionPath),
				"collection_id":   pb.NewValueString(collectionID),
				"collection_ids":  pb.NewValueFromList(pb.NewValueString(collectionID)),
				"chunk_index":     pb.NewValueInt(int64(i)),
				"page":            pb.NewValueInt(int64(chunk.Page)),
				"section_heading": pb.NewValueString(chunk.Heading),
			},
		}
	}

	if err := UpsertChunks(points); err != nil {
		return fmt.Errorf("upsert: %w", err)
	}

	// Re-embed mode: the document row already exists in Postgres; refresh
	// chunk_count and regenerate the AI summary against the new chunks. The
	// summary is charged to the document's owner, like its embeddings: this
	// path also indexes documents whose upload was skipped for lack of credits.
	// Re-embed is a manual admin action with a different latency profile,
	// so the summary stays inline rather than going through the async queue.
	if meta.Reembed {
		setStage(job, StageSaving)
		if meta.DocID != "" {
			if err := db.UpdateDocumentChunkCount(meta.DocID, len(chunks)); err != nil {
				logging.Ctx(usageCtx).Errorf("[job %s] reembed: update chunk_count failed: %v", job.ID(), err)
			}
			if err := db.SetDocumentEmbeddingSkipped(meta.DocID, embeddingSkipped); err != nil {
				logging.Ctx(usageCtx).Errorf("[job %s] reembed: record embedding_skipped failed: %v", job.ID(), err)
			}
			if embeddingSkipped != "" {
				return nil
			}
			summaryCtx, cancel := context.WithTimeout(
				aiusage.WithAttribution(usageCtx, meta.UserID, "maintenance_reembed", job.ID()), 120*time.Second)
			defer cancel()
			// A web page gets no summary, as in processEnrichment.
			isWeb := false
			if d, derr := db.GetDocument(meta.DocID); derr == nil && d != nil {
				isWeb = d.IsWebPage()
			}
			if !isWeb {
				var summary string
				var summaryErr error
				if meta.IsResearchPaper {
					summary, summaryErr = GenerateDocumentSummary(summaryCtx, meta.DocID, meta.UserID)
				} else {
					summary, summaryErr = GenerateGenericDocumentSummary(summaryCtx, meta.DocID, meta.UserID)
				}
				if summaryErr != nil {
					logging.Ctx(summaryCtx).Errorf("[job %s] reembed: summary generation failed for %s: %v", job.ID(), meta.DocID, summaryErr)
				} else if err := db.SetDocumentSummary(meta.DocID, summary); err != nil {
					logging.Ctx(summaryCtx).Errorf("[job %s] reembed: SetDocumentSummary failed: %v", job.ID(), err)
				}
			}

			// Regenerate the share-landing thumbnail, which also backfills one
			// for documents ingested without it. Best-effort, as on ingest.
			if err := GenerateAndStoreThumbnail(meta.DocID, pdfPath); err != nil {
				logging.Ctx(summaryCtx).Errorf("[job %s] reembed: thumbnail for %s skipped: %v", job.ID(), meta.DocID, err)
			}
			queueFigures(meta.DocID, meta.BlobName)
		}
		logging.Ctx(usageCtx).Infof("[job %s] reembed: rewrote %d chunks for doc %s", job.ID(), len(chunks), meta.DocID)
		return nil
	}

	// Insert document into Postgres only after Qdrant upsert succeeds.
	if meta.DocID != "" {
		timings.IndexingMs = msSince(indexingStart)
		// Wall clock from submission, so the gaps between phases count too.
		timings.TotalMs = msSince(job.StartedAt())

		doc := &db.Document{
			ID:              meta.DocID,
			FileName:        meta.FileName,
			Description:     meta.Description,
			Authors:         meta.Authors,
			PubYear:         meta.PublicationYear,
			Version:         meta.Version,
			UserName:        meta.UserName,
			UserID:          meta.UserID,
			PageCount:       meta.PageCount,
			IsResearchPaper: meta.IsResearchPaper,
			Collection:      collectionPath,
			ContentHash:     meta.ContentHash,
			PDFBlobName:     meta.BlobName,
			FileSizeBytes:   meta.FileSizeBytes,
			SourceURL:       meta.SourceURL,
			ImportedVia:     meta.ImportedVia,
			ChunkCount:      len(chunks),
		}
		timings.ApplyTo(doc)
		if meta.AttachExisting {
			attached, err := db.AttachDocumentPDF(meta.DocID, meta.BlobName, meta.FileName, meta.ContentHash,
				meta.PageCount, len(chunks), meta.FileSizeBytes, timings)
			if err != nil {
				discardJobChunks(usageCtx, job, meta.DocID, points)
				return fmt.Errorf("attach PDF to document: %w", err)
			}
			if !attached {
				// Another attach got there first. Its chunks are the ones the
				// row describes, so this job's points would be duplicates.
				discardJobChunks(usageCtx, job, meta.DocID, points)
				return jobs.Public("this paper already has a PDF", nil)
			}
			if embeddingSkipped != "" {
				if err := db.SetDocumentEmbeddingSkipped(meta.DocID, embeddingSkipped); err != nil {
					logging.Ctx(usageCtx).Errorf("[job %s] record embedding_skipped on %s: %v", job.ID(), meta.DocID, err)
				}
			}
			if inferredTitle {
				if err := db.ReplacePlaceholderMetadata(meta.DocID, placeholderTitle, meta.Description, meta.Authors, meta.Version, meta.IsResearchPaper); err != nil {
					logging.Ctx(usageCtx).Errorf("[job %s] store inferred metadata on %s: %v", job.ID(), meta.DocID, err)
				}
			}
			if inferredTitle || needWork {
				fillInferredWork(usageCtx, job.ID(), meta)
			}
			if !inferredTitle {
				// An existing row's title is its own unless it was a
				// placeholder the pages replaced.
				meta.titleFromPages = false
			}
			markInferredSources(usageCtx, job.ID(), meta)
			if meta.WebCapture {
				if err := db.SetDocumentPDFOrigin(meta.DocID, db.PDFOriginWebSnapshot); err != nil {
					logging.Ctx(usageCtx).Errorf("[job %s] set PDF origin on %s: %v", job.ID(), meta.DocID, err)
				}
				// A page added by its address has no site or date yet; what
				// the extension read off the page fills them, never overwrites.
				fillWebPageFacts(usageCtx, job.ID(), meta)
			}
			return finishAttach(job, docItems, meta, pdfPath)
		}
		if err := db.InsertDocument(doc); err != nil {
			// The points were upserted under fresh ids, so without a row to
			// describe them they are unreachable duplicates in every search
			// that matches the document id (and, when the row already exists,
			// a second copy of each passage).
			discardJobChunks(usageCtx, job, meta.DocID, points)
			return fmt.Errorf("insert document into DB: %w", err)
		}
		if embeddingSkipped != "" {
			if err := db.SetDocumentEmbeddingSkipped(meta.DocID, embeddingSkipped); err != nil {
				logging.Ctx(usageCtx).Errorf("[job %s] record embedding_skipped on %s: %v", job.ID(), meta.DocID, err)
			}
		}
		// A web page saved from the browser is one from the start, before
		// enrichment reads the row (it skips the summary for web pages), and
		// a report or book keeps the type its first page showed.
		storeWorkFields(usageCtx, job.ID(), meta)
		markInferredSources(usageCtx, job.ID(), meta)
		if meta.IsResearchPaper && len(artifactCandidates) > 0 {
			candidates := make([]db.DocumentArtifact, 0, len(artifactCandidates))
			for _, candidate := range artifactCandidates {
				candidates = append(candidates, db.DocumentArtifact{
					OriginalURL: candidate.OriginalURL, CanonicalURL: candidate.CanonicalURL,
					Provider: candidate.Provider, Page: candidate.Page, SectionHeading: candidate.SectionHeading,
					EvidenceText: candidate.EvidenceText, HeuristicScore: candidate.HeuristicScore,
				})
			}
			if err := db.InsertDocumentArtifactCandidates(meta.DocID, candidates); err != nil {
				logging.Ctx(usageCtx).Errorf("[job %s] store artifact candidates failed: %v", job.ID(), err)
			}
		}
		// Flip the job to "saving" only after the row is committed: the
		// frontend refetches /api/user/documents on this transition.
		setStage(job, StageSaving)
		logging.Ctx(usageCtx).Infof("[job %s] inserted document %s into DB (blob=%v)", job.ID(), meta.DocID, meta.BlobName != "")
		logging.Ctx(usageCtx).Infof("[job %s] timings: total=%dms queue=%d fetch=%d parser_wait=%d extraction=%d metadata=%d embedding=%d indexing=%d",
			job.ID(), timings.TotalMs, timings.QueueMs, timings.FetchMs, timings.ParserWaitMs, timings.ExtractionMs,
			timings.MetadataMs, timings.EmbeddingMs, timings.IndexingMs)

		// Best-effort: render a small first-page preview for the public share
		// landing page. Never fails the ingest: the share page falls back to a
		// metadata facsimile when no thumbnail exists.
		if err := GenerateAndStoreThumbnail(meta.DocID, pdfPath); err != nil {
			logging.Ctx(usageCtx).Errorf("[job %s] thumbnail for %s skipped: %v", job.ID(), meta.DocID, err)
		}
		queueFigures(meta.DocID, meta.BlobName)

		if meta.ReadLater {
			if err := db.SetReadLater(meta.DocID, meta.UserID, true); err != nil {
				logging.Ctx(usageCtx).Errorf("[job %s] failed to set read_later on %s: %v", job.ID(), meta.DocID, err)
			}
		}

		// Sync collection_id on the new document.
		if meta.CollectionID != "" {
			// Shared collection: access checked again above, at filing time.
			_ = db.SyncDocumentCollectionID(meta.DocID, meta.CollectionID)
			// Log activity for the shared collection.
			docName := meta.Description
			if docName == "" {
				docName = meta.FileName
			}
			_ = db.InsertActivity(meta.CollectionID, meta.UserID, meta.UserName, "", "document_added", map[string]any{
				"document_id":   meta.DocID,
				"document_name": docName,
			})
		} else if collectionID != "" {
			_ = db.SyncDocumentCollectionID(meta.DocID, collectionID)
		}
		recordAutofile(job, meta, auto, collectionPath)

		// Abstract extraction is pure text parsing (no LLM) and the UI relies
		// on the abstract being available immediately, so it stays inline.
		if meta.IsResearchPaper {
			if abstract := ExtractAbstract(docItems); abstract != "" {
				if err := db.SetDocumentAbstract(meta.DocID, abstract); err != nil {
					logging.Ctx(usageCtx).Errorf("[job %s] store abstract failed: %v", job.ID(), err)
				}
			}
		}

		// Hand off the slow enrichment phase (summary, DBLP, citations) to
		// the async enrichment_queue. The user-visible job completes as soon
		// as we return from here.
		if err := db.EnqueueEnrichment(job.ID(), meta.DocID, meta.UserID, meta.IsResearchPaper, meta.Page1FurnitureText); err != nil {
			logging.Ctx(usageCtx).Errorf("[job %s] enqueue enrichment failed: %v", job.ID(), err)
		}
	}

	return nil
}

// processEnrichment runs the slow, LLM-driven enrichment phase asynchronously
// after the document is already searchable. Errors are logged but never
// propagated as a failed job: by this point the document is live.
func processEnrichment(jobID, docID, userID string, isResearchPaper bool, page1Text string) {
	if docID == "" {
		return
	}

	doc, err := db.GetDocument(docID)
	if err != nil || doc == nil {
		logging.Errorf("[enrich %s] doc %s not found: %v", jobID, docID, err)
		return
	}

	// Tag the context so the citation sources log the exact URLs this paper's
	// enrichment costs, the same way the manual refetch does. Only the
	// OpenCitations and OpenAlex clients consult the tag, so the summary and
	// DBLP work below is unaffected.
	tagged := reqlog.WithTag(context.Background(), fmt.Sprintf("enrich %s doc=%s", jobID, docID))
	usageCtx := aiusage.WithAttribution(tagged, userID, "ingestion_summary", jobID)
	usageCtx = tracing.WithContentConsent(usageCtx, db.TraceContentConsent(userID), userID)
	ctx, cancel := context.WithTimeout(usageCtx, 120*time.Second)
	defer cancel()

	var wg sync.WaitGroup

	// Summary generation (all document types but web pages). It reads the
	// document's chunks, so a document stored without embedding has nothing
	// to summarise. A web page is read for what it says, not digested: the
	// summary is written for papers, and a page is short enough to open.
	if doc.EmbeddingSkipped == "" && !doc.IsWebPage() {
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "rag.processEnrichment")
			defer wg.Done()
			var summary string
			var sumErr error
			if isResearchPaper {
				summary, sumErr = GenerateDocumentSummary(ctx, docID, userID)
			} else {
				summary, sumErr = GenerateGenericDocumentSummary(ctx, docID, userID)
			}
			if sumErr != nil {
				logging.Ctx(ctx).Errorf("[enrich %s] summary generation failed: %v", jobID, sumErr)
				return
			}
			if err := db.SetDocumentSummary(docID, summary); err != nil {
				logging.Ctx(ctx).Errorf("[enrich %s] store summary failed: %v", jobID, err)
			}
			// Extract and store sample questions from the summary.
			if questions := ExtractSampleQuestions(summary); len(questions) > 0 {
				if qJSON, err := json.Marshal(questions); err == nil {
					if err := db.SetDocumentSampleQuestions(docID, string(qJSON)); err != nil {
						logging.Ctx(ctx).Errorf("[enrich %s] store sample questions failed: %v", jobID, err)
					}
				}
			}
		}()
	}

	// A work that is not a paper (a report, standard or book) is not looked up
	// in DBLP or the citation indexes, but an identifier it carries (a DOI on
	// its pages, an RFC number, an ISBN) has a Crossref record worth more
	// than what was read off its pages.
	if !isResearchPaper && !doc.IsWebPage() {
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "rag.processEnrichment")
			defer wg.Done()
			_, _, disableCrossref, _, prefErr := db.GetIntegrationPrefs(userID)
			if prefErr != nil {
				logging.Ctx(ctx).Errorf("[enrich %s] integration prefs lookup failed: %v", jobID, prefErr)
			}
			if disableCrossref {
				return
			}
			crCtx, crCancel := context.WithTimeout(ctx, 45*time.Second)
			defer crCancel()
			EnrichWorkFromIdentifiers(crCtx, jobID, docID, page1Text)
		}()
	}

	// DBLP cross-check + citation extraction (research papers only).
	if isResearchPaper {
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "rag.processEnrichment")
			defer wg.Done()

			disableOC, disableDBLP, disableCrossref, disableOA, prefErr := db.GetIntegrationPrefs(userID)
			if prefErr != nil {
				logging.Ctx(ctx).Errorf("[enrich %s] integration prefs lookup failed: %v", jobID, prefErr)
			}
			useOC, useOA := !disableOC, !disableOA

			// Cross-check on DBLP and fetch bibtex metadata (venue, year, DOI, etc.)
			// before citation extraction, so the DOI is available to the citation
			// sources.
			var doi string
			var dblpKey string
			if !disableDBLP {
				dblpKey = CrossCheckDocument(doc.Description, doc.Authors)
			}
			if dblpKey != "" {
				if err := db.SetDocumentDblpRec(docID, dblpKey); err != nil {
					logging.Ctx(ctx).Errorf("[enrich %s] set document dblp_rec failed: %v", jobID, err)
				} else {
					logging.Ctx(ctx).Infof("[enrich %s] document dblp_rec: %s", jobID, dblpKey)
					StoreDblpBibtexMeta(docID, dblpKey)
					if d, err := db.GetDocument(docID); err == nil && d.DOI != "" {
						doi = d.DOI
					}
				}
			} else if doc.DOI != "" {
				// No DBLP match, but the row already carries a DOI from a
				// .bib entry, or from a reference added by DOI before its PDF
				// was attached. That DOI was chosen deliberately; a DOI read
				// off the first page may be a cited work's or the preprint's.
				doi = doc.DOI
			} else {
				// No DBLP match: take the DOI from the page-1 text the
				// extractor already returned.
				extracted := ExtractDOIFromText(page1Text)
				if extracted != "" {
					dumpFirstPageText(jobID, page1Text)
					logging.Ctx(ctx).Infof("[enrich %s] extracted DOI from first page: %s", jobID, extracted)
					// With no DBLP record, the citation sources are the only
					// bibliographic metadata this paper will get.
					if err := AdoptDOI(ctx, jobID, docID, extracted, useOC, useOA); err != nil {
						logging.Ctx(ctx).Errorf("[enrich %s] set DOI failed: %v", jobID, err)
					} else {
						doi = extracted
					}
				} else if !disableCrossref || useOA {
					// No DBLP record and no DOI on the page: a paper outside
					// computer science, a scan, a cover sheet. Look the
					// paper up by its title instead, and take a hit only when it
					// verifiably is this paper.
					doi = findAndAdoptDOIByTitle(ctx, jobID, docID, page1Text, !disableCrossref, useOC, useOA)
				}
			}

			// Crossref's record for the DOI completes what DBLP or the citation
			// sources left out (full date, ISSN, publisher, and for papers DBLP
			// does not cover, the names), and is cached for citations.
			if doi != "" && !disableCrossref {
				crCtx, crCancel := context.WithTimeout(ctx, 20*time.Second)
				if StoreCrossrefRecord(crCtx, docID, doi) {
					logging.Ctx(ctx).Infof("[enrich %s] stored Crossref record for %s", jobID, doi)
				}
				crCancel()
			}

			// Classify after DBLP/DOI enrichment so the model receives the
			// strongest available identity for deciding whether a repository is
			// truly an artifact of this paper rather than a cited dependency.
			if classifiedDoc, getErr := db.GetDocument(docID); getErr == nil && classifiedDoc != nil {
				classifyPendingDocumentArtifacts(ctx, classifiedDoc)
				if err := db.SetDocumentArtifactScanned(docID); err != nil {
					logging.Ctx(ctx).Errorf("[enrich %s] mark artifact scan complete: %v", jobID, err)
				}
			}

			// References come from OpenCitations and OpenAlex together, so the
			// pass runs whenever either source is still enabled.
			if useOC || useOA {
				if err := ExtractAndStoreCitations(ctx, docID, userID, doi, useOC, useOA); err != nil {
					logging.Ctx(ctx).Errorf("[enrich %s] citation extraction failed: %v", jobID, err)
				}
			}
		}()
	}

	wg.Wait()

	// Whatever the enrichment found, the paper ends up with structured
	// creators: from the DBLP record if it matched one, and otherwise parsed
	// from the author string. Runs after the wait so it sees the final names.
	ensureCreators(jobID, docID)

	flagPossibleDuplicate(jobID, docID, userID)
}

// applyPaperFacts writes the bibliographic metadata the citation sources
// resolved for a freshly ingested paper.
//
// The title is replaced whenever a source has one: a title parsed out of a PDF's
// first page routinely picks up a running header or a line of the abstract, and
// an indexed record is more trustworthy than that guess. Every other field is
// only filled in when the document has nothing, so a value already established
// by the extractor or an earlier pass is never overwritten, except a year read
// off the pages (see replaceWeakYear).
func applyPaperFacts(jobID, docID string, facts PaperFacts) {
	if facts.Empty() {
		return
	}
	doc, err := db.GetDocument(docID)
	if err != nil || doc == nil {
		logging.Errorf("[enrich %s] reload doc %s for metadata fill: %v", jobID, docID, err)
		return
	}

	fields := map[string]string{}
	if facts.Title != "" {
		fields["description"] = facts.Title
	}
	// An abbreviated list ("Rosinol et al.") is a placeholder for the full
	// one, so it is filled in the same way an empty one is.
	_, abbreviated := bibgen.StripEtAl(doc.Authors)
	if facts.Authors != "" && (doc.Authors == "" || abbreviated) {
		fields["authors"] = facts.Authors
	}
	if facts.PubYear != "" && doc.PubYear == "" {
		fields["pub_year"] = facts.PubYear
	}
	if facts.Venue != "" && doc.Venue == "" {
		fields["venue"] = facts.Venue
	}
	if facts.Abstract != "" && doc.Abstract == "" {
		fields["abstract"] = facts.Abstract
	}
	// A year already there is replaced only when it is the weaker one: read
	// off the pages, or later than the venue's (see replaceWeakYear). Run
	// last, so it sees the venue this pass fills in.
	if facts.PubYear != "" && doc.PubYear != "" {
		defer replaceWeakYear(context.Background(), "enrich "+jobID, docID, facts.PubYear, "", db.FieldSourceIndex)
	}
	if len(fields) == 0 {
		return
	}

	if err := db.UpdateDocumentFields(docID, fields); err != nil {
		logging.Errorf("[enrich %s] metadata fill from citation sources failed: %v", jobID, err)
		return
	}
	logging.Infof("[enrich %s] filled %d field(s) from the citation sources for doc %s", jobID, len(fields), docID)

	// An author list this pass supplied came from OpenAlex, so record that
	// rather than letting the generic fallback below claim the string was
	// always there. The names still go through the parse: OpenAlex returns
	// display names, not split ones.
	if v := fields["authors"]; v != "" {
		storeParsedCreators(jobID, docID, v, db.CreatorSourceOpenAlex)
	}
}

// ensureCreators gives a document structured creators when nothing upstream
// named them exactly.
//
// A paper DBLP matched already has creator rows straight from the record. One
// it did not gets them parsed from the display string, stored so they can be
// corrected in the detail pane and replaced wholesale by a later match.
func ensureCreators(jobID, docID string) {
	doc, err := db.GetDocument(docID)
	if err != nil || doc == nil {
		return
	}
	storeParsedCreators(jobID, docID, doc.Authors, db.CreatorSourceParsed)
}

// storeParsedCreators stores creator rows parsed out of an author string.
//
// It never overwrites: a document that already has creators has them from a
// source that knows more than this one does.
func storeParsedCreators(jobID, docID, authors, source string) {
	if strings.TrimSpace(authors) == "" {
		return
	}
	if n, err := db.CountCreators(docID); err != nil || n > 0 {
		return
	}
	creators := bibgen.CreatorsFromAuthorString(authors, source)
	if len(creators) == 0 {
		return
	}
	if _, err := db.ReplaceCreatorsFromSource(docID, creators, source); err != nil {
		logging.Errorf("[enrich %s] store parsed creators for doc %s: %v", jobID, docID, err)
	}
}

// flagPossibleDuplicate re-checks a freshly ingested document against the rest
// of the user's library now that its title and DOI are known.
//
// Upload, URL import and the browser extension only have the PDF bytes when
// the document is staged, so they can match on content hash alone. By this
// point enrichment has resolved the bibliographic metadata, which is what
// catches the publisher PDF and the preprint of the same paper.
//
// The flag is advisory: nothing is deleted and the owner can dismiss it.
func flagPossibleDuplicate(jobID, docID, userID string) {
	doc, err := db.GetDocument(docID)
	if err != nil {
		logging.Errorf("[enrich %s] duplicate check: load document failed: %v", jobID, err)
		return
	}
	// No content hash here: the staging step already rejected exact-byte
	// duplicates, so this pass is only about the DOI and title signals.
	dup, match, err := dedup.IsDuplicate(dedup.Candidate{
		DOI:       doc.DOI,
		Title:     doc.Description,
		Authors:   dedup.SplitAuthors(doc.Authors),
		ExcludeID: docID,
	}, userID)
	if err != nil {
		logging.Errorf("[enrich %s] duplicate check failed: %v", jobID, err)
		return
	}
	if !dup {
		return
	}
	if err := db.SetPossibleDuplicate(docID, match.DocumentID, match.Signal); err != nil {
		logging.Errorf("[enrich %s] recording duplicate flag failed: %v", jobID, err)
		return
	}
	logging.Infof("[enrich %s] flagged doc %s as a possible duplicate of %s (matched on %s)",
		jobID, docID, match.DocumentID, match.Signal)
}

// chunksEmbedBytes is about how many bytes embedding chunks sends: each
// chunk's text with its document and section prefix, and each heading once
// more on its own.
func chunksEmbedBytes(chunks []Chunk, meta Metadata) int {
	prefix := len(meta.Description) + len(meta.FileName) + 32
	n := 0
	for _, c := range chunks {
		n += prefix + len(c.Text) + 2*len(c.Heading)
	}
	return n
}
