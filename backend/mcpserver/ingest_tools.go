package mcpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/dedup"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/pdfinspect"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// maxUploadBytes bounds upload_document. The PDF travels base64-encoded inside
// one JSON-RPC message, a third larger than the file, and the whole message
// is held in memory; a URL is the way to ingest anything bigger.
const maxUploadBytes = 40 << 20 // 40 MB decoded

// MaxRequestBytes caps one MCP HTTP request body: the base64 of the largest
// upload_document file, plus room for the JSON-RPC envelope and the other
// arguments. The API refuses a larger body before reading it.
const MaxRequestBytes = (maxUploadBytes+2)/3*4 + 1<<20

// ingestOptions are the arguments both ingest tools share.
type ingestOptions struct {
	FileName       string
	Collection     string
	AutoCollection bool
	Description    string
	Authors        string
	Version        string
	AllowDuplicate bool
	SourceURL      string
}

// stagedPDF is a PDF written to a temp file and hashed, ready to ingest.
type stagedPDF struct {
	path string
	size int64
	hash string
}

func (p *stagedPDF) discard() { os.Remove(p.path) }

// stagePDF copies r into a temp file, hashing it in the same pass and
// refusing anything over max bytes or that is not a PDF.
func stagePDF(r io.Reader, max int64) (*stagedPDF, string) {
	uploadDir := filepath.Join(os.TempDir(), "techno-rag-uploads")
	staging.EnsureDir(uploadDir)
	path := filepath.Join(uploadDir, uuid.New().String()+".pdf")
	f, err := os.Create(path)
	if err != nil {
		return nil, "failed to create temp file"
	}
	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(r, max+1))
	f.Close()
	if err != nil {
		os.Remove(path)
		return nil, "failed to save PDF"
	}
	if n > max {
		os.Remove(path)
		return nil, fmt.Sprintf("PDF exceeds maximum allowed size (%d MB)", max>>20)
	}
	if !looksLikePDF(path) {
		os.Remove(path)
		return nil, "the content is not a PDF (it does not start with %PDF-)"
	}
	return &stagedPDF{path: path, size: n, hash: hex.EncodeToString(hasher.Sum(nil))}, ""
}

// looksLikePDF checks for the %PDF- header. The spec allows junk before it,
// so the first kilobyte is searched rather than only the first bytes.
func looksLikePDF(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 1024)
	n, _ := io.ReadFull(f, head)
	return bytes.Contains(head[:n], []byte("%PDF-"))
}

// ── upload_document ─────────────────────────────────────────────────────

type uploadDocumentArgs struct {
	ContentBase64  string `json:"content_base64" jsonschema:"the PDF file's bytes, base64-encoded (standard alphabet; a data:application/pdf;base64, prefix is accepted). At most 40 MB once decoded"`
	FileName       string `json:"file_name" jsonschema:"name for the document, e.g. 'paper.pdf'"`
	SourceURL      string `json:"source_url,omitempty" jsonschema:"optional — where the PDF came from, recorded on the document"`
	Collection     string `json:"collection,omitempty" jsonschema:"optional collection path to file the document into, e.g. 'Thesis/Related Work'; missing levels are created"`
	AutoCollection bool   `json:"auto_collection,omitempty" jsonschema:"optional — when true and no collection is given, file into the best-fitting existing collection, if one fits clearly"`
	Description    string `json:"description,omitempty" jsonschema:"optional title/description, auto-extracted if empty"`
	Authors        string `json:"authors,omitempty" jsonschema:"optional comma-separated authors, auto-extracted if empty"`
	Version        string `json:"version,omitempty" jsonschema:"optional version string, auto-extracted if empty"`
	AllowDuplicate bool   `json:"allow_duplicate,omitempty" jsonschema:"set true to ingest even when the paper is already in the library"`
}

