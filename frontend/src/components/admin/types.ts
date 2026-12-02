// Response shapes of the /api/admin endpoints the console reads.

import type { Baseline } from "./ui";

export interface UserCount {
  user_id: string;
  user_name: string;
  count: number;
}

export interface DailyCount {
  date: string;
  count: number;
}

export interface DurationPoint {
  timestamp: string;
  duration_ms: number;
}

/** Time per PDF ingestion phase, in the order the phases run. */
export interface IngestPhases {
  /** Submission until a worker claimed the job. */
  queue_ms: number;
  /** Loading the job and its PDF: blob download, page count. */
  fetch_ms: number;
  /** Waiting for a parser slot. */
  parser_wait_ms: number;
  extraction_ms: number;
  /** First-page text and LLM title/author inference. */
  metadata_ms: number;
  /** Chunking, dense and sparse vectors. */
  embedding_ms: number;
  /** Auto-filing join, collection lookup, Qdrant upsert. */
  indexing_ms: number;
}

/** One day's average per phase, outliers left out. */
export interface DailyLatencyBreakdown extends IngestPhases {
  date: string;
  count: number;
  outliers: number;
}

/** PDF processing time over the last 30 days. */
export interface PdfTimingSummary {
  count: number;
  outliers: number;
  /** Totals past this are outliers, left out of the averages. */
  outlier_fence_ms: number;
  p50_ms: number;
  p95_ms: number;
  avg_total_ms: number;
  avg: IngestPhases;
}

export interface DashboardStats {
  total_users: number;
  total_documents: number;
  total_conversations: number;
  total_chunks: number;
  pdf_timing: PdfTimingSummary;
  avg_query_duration_ms: number;
  docs_per_user: UserCount[];
  convs_per_user: UserCount[];
  daily_conversations: DailyCount[];
  daily_uploads: DailyCount[];
  daily_pdf_duration: DurationPoint[];
  daily_query_duration: DurationPoint[];
  daily_latency_breakdown: DailyLatencyBreakdown[];
  /** Counts only: the console does not list users' collections or papers. */
  shared_collection_count: number;
  missing_metadata_count: number;
}

export interface MetadataStats {
  total: number;
  no_doi: number;
  incomplete_metadata: number;
  complete_metadata: number;
  with_doi: number;
  references_missing: number;
  references_sparse: number;
  references_complete: number;
  min_references: number;
  cited_by_missing: number;
  cited_by_partial: number;
  cited_by_complete: number;
}

// ── RAG metrics ──

export interface Histogram {
  bucket_edges: number[];
  counts: number[];
}

export interface RagSummary {
  query_count: number;
  scored_count: number;
  no_result_count: number;
  weak_count: number;
  weak_rate: number;
  median_top1: number;
  p25_top1: number;
  p75_top1: number;
  avg_candidates: number;
  avg_rerank_input: number;
  avg_kept: number;
  avg_dropped: number;
  agree_rate: number | null;
  agree_samples: number;
}

export interface RagTimePoint {
  date: string;
  query_count: number;
  median_rerank_top1: number | null;
  weak_rate: number | null;
  avg_rerank_input: number;
  avg_rerank_output: number;
  threshold_drop_fraction: number;
}

export interface RagRecentQuery {
  id: number;
  created_at: string;
  user_id: string;
  username: string;
  pipeline: string;
  query_type: string;
  num_candidates: number;
  rerank_input_count: number;
  rerank_output_count: number;
  dropped_count: number;
  rerank_top1_score: number;
  has_rerank_score: boolean;
  cross_rrf_top1: number;
  agrees_with_fusion: boolean | null;
}

export interface RagPipelineStat {
  pipeline: string;
  query_count: number;
  median_top1: number;
  weak_rate: number;
  avg_kept: number;
}

