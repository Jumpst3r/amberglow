package db

import "strings"

// DocumentArtifact is an open-source artifact candidate discovered in a PDF.
// Candidates stay private until the classifier marks them accepted.
type DocumentArtifact struct {
	ID             int64   `json:"id"`
	DocumentID     string  `json:"document_id"`
	OriginalURL    string  `json:"url"`
	CanonicalURL   string  `json:"canonical_url"`
	Provider       string  `json:"provider"`
	ArtifactType   string  `json:"artifact_type"`
	Page           int     `json:"page"`
	SectionHeading string  `json:"section_heading"`
	EvidenceText   string  `json:"evidence_text"`
	HeuristicScore int     `json:"-"`
	Status         string  `json:"-"`
	Confidence     float64 `json:"confidence"`
}

// InsertDocumentArtifactCandidates persists extraction output after the parent
// document exists. A re-run of ingestion never duplicates a URL, while still
// refreshing the user-facing URL for existing rows. Classifier decisions and
// evidence on an existing row are deliberately preserved.
func InsertDocumentArtifactCandidates(docID string, artifacts []DocumentArtifact) error {
	for _, a := range artifacts {
		if strings.TrimSpace(a.CanonicalURL) == "" {
			continue
		}
		_, err := DB.Exec(`
			INSERT INTO document_artifacts
				(document_id, original_url, canonical_url, provider, page, section_heading, evidence_text, heuristic_score)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (document_id, canonical_url) DO UPDATE SET
				original_url = EXCLUDED.original_url,
				updated_at = NOW()
		`, docID, a.OriginalURL, a.CanonicalURL, a.Provider, a.Page, a.SectionHeading, a.EvidenceText, a.HeuristicScore)
		if err != nil {
			return err
		}
	}
	return nil
}

// ListPendingDocumentArtifacts returns the bounded input for one classifier
// call. The caller decides whether an error should be retried.
func ListPendingDocumentArtifacts(docID string) ([]DocumentArtifact, error) {
	rows, err := DB.Query(`
		SELECT id, document_id, original_url, canonical_url, provider, artifact_type,
		       page, section_heading, evidence_text, heuristic_score, status, confidence
		FROM document_artifacts
		WHERE document_id = $1 AND status = 'pending'
		ORDER BY heuristic_score DESC, id
		LIMIT 24
	`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var artifacts []DocumentArtifact
	for rows.Next() {
		var a DocumentArtifact
		if err := rows.Scan(&a.ID, &a.DocumentID, &a.OriginalURL, &a.CanonicalURL, &a.Provider, &a.ArtifactType,
			&a.Page, &a.SectionHeading, &a.EvidenceText, &a.HeuristicScore, &a.Status, &a.Confidence); err != nil {
			return nil, err
		}
		artifacts = append(artifacts, a)
	}
	return artifacts, rows.Err()
}

// ResolveDocumentArtifact records one classifier decision. Only accepted rows
// are ever returned by ListDocumentArtifacts.
func ResolveDocumentArtifact(id int64, accepted bool, artifactType string, confidence float64, evidence string) error {
	status := "rejected"
	if accepted {
		status = "accepted"
	}
	_, err := DB.Exec(`
		UPDATE document_artifacts
		SET status = $2, artifact_type = $3, confidence = $4, evidence_text = $5, updated_at = NOW()
		WHERE id = $1
	`, id, status, artifactType, confidence, evidence)
	return err
}

// ListDocumentArtifacts returns only artifact links that the classifier found
// related to this paper.
func ListDocumentArtifacts(docID string) ([]DocumentArtifact, error) {
	rows, err := DB.Query(`
		SELECT id, document_id, original_url, canonical_url, provider, artifact_type,
		       page, section_heading, evidence_text, confidence
		FROM document_artifacts
		WHERE document_id = $1 AND status = 'accepted'
		ORDER BY artifact_type, confidence DESC, id
	`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var artifacts []DocumentArtifact
	for rows.Next() {
		var a DocumentArtifact
		if err := rows.Scan(&a.ID, &a.DocumentID, &a.OriginalURL, &a.CanonicalURL, &a.Provider, &a.ArtifactType,
			&a.Page, &a.SectionHeading, &a.EvidenceText, &a.Confidence); err != nil {
			return nil, err
		}
		artifacts = append(artifacts, a)
	}
	return artifacts, rows.Err()
}

func HasPendingDocumentArtifacts(docID string) (bool, error) {
	var exists bool
	err := DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM document_artifacts WHERE document_id = $1 AND status = 'pending')`, docID).Scan(&exists)
	return exists, err
}

// FailPendingDocumentArtifacts stops the UI polling after a transient model
// failure. The raw candidates remain in the table for a future retry tool.
func FailPendingDocumentArtifacts(docID string) error {
	_, err := DB.Exec(`UPDATE document_artifacts SET status = 'failed', updated_at = NOW() WHERE document_id = $1 AND status = 'pending'`, docID)
	return err
}

func SetDocumentArtifactScanned(docID string) error {
	_, err := DB.Exec(`UPDATE documents SET artifact_scanned_at = NOW(), updated_at = NOW() WHERE id = $1 AND deleted_at IS NULL`, docID)
	return err
}
