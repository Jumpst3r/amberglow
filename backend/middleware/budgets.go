package middleware

// The rate-limit budgets for expensive operations, kept in one place.
//
// Costs are relative: 1 is an ordinary API call, and anything larger says the
// request will spend model tokens, start a parser process, or fan out into
// upstream fetches after the response is written. Rates are per account
// unless a budget says otherwise.

// ── AI budgets ──────────────────────────────────────────────
// Every route that reaches a model spends from one of these.

// AskLimit covers a conversation turn: retrieval, reranking and a full
// generation.
func AskLimit() Limit {
	return Limit{Name: "ai.ask", Credits: CreditsAnswer, RPS: 0.2, Burst: 2, Cost: 1}
}

// LibraryAssistantLimit covers the library assistant's planning and
// organizing turns, which run several model calls per request.
func LibraryAssistantLimit() Limit {
	return Limit{Name: "ai.library-assistant", Credits: CreditsAnswer, RPS: 0.2, Burst: 2, Cost: 1}
}

// AIAuxLimit covers the smaller model calls that sit behind a single click:
// resolving one bibliography entry, ranking one discovery feed, summarizing
// one document. Cheaper than a conversation turn but not free.
func AIAuxLimit() Limit {
	return Limit{Name: "ai.aux", Credits: CreditsLight, RPS: 0.5, Burst: 10, Cost: 1}
}

// DiscoveryInsightsLimit covers an explicit re-rank of a discovery feed,
// which is a batch of model calls over a whole collection.
func DiscoveryInsightsLimit() Limit {
	return Limit{Name: "ai.discovery-insights", Credits: CreditsLight, RPS: 0.05, Burst: 3, Cost: 1}
}

// ── Ingest and parser budgets ───────────────────────────────

// ParseLimit covers running the PDF parser on an uploaded file: metadata
// extraction and the pre-upload probe. Each one starts a parser process.
func ParseLimit() Limit {
	return Limit{Name: "ingest.parse", RPS: 0.5, Burst: 20, Cost: 1}
}

// IngestLimit covers accepting a document into the library: a parse, an
// embedding pass, and a chain of enrichment lookups.
func IngestLimit() Limit {
	return Limit{Name: "ingest.document", RPS: 0.5, Burst: 30, Cost: 2}
}

// BulkImportLimit covers the archive imports — a Zotero export, a .bib or
// .ris file, a zip of PDFs. One request here can be thousands of documents,
// so the steady-state rate is deliberately a handful per hour.
func BulkImportLimit() Limit {
	return Limit{Name: "ingest.bulk-import", RPS: 1.0 / 900.0, Burst: 4, Cost: 1}
}

// ZoteroChunkLimit covers one piece of a chunked Zotero export upload: up to
// 32 MB written to staging storage. A full-size export is two dozen pieces, so
// the burst carries a couple of them with retries; past that, a few a minute.
func ZoteroChunkLimit() Limit {
	return Limit{Name: "ingest.zotero-chunk", RPS: 1.0 / 30.0, Burst: 60, Cost: 1}
}

// ZoteroCompleteLimit covers assembling a chunked Zotero export and starting
// its import. Each upload is started under BulkImportLimit; this bounds how
// often an assembled upload can be turned into an import.
func ZoteroCompleteLimit() Limit {
	return Limit{Name: "ingest.zotero-complete", RPS: 1.0 / 300.0, Burst: 6, Cost: 1}
}

// JobRetryLimit covers re-running a failed upload: another parse and
// embedding pass over a stored file.
func JobRetryLimit() Limit {
	return Limit{Name: "ingest.retry", RPS: 1.0 / 30.0, Burst: 10, Cost: 1}
}

// ReindexLimit covers a reader asking for a document held back for AI
// credits to be indexed now: a parse and an embedding pass.
func ReindexLimit() Limit {
	return Limit{Name: "ingest.reindex", RPS: 1.0 / 60.0, Burst: 10, Cost: 1}
}

// ExtensionImportLimit is the browser extension's import budget: one per
// minute in steady state, with room for a reading session's worth of saves.
func ExtensionImportLimit() Limit {
	return Limit{Name: "ingest.extension-import", RPS: 1.0 / 60.0, Burst: 30, Cost: 1}
}

// URLImportLimit covers fetching a PDF from a URL the caller supplies. It is
// an outbound fetch made from the server's address, so it is limited whether
// or not anything is stored.
func URLImportLimit() Limit {
	return Limit{Name: "ingest.url-import", RPS: 1.0 / 20.0, Burst: 10, Cost: 1}
}