export interface RagDashboard {
  window_days: number;
  bucket_unit: "day" | "hour";
  relevance_threshold: number;
  baseline: Baseline | null;
  query_count: number;
  summary: RagSummary;
  previous: RagSummary | null;
  pipelines: RagPipelineStat[];
  top1_histogram: Histogram;
  rerank_histogram: Histogram;
  cross_rrf_histogram: Histogram;
  text_dense_histogram: Histogram;
  heading_dense_histogram: Histogram;
  text_sparse_histogram: Histogram;
  heading_sparse_histogram: Histogram;
  time_series: RagTimePoint[];
  recent_queries: RagRecentQuery[];
}

// ── External API metrics ──

export interface ApiStat {
  api: string;
  count: number;
  success: number;
  redirect: number;
  client_error: number;
  server_error: number;
  transport_error: number;
  error_rate: number;
  avg_duration_ms: number;
}

export interface UpstreamRequest {
  created_at: string;
  api: string;
  host: string;
  method: string;
  status_code: number;
  duration_ms: number;
}

export type SeriesRow = Record<string, number | string>;

export interface UpstreamDashboard {
  window_days: number;
  bucket_unit: "day" | "hour";
  total_requests: number;
  error_rate: number;
  apis: string[];
  time_series: SeriesRow[];
  status_series: SeriesRow[];
  by_api: ApiStat[];
  by_status: { status: number; count: number }[];
  recent: UpstreamRequest[];
  baseline: Baseline | null;
}

// ── AI usage ──

export interface UsageWeek {
  week_start: string;
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  search_units: number;
  cost_micros: number;
}

export interface UsageUser {
  user_id: string;
  username: string;
  status: string;
  weeks: UsageWeek[];
}

export interface UsageBreakdown {
  key: string;
  provider?: string;
  events: number;
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  search_units: number;
  /** Parts of input_tokens read from / written to the prompt cache. */
  cached_tokens: number;
  cache_write_tokens: number;
  cost_micros: number;
  /** Part of cost_micros priced without a cache breakdown (older rows). */
  backfill_cost_micros: number;
  /** Calls to a model with no known price. */
  unpriced_events: number;
}

export interface UsageDay {
  date: string;
  input_tokens: number;
  output_tokens: number;
  search_units: number;
  cost_micros: number;
}

export interface UsageDashboard {
  /** ISO code of every cost_micros field. */
  currency: string;
  weeks: string[];
  users: UsageUser[];
  baseline: Baseline | null;
  totals: UsageBreakdown;
  by_operation: UsageBreakdown[];
  by_model: UsageBreakdown[];
  daily: UsageDay[];
}

// ── Users ──

export interface RegisteredUser {
  user_id: string;
  username: string;
  status: string;
  created_at: string;
  approved_at?: string | null;
  rejected_at?: string | null;
  suspended_at?: string | null;
  /** Last sign-in or authenticated request, to within a few minutes. */
  last_seen_at?: string | null;
  deny_reason?: string;
  display_name?: string;
  email?: string;
  avatar_url?: string;
  /** When the identity-provider (GitHub) account was created. */
  provider_created_at?: string | null;
  /** Linked sign-in methods ("github", "google"); empty for an account not
   *  signed in since they were introduced (those sign in with GitHub). */
  providers?: string[];
  /** queue | invite | share | admin, or "" for accounts older than tracking. */
  signup_source?: string;
  signup_invite_label?: string;
  storage_limit_bytes?: number | null;
  monthly_token_limit?: number | null;
}

export interface UserOverviewRow extends RegisteredUser {
  documents: number;
  conversations: number;
  tokens_4w: number;
  cost_micros_4w: number;
  storage_bytes: number;
  active_days_30: number;
  tokens_this_month: number;
  /** A new account that has not accepted the current Terms of Use yet; it
   *  cannot be approved until it does. */
  consent_outstanding: boolean;
  /** When it last accepted the Terms; null for accounts from before consent. */
  consent_accepted_at: string | null;
}

export interface UsersOverviewPage {
  users: UserOverviewRow[];
  total: number;
  default_storage_limit_bytes: number;
  default_monthly_token_limit: number;
}

