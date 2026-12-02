package rag

import "strings"

// MetaHeading labels the synthetic page-1 DocItem that carries the
// boilerplate / front-matter strings the extractor stripped from the
// body (running headers, page-number footers, copyright/DOI strips,
// rotated running titles). Keeping it under a recognisable heading lets
// downstream tooling identify and treat it differently from prose
// chunks.
const MetaHeading = "Document Metadata"

// BatchResult holds the extraction result for a single PDF.
type BatchResult struct {
	// Items are the structured text items extracted from the PDF body.
	Items []DocItem
	// Page1FurnitureText contains the raw text of page 1, used as the
	// DOI fallback when the DBLP cross-check misses.
	Page1FurnitureText string
	// ArtifactCandidates are raw PDF link candidates. They are deliberately
	// separate from chunks: artifact classification must see links that the
	// retrieval extractor discards as front matter or captions.
	ArtifactCandidates []ArtifactCandidate
}

// extractPDF runs the in-process pdftotext extractor over the task's
// PDF and returns a BatchResult. Returns ErrScannedPDF when the PDF
// yields no extractable text — callers translate that into a
// user-visible failure (scanned PDFs are explicitly unsupported).
func extractPDF(t *pdfTask) (BatchResult, error) {
	var onPage func(int)
	if t.job != nil && t.meta.PageCount > 0 {
		reportStageProgress(t.job, StageExtracting, "pages", 0, t.meta.PageCount)
		onPage = func(pages int) {
			reportStageProgress(t.job, StageExtracting, "pages", pages, t.meta.PageCount)
		}
	}
	items, page1, meta, err := extractFullTextWithMeta(t.filePath, onPage)
	if err != nil {
		return BatchResult{}, err
	}
	if len(meta) > 0 {
		head := DocItem{
			Text:    strings.Join(meta, " | "),
			Page:    1,
			Heading: MetaHeading,
		}
		items = append([]DocItem{head}, items...)
	}
	artifactCandidates, artifactErr := ExtractArtifactCandidates(t.filePath)
	if artifactErr != nil {
		// Artifacts are an optional enrichment. A malformed URL stream must not
		// prevent an otherwise healthy PDF from becoming searchable.
		artifactCandidates = nil
	}
	return BatchResult{
		Items:              items,
		Page1FurnitureText: page1,
		ArtifactCandidates: artifactCandidates,
	}, nil
}
