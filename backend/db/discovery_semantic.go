package db

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/lib/pq"
)

// ── Semantic matching storage ───────────────────────────────────────────────
//
// See migration 000105. Vectors are stored as little-endian float32 bytes;
// EncodeVector and DecodeVector are the only two functions that know that.

// EncodeVector packs a vector as little-endian float32.
func EncodeVector(v []float32) []byte {
	out := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(out[4*i:], math.Float32bits(f))
	}
	return out
}

// DecodeVector unpacks EncodeVector's bytes. A length that is not a multiple
// of four is corrupt and decodes to nil.
func DecodeVector(b []byte) []float32 {
	if len(b)%4 != 0 {
		return nil
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return out
}

func lowerDOIs(dois []string) []string {
	out := make([]string, 0, len(dois))
	seen := make(map[string]bool, len(dois))
	for _, d := range dois {
		k := strings.ToLower(strings.TrimSpace(d))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	return out
}

// ── Candidate vectors ───────────────────────────────────────────────────────

// GetDiscoveryEmbeddings returns the stored vectors of dois made by model,
// keyed by lower-cased DOI. A vector made by another model is absent: it is
// not comparable and is due to be re-embedded.
func GetDiscoveryEmbeddings(dois []string, model string) (map[string][]float32, error) {
	keys := lowerDOIs(dois)
	out := make(map[string][]float32, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := DB.Query(`SELECT doi, vector FROM discovery_embeddings WHERE doi = ANY($1) AND model = $2`,
		pq.Array(keys), model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var doi string
		var b []byte
		if err := rows.Scan(&doi, &b); err != nil {
			return nil, err
		}
		if v := DecodeVector(b); len(v) > 0 {
			out[doi] = v
		}
	}
	return out, rows.Err()
}

// MissingDiscoveryEmbeddings returns the DOIs among dois (lower-cased, in the
// order given) with no vector made by model.
func MissingDiscoveryEmbeddings(dois []string, model string) ([]string, error) {
	keys := lowerDOIs(dois)
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := DB.Query(`SELECT doi FROM discovery_embeddings WHERE doi = ANY($1) AND model = $2`,
		pq.Array(keys), model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var doi string
		if err := rows.Scan(&doi); err != nil {
			return nil, err
		}
		have[doi] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []string
	for _, k := range keys {
		if !have[k] {
			out = append(out, k)
		}
	}
	return out, nil
}

// SaveDiscoveryEmbeddings stores candidate vectors made by model, replacing
// any earlier vector for the same DOI.
func SaveDiscoveryEmbeddings(vectors map[string][]float32, model string) error {
	if len(vectors) == 0 {
		return nil
	}
	dois := make([]string, 0, len(vectors))
	blobs := make([][]byte, 0, len(vectors))
	for d, v := range vectors {
		k := strings.ToLower(strings.TrimSpace(d))
		if k == "" || len(v) == 0 {
			continue
		}
		dois = append(dois, k)
		blobs = append(blobs, EncodeVector(v))
	}
	if len(dois) == 0 {
		return nil
	}
	_, err := DB.Exec(`
		INSERT INTO discovery_embeddings (doi, model, vector, embedded_at)
		SELECT d, $3, v, NOW() FROM unnest($1::text[], $2::bytea[]) AS t(d, v)
		ON CONFLICT (doi) DO UPDATE
		SET model = EXCLUDED.model, vector = EXCLUDED.vector, embedded_at = NOW()
	`, pq.Array(dois), pq.Array(blobs), model)
	return err
}

// ── Document vectors ────────────────────────────────────────────────────────

// Document vector sources (document_embeddings.source).
const (
	DocVectorAbstract = "abstract"
	DocVectorChunks   = "chunks"
)

// VectorDocument is one collection document as the vector build needs it.
type VectorDocument struct {
	ID       string
	Title    string
	Abstract string
}

// ListCollectionVectorDocuments returns the documents of one collection
// subtree, over the same document set discovery uses, newest first.
func ListCollectionVectorDocuments(userID, collection string) ([]VectorDocument, error) {
	rows, err := DB.Query(`
		SELECT d.id::text, COALESCE(d.description, ''), COALESCE(d.abstract, '')
		FROM documents d
		WHERE `+accessibleDocsPredicate+` AND `+scopedCollectionPredicate+`
		ORDER BY d.created_at DESC
	`, userID, collection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VectorDocument
	for rows.Next() {
		var d VectorDocument
		if err := rows.Scan(&d.ID, &d.Title, &d.Abstract); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DocumentVector is a stored document vector.
type DocumentVector struct {
	Model       string
	Source      string
	ContentHash string
	Vector      []float32
}

// GetDocumentEmbeddings returns the stored vectors of docIDs, keyed by ID,
// whatever model made them: the caller decides what is stale.
func GetDocumentEmbeddings(docIDs []string) (map[string]DocumentVector, error) {
	out := make(map[string]DocumentVector, len(docIDs))
	if len(docIDs) == 0 {
		return out, nil
	}
	rows, err := DB.Query(`
		SELECT doc_id::text, model, source, content_hash, vector
		FROM document_embeddings WHERE doc_id::text = ANY($1)
	`, pq.Array(docIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var dv DocumentVector
		var b []byte
		if err := rows.Scan(&id, &dv.Model, &dv.Source, &dv.ContentHash, &b); err != nil {
			return nil, err
		}
		dv.Vector = DecodeVector(b)
		out[id] = dv
	}
	return out, rows.Err()
}

// SaveDocumentEmbedding stores one document's vector. A document deleted
// meanwhile is skipped rather than failing the batch it belongs to.
func SaveDocumentEmbedding(docID string, dv DocumentVector) error {
	if dv.Source != DocVectorAbstract && dv.Source != DocVectorChunks {
		return fmt.Errorf("db: unknown document vector source %q", dv.Source)
	}
	_, err := DB.Exec(`
		INSERT INTO document_embeddings (doc_id, model, source, content_hash, vector, embedded_at)
		SELECT $1::uuid, $2, $3, $4, $5, NOW()
		WHERE EXISTS (SELECT 1 FROM documents WHERE id = $1::uuid AND deleted_at IS NULL)
		ON CONFLICT (doc_id) DO UPDATE
		SET model = EXCLUDED.model, source = EXCLUDED.source, content_hash = EXCLUDED.content_hash,
		    vector = EXCLUDED.vector, embedded_at = NOW()
	`, docID, dv.Model, dv.Source, dv.ContentHash, EncodeVector(dv.Vector))
	return err
}

// ── Collection centres ──────────────────────────────────────────────────────

// CollectionCentres is what one collection is about, as vectors: Centres[0]
// is the centroid, the rest are medoids.
type CollectionCentres struct {
	Model       string
	Centres     [][]float32
	Documents   int
	Fingerprint string
	ComputedAt  time.Time
}

// GetCollectionCentres returns a collection's stored centres, nil when none.
func GetCollectionCentres(userID, collection string) (*CollectionCentres, error) {
	var cc CollectionCentres
	var dims int
	var b []byte
	err := DB.QueryRow(`
		SELECT model, dims, centres, documents, fingerprint, computed_at
		FROM discovery_collection_centres WHERE user_id = $1 AND collection = $2
	`, userID, collection).Scan(&cc.Model, &dims, &b, &cc.Documents, &cc.Fingerprint, &cc.ComputedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	flat := DecodeVector(b)
	if dims <= 0 || len(flat)%dims != 0 {
		return nil, nil
	}
	for i := 0; i < len(flat); i += dims {
		cc.Centres = append(cc.Centres, flat[i:i+dims])
	}
	return &cc, nil
}

// SaveCollectionCentres stores a collection's centres. Every centre must have
// the same length. Similarities computed against the previous centres are
// dropped with them: they are no longer on this scale.
func SaveCollectionCentres(userID, collection string, cc CollectionCentres) error {
	if len(cc.Centres) == 0 {
		return fmt.Errorf("db: no centres to store")
	}
	dims := len(cc.Centres[0])
	flat := make([]float32, 0, dims*len(cc.Centres))
	for _, c := range cc.Centres {
		if len(c) != dims {
			return fmt.Errorf("db: centres of different lengths")
		}
		flat = append(flat, c...)
	}
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`
		INSERT INTO discovery_collection_centres (user_id, collection, model, dims, centres, documents, fingerprint, computed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		ON CONFLICT (user_id, collection) DO UPDATE
		SET model = EXCLUDED.model, dims = EXCLUDED.dims, centres = EXCLUDED.centres,
		    documents = EXCLUDED.documents, fingerprint = EXCLUDED.fingerprint, computed_at = NOW()
	`, userID, collection, cc.Model, dims, EncodeVector(flat), cc.Documents, cc.Fingerprint); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM discovery_similarity WHERE user_id = $1 AND collection = $2`, userID, collection); err != nil {
		return err
	}
	return tx.Commit()
}

// ── Similarities ────────────────────────────────────────────────────────────

// GetDiscoverySimilarities returns every stored similarity for a collection's
// candidates, keyed by lower-cased DOI.
func GetDiscoverySimilarities(userID, collection string) (map[string]float64, error) {
	rows, err := DB.Query(`SELECT doi, similarity FROM discovery_similarity WHERE user_id = $1 AND collection = $2`,
		userID, collection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var doi string
		var s float64
		if err := rows.Scan(&doi, &s); err != nil {
			return nil, err
		}
		out[doi] = s
	}
	return out, rows.Err()
}

// SaveDiscoverySimilarities stores similarities for a collection's candidates,
// replacing earlier values for the same DOIs.
func SaveDiscoverySimilarities(userID, collection string, sims map[string]float64) error {
	if len(sims) == 0 {
		return nil
	}
	dois := make([]string, 0, len(sims))
	vals := make([]float64, 0, len(sims))
	for d, s := range sims {
		if k := strings.ToLower(strings.TrimSpace(d)); k != "" {
			dois = append(dois, k)
			vals = append(vals, s)
		}
	}
	_, err := DB.Exec(`
		INSERT INTO discovery_similarity (user_id, collection, doi, similarity, computed_at)
		SELECT $1, $2, d, s, NOW() FROM unnest($3::text[], $4::float8[]) AS t(d, s)
		ON CONFLICT (user_id, collection, doi) DO UPDATE
		SET similarity = EXCLUDED.similarity, computed_at = NOW()
	`, userID, collection, pq.Array(dois), pq.Array(vals))
	return err
}

// PruneDiscoverySimilarities drops a collection's similarities for DOIs not in
// keep, so the table holds the current candidate set and not every paper a
// collection was ever offered.
func PruneDiscoverySimilarities(userID, collection string, keep []string) error {
	_, err := DB.Exec(`
		DELETE FROM discovery_similarity
		WHERE user_id = $1 AND collection = $2 AND NOT (doi = ANY($3))
	`, userID, collection, pq.Array(lowerDOIs(keep)))
	return err
}