// ── Third-party lookup budgets ──────────────────────────────
// These sit in front of the server's shared politeness budget with Crossref,
// OpenAlex, OpenCitations and Unpaywall, so one account cannot starve it.

// LookupLimit covers a single upstream lookup made on a reader's behalf.
func LookupLimit() Limit {
	return Limit{Name: "upstream.lookup", RPS: 2, Burst: 20, Cost: 1}
}

// BackfillLimit covers the jobs that walk a whole library against an upstream
// API: citation-count refreshes, citing-paper backfills, metadata refetches
// over many documents.
func BackfillLimit() Limit {
	return Limit{Name: "upstream.backfill", RPS: 1.0 / 300.0, Burst: 3, Cost: 1}
}

// BibFeedLimit bounds the public bibliography-feed endpoint per client IP. It
// is loose because Overleaf fetches every user's feed from a handful of shared
// addresses; each feed also carries its own tighter budget, and this one
// exists to cap how hard anyone can knock on unknown links.
func BibFeedLimit() Limit {
	return Limit{Name: "public.bib-feed", RPS: 5, Burst: 200, Cost: 1}
}

// PublicShareLimit bounds reads of a public conversation share per client IP.
// Each one is a couple of row lookups; the limit caps how hard anyone can
// knock on links.
func PublicShareLimit() Limit {
	return Limit{Name: "public.share", RPS: 1, Burst: 60, Cost: 1}
}

// AvatarLimit bounds the public avatar proxy per client. A cache miss is an
// upstream fetch, and the browser caches each picture for a day, so a reader
// needs few: the burst covers a page full of members.
func AvatarLimit() Limit {
	return Limit{Name: "public.avatar", RPS: 1, Burst: 120, Cost: 1}
}

// PublicSharePDFLimit bounds PDF downloads through a public conversation share
// per client IP. Each request streams a whole file out of blob storage
// uncached, so this is the expensive half of a share link. The burst lets a
// reader open every source of a long answer; the rate is a few a minute.
func PublicSharePDFLimit() Limit {
	return Limit{Name: "public.share-pdf", RPS: 0.1, Burst: 20, Cost: 1}
}

// PublicShareFigureLimit bounds the figures and tables a public conversation
// share shows, per client IP. They are small images, a few to an answer, and
// uncached: the burst covers opening a long conversation several times.
func PublicShareFigureLimit() Limit {
	return Limit{Name: "public.share-figure", RPS: 1, Burst: 60, Cost: 1}
}

// ── Write budgets ───────────────────────────────────────────

// WriteLimit covers ordinary authenticated writes that touch storage rows:
// notes, highlights, tags, preferences. Generous, because these are typed by
// a person, but not unbounded.
func WriteLimit() Limit {
	return Limit{Name: "write.general", RPS: 10, Burst: 120, Cost: 1}
}

// NotesSessionLimit covers opening a collaborative notes socket, which holds
// a connection and a document in memory for as long as it lives.
func NotesSessionLimit() Limit {
	return Limit{Name: "write.notes-session", RPS: 1, Burst: 20, Cost: 1}
}

// ── MCP budgets ─────────────────────────────────────────────

// MCPToolLimit is the per-account budget for MCP tool calls. Agents call
// tools in loops, so this is the surface most likely to run unattended.
func MCPToolLimit() Limit {
	return Limit{Name: "mcp.tool", RPS: 1, Burst: 60, Cost: 1}
}

// MCPExpensiveToolCost is what a tool spends from MCPToolLimit when it
// ingests a document or makes a model call, rather than reading a row.
const MCPExpensiveToolCost = 10

// ClientErrorLimit bounds browser error reports per user or client IP. A
// render loop can throw on every frame; a handful of reports says as much as
// a thousand, and the endpoint is open to anyone.
func ClientErrorLimit() Limit {
	return Limit{Name: "client.errors", RPS: 0.2, Burst: 20, Cost: 1}
}

// SignInLimit bounds starting a provider sign-in and returning from it, per
// client: a start stores a state row and a return exchanges a code with the
// provider. Generous enough for a shared address (a campus, a carrier NAT).
func SignInLimit() Limit {
	return Limit{Name: "auth.signin", RPS: 1, Burst: 30, Cost: 1}
}

// PasswordLoginLimit bounds password guesses at the single-user sign-in, per
// client address: five at once, then one every twelve seconds.
func PasswordLoginLimit() Limit {
	return Limit{Name: "auth.password", RPS: 1.0 / 12, Burst: 5, Cost: 1}
}