func registerUploadDocument(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "upload_document",
		Description: "Upload and index a PDF you already have, sent as base64 bytes. This server does not download papers on an agent's behalf: fetch the PDF yourself and send its bytes here. " +
			"Metadata is auto-extracted, duplicates are skipped unless allow_duplicate is set, and processing is asynchronous — pass the returned job ID to get_job_status.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args uploadDocumentArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		if strings.TrimSpace(args.FileName) == "" || args.ContentBase64 == "" {
			return errResult("content_base64 and file_name are required"), nil, nil
		}
		encoded := args.ContentBase64
		if i := strings.Index(encoded, ";base64,"); i >= 0 && strings.HasPrefix(encoded, "data:") {
			encoded = encoded[i+len(";base64,"):]
		}
		// Whitespace is common in pasted base64 and meaningless to it. Only
		// copied when present: this string can be 50 MB.
		if strings.ContainsAny(encoded, "\n\r \t") {
			encoded = strings.Map(func(r rune) rune {
				if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
					return -1
				}
				return r
			}, encoded)
		}
		if int64(base64.StdEncoding.DecodedLen(len(encoded))) > maxUploadBytes+3 {
			return errResult(fmt.Sprintf("the PDF is larger than %d MB; split it or upload it through the web app instead", maxUploadBytes>>20)), nil, nil
		}
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			if raw, err = base64.RawStdEncoding.DecodeString(encoded); err != nil {
				return errResult("content_base64 is not valid base64"), nil, nil
			}
		}
		pdf, msg := stagePDF(bytes.NewReader(raw), maxUploadBytes)
		if pdf == nil {
			return errResult(msg), nil, nil
		}
		return ingestStaged(ctx, user.Email, user.Name, pdf, ingestOptions{
			FileName: args.FileName, Collection: args.Collection, AutoCollection: args.AutoCollection,
			Description: args.Description, Authors: args.Authors, Version: args.Version,
			AllowDuplicate: args.AllowDuplicate, SourceURL: strings.TrimSpace(args.SourceURL),
		}), nil, nil
	})
}

// arxivIDRe pulls an arXiv identifier out of an abs/pdf URL, so a preprint can
// be matched by the DOI arXiv registers for it (10.48550/arXiv.<id>).
var arxivIDRe = regexp.MustCompile(`arxiv\.org/(?:abs|pdf)/(\d{4}\.\d{4,5})(?:v\d+)?`)

func arxivDOI(sourceURL string) string {
	if m := arxivIDRe.FindStringSubmatch(sourceURL); m != nil {
		return "10.48550/arXiv." + m[1]
	}
	return ""
}

