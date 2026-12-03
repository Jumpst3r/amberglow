package user

import (
	"context"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// ── Semantic matching: building the vectors ─────────────────────────────────
//
// The ranking worker keeps four things current for a collection before it
// ranks it, in this order, each bounded per pass so one huge collection cannot
// monopolise the worker (whatever a pass leaves, the next one continues):
//
//  1. a vector per library document: "title + abstract" embedded exactly as
//     candidates are, or, for a document with no abstract, the mean of its
//     chunk vectors already in the index;
//  2. the collection's centres (centroid and medoids), recomputed only when
//     the document vectors behind them change;
//  3. a vector per candidate DOI, shared across readers;
//  4. each candidate's similarity to the collection.
//
// Feed builds read (4) and nothing else, so opening a feed never calls the
// embeddings API.

const (
	// semanticCandidatesPerPass caps new candidate vectors per pass.
	semanticCandidatesPerPass = 300
	// semanticDocsPerPass caps document vectors embedded from abstracts per
	// pass, and semanticChunkDocsPerPass those averaged from chunks (each a
	// scroll over the index).
	semanticDocsPerPass      = 200
	semanticChunkDocsPerPass = 25
	// semanticTimeout bounds one collection's vector work.
	semanticTimeout = 2 * time.Minute
	// semanticAbstractTimeout bounds the abstract lookup for candidates about
	// to be embedded.
	semanticAbstractTimeout = 25 * time.Second
	// similarityBatch is how many candidate vectors are read at once (each is
	// 12 KB at 3072 dimensions).
	similarityBatch = 400
)

// The calls behind the vectors. Tests replace or nil them so a pass never
// leaves the process.
var (
	semanticEmbed     = rag.EmbedTextsCtx
	semanticDocChunks = rag.DocChunkMeanVector
	semanticModel     = rag.EmbeddingModel
)

// semanticMode is the deployment's DISCOVERY_SEMANTIC setting. A variable so
// tests can switch it.
var semanticMode = discovery.SemanticModeFromEnv

// semanticReady reports whether vectors can be built in this process.
func semanticReady() bool {
	return semanticEmbed != nil && semanticMode() != discovery.SemanticOff
}

// collectionSemantic is what a feed build reads: the stored similarities of
// the collection's candidates. nil when the signal is off or nothing is known.
func collectionSemantic(userID, collection string) *discovery.Semantic {
	mode := semanticMode()
	if mode == discovery.SemanticOff {
		return nil
	}
	sims, err := db.GetDiscoverySimilarities(userID, collection)
	if err != nil {
		logging.Errorf("[discovery-semantic] reading similarities for %s/%q: %v", logsafe.User(userID), collection, err)
		return nil
	}
	if len(sims) == 0 {
		return nil
	}
	return &discovery.Semantic{Mode: mode, Sims: sims}
}

// refreshCollectionSemantics brings one collection's vectors and similarities
// up to date for the given candidates, which should be in deterministic rank
// order: the best-placed candidates are embedded first. Best-effort
// throughout; a failure leaves the previous similarities standing.
func refreshCollectionSemantics(ctx context.Context, userID, collection string, ranked []discovery.Item) {
	if !semanticReady() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, semanticTimeout)
	defer cancel()
	model := semanticModel()

	centres, err := ensureCollectionCentres(ctx, userID, collection, model)
	if err != nil {
		logging.Ctx(ctx).Warnf("[discovery-semantic] centres for %s/%q: %v", logsafe.User(userID), collection, err)
	}
	if centres == nil {
		return
	}

	dois := make([]string, 0, len(ranked))
	titles := make(map[string]string, len(ranked))
	for _, it := range ranked {
		if k := strings.ToLower(strings.TrimSpace(it.DOI)); k != "" {
			dois = append(dois, k)
			titles[k] = it.Title
		}
	}
	embedCandidates(ctx, userID, dois, titles, nil, model)

	have, err := db.GetDiscoverySimilarities(userID, collection)
	if err != nil {
		logging.Errorf("[discovery-semantic] reading similarities for %s/%q: %v", logsafe.User(userID), collection, err)
		return
	}
	var todo []string
	for _, d := range dois {
		if _, ok := have[d]; !ok {
			todo = append(todo, d)
		}
	}
	sims, err := similaritiesFor(todo, centres, model)
	if err != nil {
		logging.Errorf("[discovery-semantic] computing similarities for %s/%q: %v", logsafe.User(userID), collection, err)
		return
	}
	if err := db.SaveDiscoverySimilarities(userID, collection, sims); err != nil {
		logging.Errorf("[discovery-semantic] storing similarities for %s/%q: %v", logsafe.User(userID), collection, err)
	}
	if err := db.PruneDiscoverySimilarities(userID, collection, dois); err != nil {
		logging.Errorf("[discovery-semantic] pruning similarities for %s/%q: %v", logsafe.User(userID), collection, err)
	}
}

