// ── Import progress tracking for the importing tray ─────────────
//
// Progress follows an import *session*: every file seen since the tray last
// went idle stays in the denominator, a file counts as complete once it leaves
// the tray, and a file in flight moves through its stage on the backend's count
// (pages parsed while extracting, chunks embedded while embedding) where
// there is one, and on timings learned from earlier files between counts.
//
// The same inputs drive the remaining-time estimate: the in-flight files'
// remaining work and the queued files' whole work are scheduled across as
// many pipelines as the session has been seen to run at once.

/** Stages in which the ingestion pipeline is doing work on a file. Queued is
 *  waiting for a pipeline; at "saving" the paper is in the library and its
 *  placeholder leaves the tray. */
const WORK_STAGES = ["extracting", "embedding", "indexing"] as const;
type WorkStage = (typeof WORK_STAGES)[number];

export type StageTimings = Record<WorkStage, number>;

/** Starting guesses (ms), replaced by what this browser has observed. */
export const DEFAULT_TIMINGS: StageTimings = {
  extracting: 25_000,
  embedding: 30_000,
  indexing: 6_000,
};

const TIMINGS_KEY = "import-timings:v1";
/** Weight of a new observation in the running average. */
const LEARN_RATE = 0.3;
/** Observations outside this range are noise (a tab asleep, a clock jump). */
const MIN_SAMPLE_MS = 200;
const MAX_SAMPLE_MS = 30 * 60_000;

function normalizeStage(stage: string): string {
  return stage === "processing" ? "extracting" : stage;
}

function isWorkStage(stage: string): stage is WorkStage {
  return (WORK_STAGES as readonly string[]).includes(stage);
}

export function totalWorkMs(t: StageTimings): number {
  return WORK_STAGES.reduce((acc, s) => acc + t[s], 0);
}

function loadTimings(): StageTimings {
  try {
    const raw = typeof window !== "undefined" ? window.localStorage.getItem(TIMINGS_KEY) : null;
    if (!raw) return { ...DEFAULT_TIMINGS };
    const parsed = JSON.parse(raw) as Partial<StageTimings>;
    const out = { ...DEFAULT_TIMINGS };
    for (const s of WORK_STAGES) {
      const v = parsed[s];
      if (typeof v === "number" && Number.isFinite(v) && v >= MIN_SAMPLE_MS && v <= MAX_SAMPLE_MS) out[s] = v;
    }
    return out;
  } catch {
    return { ...DEFAULT_TIMINGS };
  }
}

function saveTimings(t: StageTimings) {
  try { window.localStorage.setItem(TIMINGS_KEY, JSON.stringify(t)); } catch { /* storage may be unavailable */ }
}

/** Folds one observed stage duration into the timings. */
export function learnStage(t: StageTimings, stage: WorkStage, ms: number): StageTimings {
  if (!(ms >= MIN_SAMPLE_MS && ms <= MAX_SAMPLE_MS)) return t;
  return { ...t, [stage]: t[stage] + LEARN_RATE * (ms - t[stage]) };
}

// ── Per-file progress ───────────────────────────────────────────

/** Share of a stage's expected time treated as elapsed. Linear up to 90% at
 *  the expected duration, then easing toward (never reaching) 100%, so a
 *  slow file keeps moving without running into the next stage. */
function stageShare(elapsedMs: number, expectedMs: number): number {
  if (expectedMs <= 0) return 1;
  const r = Math.max(0, elapsedMs) / expectedMs;
  if (r <= 1) return 0.9 * r;
  return 0.9 + 0.1 * (1 - Math.exp(-(r - 1)));
}

/** Share of a stage the backend's count can vouch for. Past the last page,
 *  extraction still reads links and asks a model for the paper's metadata;
 *  past the last chunk, embedding builds the keyword vectors. */
const COUNTED_SHARE: Record<WorkStage, number> = {
  extracting: 0.7,
  embedding: 0.95,
  indexing: 1,
};

/** Counted work in [0, 1] for this stage, or null when none was reported. */
function countedFraction(stage: WorkStage, reported?: ReportedProgress): number | null {
  if (!reported || normalizeStage(reported.stage) !== stage || reported.total <= 0) return null;
  return Math.min(1, Math.max(0, reported.done / reported.total));
}

/** How far into its current stage a file is, in [0, 1). The backend's count
 *  of pages or chunks sets a floor; time keeps it moving between counts and
 *  through the part of the stage that is not counted. */
function stageProgress(stage: WorkStage, msInStage: number, t: StageTimings, reported?: ReportedProgress): number {
  const byTime = stageShare(msInStage, t[stage]);
  const counted = countedFraction(stage, reported);
  if (counted === null) return byTime;
  return Math.min(0.99, Math.max(byTime, counted * COUNTED_SHARE[stage]));
}

/** A file's progress in [0, 1] from its stage, time in it, and the count
 *  the backend reported for it. */
