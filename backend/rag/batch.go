package rag

import "strings"

// MetaHeading labels the synthetic page-1 DocItem that carries the
// boilerplate and front-matter strings stripped from the body, so it can be
// told apart from prose chunks.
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

// extractPDF extracts the task's PDF. Returns ErrScannedPDF when the PDF
// yields no extractable text.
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