// ensureCollectionCentres embeds the collection's documents that lack a
// current vector (as many as one pass allows) and recomputes its centres when
// the vectors behind them changed. It returns the centres to score against,
// nil when the collection has none yet.
func ensureCollectionCentres(ctx context.Context, userID, collection, model string) (*db.CollectionCentres, error) {
	docs, err := db.ListCollectionVectorDocuments(userID, collection)
	if err != nil {
		return nil, err
	}
	stored, err := db.GetCollectionCentres(userID, collection)
	if err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		return nil, nil
	}
	ids := make([]string, len(docs))
	for i, d := range docs {
		ids[i] = d.ID
	}
	existing, err := db.GetDocumentEmbeddings(ids)
	if err != nil {
		return stored, err
	}

	type pending struct {
		id, text, hash string
	}
	var fromText []pending
	var fromChunks []string
	for _, d := range docs {
		text := discovery.EmbeddingText(d.Title, d.Abstract)
		cur, ok := existing[d.ID]
		if text != "" {
			hash := discovery.TextHash(text)
			if !ok || cur.Model != model || cur.Source != db.DocVectorAbstract || cur.ContentHash != hash {
				fromText = append(fromText, pending{d.ID, text, hash})
			}
			continue
		}
		if !ok || cur.Model != model || cur.Source != db.DocVectorChunks {
			fromChunks = append(fromChunks, d.ID)
		}
	}

	if len(fromText) > semanticDocsPerPass {
		fromText = fromText[:semanticDocsPerPass]
	}
	if len(fromText) > 0 {
		texts := make([]string, len(fromText))
		for i, p := range fromText {
			texts[i] = p.text
		}
		vecs, err := semanticEmbed(ctx, texts)
		if err != nil {
			logging.Ctx(ctx).Warnf("[discovery-semantic] embedding %d document(s) for %s/%q: %v", len(texts), logsafe.User(userID), collection, err)
		} else {
			for i, p := range fromText {
				if i >= len(vecs) || len(vecs[i]) == 0 {
					continue
				}
				dv := db.DocumentVector{Model: model, Source: db.DocVectorAbstract, ContentHash: p.hash, Vector: discovery.Normalize(vecs[i])}
				if err := db.SaveDocumentEmbedding(p.id, dv); err != nil {
					logging.Errorf("[discovery-semantic] storing a document vector: %v", err)
					continue
				}
				existing[p.id] = dv
			}
		}
	}

	if semanticDocChunks != nil {
		for i, id := range fromChunks {
			if i >= semanticChunkDocsPerPass || ctx.Err() != nil {
				break
			}
			v, n, err := semanticDocChunks(ctx, id)
			if err != nil {
				logging.Ctx(ctx).Warnf("[discovery-semantic] chunk vectors of a document for %s/%q: %v", logsafe.User(userID), collection, err)
				break // the index is unreachable; the next pass retries
			}
			if n == 0 || len(v) == 0 {
				continue // not indexed yet
			}
			dv := db.DocumentVector{Model: model, Source: db.DocVectorChunks, Vector: v}
			if err := db.SaveDocumentEmbedding(id, dv); err != nil {
				logging.Errorf("[discovery-semantic] storing a document vector: %v", err)
				continue
			}
			existing[id] = dv
		}
	}

	var vecs [][]float32
	var keys []string
	for _, d := range docs {
		dv, ok := existing[d.ID]
		if !ok || dv.Model != model || len(dv.Vector) == 0 {
			continue
		}
		vecs = append(vecs, dv.Vector)
		keys = append(keys, d.ID+":"+dv.Source+":"+dv.ContentHash)
	}
	if len(vecs) == 0 {
		return nil, nil
	}
	fp := discovery.VectorsFingerprint(keys, model)
	if stored != nil && stored.Model == model && stored.Fingerprint == fp {
		return stored, nil
	}
	cc := db.CollectionCentres{Model: model, Centres: discovery.Centres(vecs), Documents: len(vecs), Fingerprint: fp}
	if len(cc.Centres) == 0 {
		return stored, nil
	}
	if err := db.SaveCollectionCentres(userID, collection, cc); err != nil {
		return stored, err
	}
	logging.Ctx(ctx).Infof("[discovery-semantic] %s/%q: %d centre(s) from %d document vector(s)",
		logsafe.User(userID), collection, len(cc.Centres), len(vecs))
	return &cc, nil
}