export interface TokenBudget {
  used_tokens: number;
  limit_tokens: number;
  fraction: number;
  warn: boolean;
  exceeded: boolean;
  resets_at: string;
}

export interface UserStorage {
  used_bytes: number;
  library_bytes: number;
  trash_bytes: number;
  pending_bytes: number;
  limit_bytes: number;
  document_count: number;
  percent_used: number;
}

export interface AuditEntry {
  id: number;
  created_at: string;
  action: string;
  target: string;
  detail: Record<string, unknown>;
}

export interface AdminUserDetail {
  user: RegisteredUser;
  storage: UserStorage;
  token_budget: TokenBudget;
  collections: number;
  shared_with_them: number;
  extension_tokens: { name: string; created_at: string; last_used_at?: string | null }[];
  bib_feeds: number;
  recent_conversations: { id: string; error?: string; created_at: string; duration_ms: number; feedback?: string; citations_kept?: number | null }[];
  failed_jobs: { id: string; type: string; error: string; updated_at: string }[];
  weekly_usage: { week: string; tokens: number; cost_micros: number; events: number }[];
  activity_days: string[];
  actions: AuditEntry[];
}

export interface InviteLink {
  id: number;
  token: string;
  label: string;
  created_at: string;
  expires_at?: string | null;
  max_uses?: number | null;
  use_count: number;
  last_used_at?: string | null;
  revoked_at?: string | null;
  live: boolean;
}

// ── Engagement ──

export interface EngagementMetrics {
  days: number;
  series: { day: string; dau: number; wau: number; mau: number }[];
  funnel: { signed_up: number; approved: number; uploaded: number; asked: number; returned_week2: number };
  cohorts: { week: string; size: number; retention: number[] }[];
  approval: {
    decided: number;
    approved: number;
    denied: number;
    auto_approved: number;
    median_minutes: number | null;
    p95_minutes: number | null;
    pending_now: number;
    overdue_now: number;
    oldest_pending_at: string | null;
  };
  never_uploaded: number;
  never_uploaded_accounts: { user_id: string; approved_at: string | null; last_seen_at: string | null }[];
}

// ── Quality ──

export interface CountRow {
  key: string;
  count: number;
}

export interface QualityMetrics {
  days: number;
  totals: {
    answers: number;
    with_stats: number;
    errors: number;
    zero_citations: number;
    citations_dropped: number;
    citations_kept: number;
    no_relevant: number;
    rated: number;
  };
  ratings: CountRow[];
  users: { user_id: string; answers: number; errors: number; zero_citations: number; no_relevant: number; rated: number; avg_rating: number | null }[];
  metadata_by_user: { user_id: string; papers: number; with_doi: number; complete: number }[];
  gaps_by_scope: GapRow[];
  gaps_by_collection: GapRow[];
}

/** How often answers asked of one scope found no relevant source. */
export interface GapRow {
  key: string;
  label?: string;
  owner?: string;
  answers: number;
  no_relevant: number;
}

// ── Reliability & cost ──

export interface RouteSummary {
  route: string;
  method: string;
  requests: number;
  errors_4xx: number;
  errors_5xx: number;
  rate_limited: number;
  error_rate: number;
  avg_ms: number;
  p50_ms: number;
  p95_ms: number;
  p99_ms: number;
}

export interface CostRow {
  key: string;
  cost_micros: number;
  tokens: number;
  events: number;
}

export interface ReliabilityMetrics {
  hours: number;
  requests: { routes: RouteSummary[]; hourly: { bucket: string; requests: number; errors_5xx: number; p95_ms: number }[]; latency_edges_ms: number[] };
  queues: { name: string; depth: number; claimed: number; oldest: string | null; retried: number }[];
  breakers: { name: string; state: string; trips: number; last_trip?: string | null; open_until?: string | null }[];
  cost: {
    currency?: string;
    month_to_date_micros: number;
    projected_micros: number;
    previous_month_micros: number;
    budget_micros: number;
    month_fraction: number;
    active_users_30d: number;
    answers_mtd: number;
    per_active_user_micros: number;
    per_answer_micros: number;
    by_operation: CostRow[];
    top_users: CostRow[];
  };
  snapshots: { day: string; db_bytes: number; stored_pdf_bytes: number; chunk_count: number; document_count: number; user_count: number }[];
  storage: { user_id: string; used_bytes: number; limit_bytes: number }[];
}