// ingestStaged runs a staged PDF through the shared ingestion path: storage
// quota, duplicate detection, metadata inference, blob staging and the job
// queue. It owns pdf from here on and removes it unless the job takes it.
func ingestStaged(ctx context.Context, userEmail, userName string, pdf *stagedPDF, opt ingestOptions) *mcp.CallToolResult {
	// An agent filling a library is exactly the case the per-account storage
	// limit exists for, so it applies here as it does to an upload — and says
	// how much room is left, so the agent can stop rather than retry. The
	// room is set aside until the job takes it over, so parallel calls cannot
	// all fit into it; a reservation that cannot be written refuses the
	// ingest, since an agent ingesting in a loop is exactly who would fill
	// storage while the quota cannot be read.
	reservation := "mcp-ingest:" + uuid.NewString()
	if err := db.ReserveStorage(ctx, db.Reservation{
		Key: reservation, UserID: userEmail, Bytes: pdf.size, Documents: 1, TTL: db.IngestReservationTTL,
	}); err != nil {
		pdf.discard()
		var limitErr *db.StorageLimitError
		if errors.As(err, &limitErr) {
			return errResult(fmt.Sprintf("%s. Empty the trash or remove papers to free space, then try again.", limitErr.Error()))
		}
		logging.Ctx(ctx).Errorf("mcp ingest: storage reservation: %v", err)
		return errResult("storage quota cannot be verified right now; try again shortly")
	}
	submitted := false
	defer func() {
		if !submitted {
			_ = db.ReleaseStorageReservation(reservation)
		}
	}()

	// First pass on what is known before reading the PDF: the exact bytes,
	// the DOI an arXiv URL implies, and whatever title the agent passed.
	doi := arxivDOI(opt.SourceURL)
	if r := duplicateResult(ctx, userEmail, opt, dedup.Candidate{
		DOI: doi, Title: opt.Description, Authors: dedup.SplitAuthors(opt.Authors), ContentHash: pdf.hash,
	}); r != nil {
		pdf.discard()
		return r
	}

	// Page count and first page come from the ingestion worker, which runs
	// the parsers. Without it the upload still goes ahead: the worker counts
	// the pages, and the metadata stays as the agent supplied it.
	inspected, inspectErr := pdfinspect.Inspect(ctx, pdf.path, rag.InferencePages, pdfinspect.WithLastPage(), pdfinspect.ForAccount(userEmail))
	if inspectErr != nil {
		logging.Ctx(ctx).Errorf("[mcp ingest] inspect PDF: %v", inspectErr)
	}

	// What the agent left out is read off the leading pages, along with the
	// kind of work. When the agent gave everything, the worker reads the
	// kind of work itself.
	desc, authors, version := opt.Description, opt.Authors, opt.Version
	isResearchPaper := false
	var inferred rag.InferredMetadata
	var inferErr error
	var hasText, inferredHere bool
	if (desc == "" || authors == "" || version == "") && inspectErr == nil && inspected.TextErr() == nil {
		usageCtx := aiusage.WithAttribution(ctx, userEmail, "ingestion_metadata", "")
		usageCtx = tracing.WithContentConsent(usageCtx, db.TraceContentConsent(userEmail), userEmail)
		inferCtx, cancel := context.WithTimeout(usageCtx, 240*time.Second)
		defer cancel()
		in := rag.WorkInputFromInspection(inspected.Text, inspected.Info, inspected.LastPage, inspected.PageCount)
		inferred, inferErr = rag.InferWork(inferCtx, in)
		hasText, inferredHere = in.HasText(), true
		if inferErr == nil {
			isResearchPaper = inferred.IsResearchPaper
			if desc == "" {
				desc = inferred.Description
			}
			if authors == "" {
				authors = inferred.Authors
			}
			if version == "" {
				version = inferred.Version
			}
		} else {
			logging.Ctx(ctx).Errorf("[mcp ingest] metadata inference failed: %v", inferErr)
		}
	} else if inspectErr == nil && inspected.TextErr() != nil {
		logging.Ctx(ctx).Errorf("[mcp ingest] text extraction failed: %v", inspected.TextErr())
	}

	// Second pass now the title and authors are known: this is what catches
	// the preprint of a paper whose publisher PDF is already in the library,
	// which share neither bytes nor (usually) a DOI.
	if desc != opt.Description || authors != opt.Authors {
		if r := duplicateResult(ctx, userEmail, opt, dedup.Candidate{
			Title: desc, Authors: dedup.SplitAuthors(authors),
		}); r != nil {
			pdf.discard()
			return r
		}
	}

	pageCount := inspected.PageCount
	newDocID := uuid.New().String()
	blobName := ""
	if blob.Enabled() {
		blobName = blob.BlobName(newDocID)
		if err := blob.UploadFromFile(blobName, pdf.path); err != nil {
			logging.Ctx(ctx).Warnf("[mcp ingest] blob upload failed for doc %s: %v; falling back to file_path", newDocID, err)
			blobName = ""
		}
	}

	meta := rag.Metadata{
		DocID:           newDocID,
		FileName:        opt.FileName,
		Description:     desc,
		Authors:         authors,
		Version:         version,
		Collection:      opt.Collection,
		UserName:        userName,
		UserID:          userEmail,
		PageCount:       pageCount,
		IsResearchPaper: isResearchPaper,
		ContentHash:     pdf.hash,
		BlobName:        blobName,
		SourceURL:       opt.SourceURL,
		ImportedVia:     "mcp",
		AutoCollection:  opt.AutoCollection && strings.TrimSpace(opt.Collection) == "",
		AutoRoute:       "mcp",

		StorageReservation: reservation,
	}
	if inferredHere {
		meta.AdoptInference(inferred, inferErr, hasText)
	}

	jobID, err := rag.SubmitJob(pdf.path, meta)
	if err != nil {
		pdf.discard()
		logging.Ctx(ctx).Errorf("[mcp ingest] submit job: %v", err)
		return errResult("failed to create the processing job; try again shortly")
	}
	submitted = true
	logging.Ctx(ctx).Infof("[mcp ingest] enqueued job %s for %q (doc_id=%s, user=%s)", jobID, logsafe.Ref(opt.FileName), newDocID, logsafe.User(userEmail))

	return textResult(fmt.Sprintf(
		"Document ingestion started.\nJob ID: %s\nDocument ID: %s\nFile: %s\nPages: %d\nMetadata: description=%q, authors=%q, version=%q\nCall get_job_status with the job ID to follow it; it is searchable once the stage is \"done\".",
		jobID, newDocID, opt.FileName, pageCount, desc, authors, version,
	))
}