export function fileFraction(stage: string, msInStage: number, t: StageTimings, reported?: ReportedProgress): number {
  const s = normalizeStage(stage);
  if (s === "queued") return 0;
  if (!isWorkStage(s)) return 1; // saving, done, failed: nothing left to wait on
  const total = totalWorkMs(t);
  let before = 0;
  for (const w of WORK_STAGES) {
    if (w === s) break;
    before += t[w];
  }
  return (before + t[s] * stageProgress(s, msInStage, t, reported)) / total;
}

/** Time left in the current stage. From the clock alone, the expected time
 *  less what has passed (an overdue stage gets a quarter of its expected time
 *  again: it has not finished). With a count, the rate so far projects the
 *  counted part, trusted more the further the count has got. */
function stageRemainingMs(stage: WorkStage, msInStage: number, t: StageTimings, reported?: ReportedProgress): number {
  const byTime = Math.max(t[stage] - msInStage, t[stage] * 0.25);
  const counted = countedFraction(stage, reported);
  if (counted === null || counted <= 0 || msInStage < 1000) return byTime;
  const share = COUNTED_SHARE[stage];
  const byRate = (msInStage * (1 - counted)) / counted + t[stage] * (1 - share);
  return counted * byRate + (1 - counted) * byTime;
}

/** Expected work left on a file (ms). */
export function fileRemainingMs(stage: string, msInStage: number, t: StageTimings, reported?: ReportedProgress): number {
  const s = normalizeStage(stage);
  if (s === "queued") return totalWorkMs(t);
  if (!isWorkStage(s)) return 0;
  let rem = 0;
  let reached = false;
  for (const w of WORK_STAGES) {
    if (w === s) {
      reached = true;
      rem += stageRemainingMs(w, msInStage, t, reported);
    } else if (reached) {
      rem += t[w];
    }
  }
  return rem;
}

/** Time until every job finishes when `parallel` pipelines take them in
 *  order: the in-flight remainders first, then each queued file whole. */
export function scheduleMakespan(inFlightMs: number[], queuedMs: number[], parallel: number): number {
  const lanes = Math.max(1, Math.floor(parallel));
  const free = new Array<number>(lanes).fill(0);
  const take = (ms: number) => {
    let k = 0;
    for (let i = 1; i < lanes; i++) if (free[i] < free[k]) k = i;
    free[k] += ms;
  };
  // Longest first keeps the lanes even, as the pipelines that already hold
  // these files would.
  [...inFlightMs].sort((a, b) => b - a).forEach(take);
  queuedMs.forEach(take);
  return Math.max(...free);
}

// ── Session tracking ────────────────────────────────────────────

/** The backend's count for a stage (pages parsed, chunks embedded). */
interface ReportedProgress {
  stage: string;
  done: number;
  total: number;
}

interface ObservedRow {
  /** Stable per file across job retries and failed-row swaps. */
  key: string;
  stage: string;
  /** Server-side creation time of the job, when known. */
  createdAt?: number;
  reported?: ReportedProgress;
}

interface TrackedFile {
  stage: string;
  /** When this stage was first observed. */
  stageSince: number;
  /** Whether the stage was seen starting (not already under way on load):
   *  only then is its duration a fair sample to learn from. */
  stageSeenStarting: boolean;
  createdAt?: number;
  reported?: ReportedProgress;
  settled?: "done" | "failed";
}

export interface ImportSession {
  startedAt: number;
  files: Map<string, TrackedFile>;
  maxParallel: number;
  timings: StageTimings;
}

export function newSession(now: number, timings: StageTimings = loadTimings()): ImportSession {
  return { startedAt: now, files: new Map(), maxParallel: 1, timings };
}

/** Folds the rows currently in the tray into the session. A tracked file
 *  absent from them has finished (its paper is in the library); one whose
 *  row is failed has settled as failed. Returns the session to keep, which
 *  is a fresh one when new files arrive after everything had settled. */
export function observe(session: ImportSession, rows: ObservedRow[], now: number, persist = true): ImportSession {
  const active = rows.filter((r) => r.stage !== "failed");
  const allSettled = [...session.files.values()].every((f) => f.settled);
  if (allSettled && active.some((r) => !session.files.has(r.key) || session.files.get(r.key)!.settled)) {
    session = newSession(now, session.timings);
  }

  const present = new Map(rows.map((r) => [r.key, r]));
  let timings = session.timings;
  const learnFrom = (f: TrackedFile, until: number) => {
    const s = normalizeStage(f.stage);
    if (f.stageSeenStarting && isWorkStage(s)) timings = learnStage(timings, s, until - f.stageSince);
  };

  for (const r of active) {
    const stage = normalizeStage(r.stage);
    const f = session.files.get(r.key);
    if (!f || f.settled) {
      // A retried file comes back as queued and starts over.
      session.files.set(r.key, { stage, stageSince: now, stageSeenStarting: false, createdAt: r.createdAt, reported: r.reported });
      continue;
    }
    if (f.stage !== stage) {
      learnFrom(f, now);
      session.files.set(r.key, { ...f, stage, stageSince: now, stageSeenStarting: true, reported: r.reported });
    } else if (r.reported !== f.reported) {
      session.files.set(r.key, { ...f, reported: r.reported });
    }
  }

  for (const [key, f] of session.files) {
    if (f.settled) continue;
    const row = present.get(key);
    if (row && row.stage !== "failed") continue;
    if (!row) learnFrom(f, now);
    session.files.set(key, { ...f, settled: row ? "failed" : "done", stageSince: now });
  }

  const working = active.filter((r) => isWorkStage(normalizeStage(r.stage))).length;
  session.maxParallel = Math.max(session.maxParallel, working);

  if (timings !== session.timings) {
    session.timings = timings;
    if (persist) saveTimings(timings);
  }
  return session;
}