export interface Attention {
  pending_users: number;
  overdue_users: number;
  failed_jobs_24h: number;
  stalled_queues: number;
  open_breakers: number;
  over_budget: boolean;
  users_over_quota: number;
  /** ISO code of every cost the console shows. */
  cost_currency?: string;
}

// ── Ingest ──

export interface FailedJob {
  id: string;
  user_id: string;
  type: string;
  status: "failed" | "abandoned";
  error: string;
  updated_at: string;
}

export interface IngestHealth {
  days: number;
  pdf_queue_depth: number;
  oldest_pdf_queued: string | null;
  pdf_failures: CountRow[];
  job_failures: CountRow[];
  failed: FailedJob[];
  failed_total: number;
  dismissed: number;
}

// ── Answer latency ──

export interface LatencyDist {
  count: number;
  p50: number;
  p90: number;
  p95: number;
  max: number;
  avg: number;
}

export interface LatencyPhase extends LatencyDist {
  key: string;
  /** Part of the summed time of every answer in the window. */
  share: number;
}

export interface LatencyAnswer {
  id: string;
  user_id: string;
  created_at: string;
  pipeline: string;
  follow_up: boolean;
  total: number;
  /** Stage durations in ms, plus first_text and total. */
  timings: Record<string, number>;
  /** When each stage began, ms from the start; absent on older answers. */
  offsets?: Record<string, number>;
}

export interface LatencyMetrics {
  days: number;
  pipeline: string;
  answers: number;
  total: LatencyDist;
  first_text: LatencyDist;
  warming: LatencyDist;
  phases: LatencyPhase[];
  pipelines: (LatencyDist & { pipeline: string })[];
  daily: { date: string; answers: number; p50: number; p95: number; phases: Record<string, number> }[];
  slowest: LatencyAnswer[];
  recent: LatencyAnswer[];
}

/** Chunks, pages and file sizes per document and per account, against the
 *  per-document embedding limit. Counters and opaque ids only. */
export interface ChunkDistribution {
  count: number;
  mean: number;
  p50: number;
  p90: number;
  p99: number;
  max: number;
}

export interface ChunkBucket {
  label: string;
  min: number;
  /** -1 for no upper bound. */
  max: number;
  count: number;
}

export interface ChunkUserRow {
  user_id: string;
  documents: number;
  with_pdf: number;
  chunks: number;
  mean_chunks: number;
  max_chunks: number;
  not_embedded: number;
  too_large: number;
  bytes: number;
  pages: number;
}

export interface ChunkDocRow {
  id: string;
  user_id: string;
  chunks: number;
  pages: number;
  bytes: number;
  embedding_skipped: string;
  import_state: string;
  has_pdf: boolean;
  created_at: string;
}

export interface ChunkStats {
  threshold: number;
  near_limit_at: number;
  summary: {
    documents: number;
    with_pdf: number;
    embedded: number;
    too_large: number;
    skipped_other: number;
    unexplained: number;
    importing: number;
    no_pdf: number;
    near_limit: number;
    total_chunks: number;
    total_bytes: number;
    total_pages: number;
    users: number;
  };
  chunks: ChunkDistribution;
  file_bytes: ChunkDistribution;
  pages: ChunkDistribution;
  chunk_histogram: ChunkBucket[];
  size_histogram: ChunkBucket[];
  top_users: ChunkUserRow[];
  largest_documents: ChunkDocRow[];
  not_embedded: ChunkDocRow[];
}