// duplicateResult returns the "already in your library" result when c
// matches a document, or nil to carry on. Detection failures never block an
// ingest: a missed duplicate is flagged by the post-ingestion check anyway.
func duplicateResult(ctx context.Context, userEmail string, opt ingestOptions, c dedup.Candidate) *mcp.CallToolResult {
	if opt.AllowDuplicate {
		return nil
	}
	dup, match, err := dedup.IsDuplicate(c, userEmail)
	if err != nil {
		logging.Ctx(ctx).Errorf("mcp ingest: dedup error: %v", err)
		return nil
	}
	if !dup {
		return nil
	}
	title := match.Description
	if title == "" {
		title = match.FileName
	}
	return textResult(fmt.Sprintf(
		"This paper is already in your library as %q (document ID %s, matched on %s) — skipped ingestion. Pass allow_duplicate=true to ingest it anyway.",
		title, match.DocumentID, signalLabel(match.Signal),
	))
}

func signalLabel(signal string) string {
	switch signal {
	case dedup.SignalContentHash:
		return "identical file"
	case dedup.SignalDOI:
		return "DOI"
	case dedup.SignalTitleAuthor:
		return "title and first author"
	}
	return signal
}

// ── get_job_status ──────────────────────────────────────────────────────

type getJobStatusArgs struct {
	JobID string `json:"job_id,omitempty" jsonschema:"the job ID upload_document returned; omit to list your recent ingestion jobs"`
}

func registerGetJobStatus(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_job_status",
		Description: "Check on a document ingestion started by upload_document: its stage (queued, extracting, embedding, indexing, saving, done, failed), the error if it failed, and the document it produced. " +
			"Omit job_id to list your 10 most recent ingestion jobs. Processing usually takes one to a few minutes; poll no more than every 30 seconds.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args getJobStatusArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		id := strings.TrimSpace(args.JobID)
		if id == "" {
			jobsList, err := rag.ListPDFJobsForUser(user.Email, 10)
			if err != nil {
				logging.Ctx(ctx).Errorf("mcp get_job_status: list: %v", err)
				return errResult("failed to list jobs"), nil, nil
			}
			if len(jobsList) == 0 {
				return textResult("You have no recent ingestion jobs."), nil, nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "%d recent ingestion job(s), newest first:\n\n", len(jobsList))
			for i, j := range jobsList {
				fmt.Fprintf(&b, "%d. ", i+1)
				writeJob(&b, j)
			}
			return textResult(b.String()), nil, nil
		}
		if !looksLikeUUID(id) {
			return errResult("job_id must be the ID upload_document returned"), nil, nil
		}
		j, err := rag.GetPDFJobForUser(id, user.Email)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp get_job_status: %v", err)
			return errResult("failed to load the job"), nil, nil
		}
		if j == nil {
			return errResult(fmt.Sprintf("no ingestion job %s in your account (finished jobs are kept for a while, then cleaned up)", id)), nil, nil
		}
		var b strings.Builder
		writeJob(&b, *j)
		return textResult(b.String()), nil, nil
	})
}

func writeJob(b *strings.Builder, j rag.Job) {
	fmt.Fprintf(b, "%s — stage: %s\n", j.FileName, j.Stage)
	fmt.Fprintf(b, "   job_id: %s | started: %s\n", j.ID, j.CreatedAt.Format(time.RFC3339))
	if j.DocID != "" {
		fmt.Fprintf(b, "   document_id: %s\n", j.DocID)
	}
	if j.Description != "" {
		fmt.Fprintf(b, "   title: %s\n", j.Description)
	}
	if j.ChunksCount > 0 {
		fmt.Fprintf(b, "   chunks: %d\n", j.ChunksCount)
	}
	if j.AutoFile != nil && j.AutoFile.Path != "" {
		fmt.Fprintf(b, "   auto-filing: %s into %q\n", j.AutoFile.Status, j.AutoFile.Path)
	}
	if j.Error != "" {
		fmt.Fprintf(b, "   error: %s\n", j.Error)
	}
	switch j.Stage {
	case rag.StageDone:
		b.WriteString("   The document is indexed and searchable.\n")
	case rag.StageFailed:
		b.WriteString("   Ingestion failed; the document was not added.\n")
	}
	b.WriteByte('\n')
}