// embedCandidates gives a vector to up to semanticCandidatesPerPass of dois
// (in the order given) that have none from model. abstracts supplies texts a
// caller already has (the topic-watch search returns them); the rest come
// from the stored abstracts, then OpenAlex. A paper without an abstract gets
// no vector.
func embedCandidates(ctx context.Context, userID string, dois []string, titles, abstracts map[string]string, model string) {
	missing, err := db.MissingDiscoveryEmbeddings(dois, model)
	if err != nil {
		logging.Errorf("[discovery-semantic] listing unembedded candidates: %v", err)
		return
	}
	if len(missing) > semanticCandidatesPerPass {
		missing = missing[:semanticCandidatesPerPass]
	}
	if len(missing) == 0 {
		return
	}

	text := map[string]string{}
	var lookup []string
	for _, d := range missing {
		if a := abstracts[d]; strings.TrimSpace(a) != "" {
			text[d] = a
		} else {
			lookup = append(lookup, d)
		}
	}
	if len(lookup) > 0 {
		actx, cancel := context.WithTimeout(ctx, semanticAbstractTimeout)
		for d, a := range lookupAbstracts(actx, userID, lookup) {
			text[d] = a
		}
		cancel()
	}

	var keys, texts []string
	for _, d := range missing {
		if t := discovery.EmbeddingText(titles[d], text[d]); t != "" {
			keys = append(keys, d)
			texts = append(texts, t)
		}
	}
	if len(texts) == 0 {
		return
	}
	vecs, err := semanticEmbed(ctx, texts)
	if err != nil {
		logging.Ctx(ctx).Warnf("[discovery-semantic] embedding %d candidate(s): %v", len(texts), err)
		return
	}
	out := make(map[string][]float32, len(keys))
	for i, k := range keys {
		if i < len(vecs) && len(vecs[i]) > 0 {
			out[k] = discovery.Normalize(vecs[i])
		}
	}
	if err := db.SaveDiscoveryEmbeddings(out, model); err != nil {
		logging.Errorf("[discovery-semantic] storing candidate vectors: %v", err)
	}
}

// similaritiesFor scores dois that have a vector against centres. DOIs with
// no vector are absent from the result.
func similaritiesFor(dois []string, centres *db.CollectionCentres, model string) (map[string]float64, error) {
	out := map[string]float64{}
	if centres == nil || len(centres.Centres) == 0 || centres.Model != model {
		return out, nil
	}
	for start := 0; start < len(dois); start += similarityBatch {
		vecs, err := db.GetDiscoveryEmbeddings(dois[start:min(start+similarityBatch, len(dois))], model)
		if err != nil {
			return out, err
		}
		for d, v := range vecs {
			out[d] = discovery.Similarity(v, centres.Centres)
		}
	}
	return out, nil
}

// lookupAbstracts fetches the abstracts of dois from OpenAlex (unless the
// reader opted out of it), skipping papers recently found to have none. Only
// non-empty abstracts are returned. The text is used and dropped: what is
// stored is only whether each paper has one (see db.AbstractsToFetch).
// Best-effort: a failed lookup returns what arrived and records nothing.
func lookupAbstracts(ctx context.Context, userID string, dois []string) map[string]string {
	out := map[string]string{}
	if windowAbstractLookup == nil {
		return out
	}
	if _, _, _, disableOA, err := db.GetIntegrationPrefs(userID); err != nil || disableOA {
		return out
	}
	need, err := db.AbstractsToFetch(dois)
	if err != nil {
		logging.Errorf("[discovery] reading abstract lookups for %s: %v", logsafe.User(userID), err)
		need = dois
	}
	if len(need) == 0 {
		return out
	}
	works, err := windowAbstractLookup(ctx, need)
	attempted := need
	if err != nil {
		// Keep what arrived; record no "no abstract" answers for an outage.
		logging.Ctx(ctx).Warnf("[discovery] abstract lookup for %s (%d DOIs, %d answered): %v", logsafe.User(userID), len(need), len(works), err)
		attempted = nil
	}
	found := make(map[string]bool, len(works))
	for doi, w := range works {
		k := strings.ToLower(strings.TrimSpace(doi))
		if a := strings.TrimSpace(w.Abstract); a != "" {
			out[k] = a
			found[k] = true
		}
	}
	if err := db.RecordAbstractLookups(found, attempted); err != nil {
		logging.Errorf("[discovery] recording abstract lookups: %v", err)
	}
	return out
}

// logSemanticShadow logs what switching the semantic signal on would do to
// one feed, while it runs in shadow mode: the evidence for checking its
// weights before it is switched on for everyone.
func logSemanticShadow(userID, collection string, candidates []db.DiscoveryCandidate, opts discovery.Options) {
	if opts.Semantic == nil || opts.Semantic.Mode != discovery.SemanticShadow {
		return
	}
	rep := discovery.CompareSemantic(candidates, opts)
	if rep.Known == 0 {
		return
	}
	logging.Infof("[discovery-semantic] shadow %s/%q: %d/%d candidates scored; top-10 kept %d, max move %d, weak-lane drops %d",
		logsafe.User(userID), collection, rep.Known, rep.Candidates, rep.TopKept, rep.MaxMove, rep.WeakDrops)
}