interface SessionSummary {
  /** Files in this session, finished ones included. */
  total: number;
  done: number;
  failed: number;
  /** Mean progress over every file in the session, in [0, 1]. */
  fraction: number;
  /** Expected time until the last file finishes (ms); 0 when idle. */
  remainingMs: number;
  /** Whether remainingMs is worth showing: some file in flight is moving
   *  through its stage on the clock or on the backend's count. While every
   *  file is queued, or every one in flight has overrun its stage with no
   *  count to go on, the estimate would stand still while time passes, so it
   *  is better left unsaid. */
  estimating: boolean;
  /** Earliest start among the session's files. */
  startedAt: number;
}

export function summarize(session: ImportSession, now: number): SessionSummary {
  const t = session.timings;
  let done = 0, failed = 0, sum = 0;
  let estimating = false;
  const inFlight: number[] = [];
  const queued: number[] = [];
  let startedAt = session.startedAt;
  for (const f of session.files.values()) {
    if (f.createdAt && f.createdAt < startedAt) startedAt = f.createdAt;
    if (f.settled) {
      sum += 1;
      if (f.settled === "done") done += 1; else failed += 1;
      continue;
    }
    const inStage = now - f.stageSince;
    sum += fileFraction(f.stage, inStage, t, f.reported);
    const stage = normalizeStage(f.stage);
    if (stage === "queued") queued.push(totalWorkMs(t));
    else {
      inFlight.push(fileRemainingMs(f.stage, inStage, t, f.reported));
      if (isWorkStage(stage) && (inStage < t[stage] || countedFraction(stage, f.reported) !== null)) estimating = true;
    }
  }
  const total = session.files.size;
  const parallel = Math.max(session.maxParallel, inFlight.length, 1);
  const remainingMs = inFlight.length + queued.length > 0 ? scheduleMakespan(inFlight, queued, parallel) : 0;
  return { total, done, failed, fraction: total > 0 ? sum / total : 0, remainingMs, estimating, startedAt };
}

/** Progress of one file still in the tray (for its row's bar). */
export function trackedFileFraction(session: ImportSession, key: string, now: number): number | null {
  const f = session.files.get(key);
  if (!f) return null;
  if (f.settled) return 1;
  return fileFraction(f.stage, now - f.stageSince, session.timings, f.reported);
}

// ── Batch imports (Zotero, .bib/.ris) ───────────────────────────

export interface BatchRate { since: number; processedAtSince: number }

/** Remaining time for a batch import from its item rate since it was first
 *  seen advancing; null until a few items give a rate worth quoting. */
export function batchRemainingMs(rate: BatchRate | undefined, processed: number, total: number, now: number): number | null {
  if (!rate || total <= 0) return null;
  const items = processed - rate.processedAtSince;
  const elapsed = now - rate.since;
  if (items < 3 || elapsed < 3000) return null;
  return ((total - processed) * elapsed) / items;
}

// ── Display ─────────────────────────────────────────────────────

/** Moves the shown estimate toward a new one: counts down with the clock,
 *  then closes a third of any gap, so a stage change nudges it rather than
 *  making it jump. A much larger new value (files added) is taken at once. */
export function smoothEta(prevShown: number | null, elapsedSinceMs: number, raw: number): number {
  if (prevShown === null || raw <= 0) return raw;
  const counted = Math.max(0, prevShown - elapsedSinceMs);
  if (raw > counted * 1.5 + 30_000) return raw;
  return counted + (raw - counted) / 3;
}

/** "~45s", "~3m 20s", "~1h 5m": coarser as the estimate grows, so it does
 *  not claim more precision than it has. */
export function formatEta(ms: number): string {
  const s = Math.max(0, ms / 1000);
  const fives = Math.max(5, Math.ceil(s / 5) * 5);
  if (fives < 60) return `${fives}s`;
  if (s < 600) {
    const r = Math.round(s / 10) * 10;
    const m = Math.floor(r / 60);
    const rem = r % 60;
    return rem === 0 ? `${m}m` : `${m}m ${rem}s`;
  }
  const m = Math.round(s / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  const rm = m % 60;
  return rm === 0 ? `${h}h` : `${h}h ${rm}m`;
}
