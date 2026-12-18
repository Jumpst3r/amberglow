// Shared wording for batch imports (a Zotero library, a .bib/.ris file) as the
// importing tray shows them.

import type { BatchImportPreview, BatchImportProgress, UploadJob } from "../types/library";

/** What the umbrella job is doing, by its stage. Present tense, no ellipsis:
 *  the tray's spinner already says it is ongoing. */
const BATCH_STAGE_LABELS: Record<string, string> = {
  queued: "Waiting to start",
  loading: "Loading upload",
  unzipping: "Extracting archive",
  parsing: "Reading library",
  previewing: "Checking what’s new",
  awaiting_confirm: "Ready to import",
  matching: "Checking for duplicates",
  awaiting_review: "Waiting for your review",
  importing: "Adding papers",
  completed: "Finishing up",
  done: "Complete",
  failed: "Failed",
};

export function batchStageLabel(stage: string): string {
  return BATCH_STAGE_LABELS[stage] ?? "Working";
}

/** "Zotero library" / "Reference file", for the row's title. */
export function batchSourceLabel(job: Pick<UploadJob, "type">): string {
  return job.type === "refimport" ? "Reference file" : "Zotero library";
}

/** A batch import that has stopped to wait for its owner. */
export function batchAwaitsOwner(job: Pick<UploadJob, "stage">): boolean {
  return job.stage === "awaiting_confirm" || job.stage === "awaiting_review";
}

/** The preview as short phrases: ["272 new", "40 already in library", …]. */
export function previewTally(p?: BatchImportPreview): string[] {
  if (!p) return [];
  const out: string[] = [];
  const fresh = p.total - p.duplicates;
  out.push(`${fresh} new`);
  if (p.duplicates > 0) out.push(`${p.duplicates} already in library`);
  if (p.with_pdf > 0) out.push(p.snapshots ? `${p.with_pdf} with PDF (${p.snapshots} from web snapshots)` : `${p.with_pdf} with PDF`);
  if (p.without_pdf > 0) out.push(`${p.without_pdf} without PDF`);
  if (p.notes > 0) out.push(`${p.notes} note${p.notes === 1 ? "" : "s"}`);
  if (p.collections > 0) out.push(`${p.collections} collection${p.collections === 1 ? "" : "s"}`);
  if (p.tags > 0) out.push(`${p.tags} tag${p.tags === 1 ? "" : "s"}`);
  if (p.missing_files) out.push(missingFilesPhrase(p.missing_files));
  return out;
}

/** Papers the import has put in the library so far. */
export function batchAdded(b?: BatchImportProgress): number {
  return b ? b.with_pdf + b.references : 0;
}

/** The outcome line of a finished batch import. */
export function batchDoneText(b?: BatchImportProgress): string {
  const added = batchAdded(b);
  if (added === 0) return "No new papers added";
  return added === 1 ? "Added 1 paper" : `Added ${added} papers`;
}

/** The tally as short phrases, zeros left out:
 *  ["12 with PDF (3 open-access)", "30 without PDF", "4 already in library"]. */
export function batchTally(b?: BatchImportProgress): string[] {
  if (!b) return [];
  const out: string[] = [];
  if (b.with_pdf > 0) {
    const from: string[] = [];
    if (b.fetched_pdf > 0) from.push(`${b.fetched_pdf} open-access`);
    if (b.snapshot_pdf) from.push(`${b.snapshot_pdf} from web snapshots`);
    out.push(from.length > 0 ? `${b.with_pdf} with PDF (${from.join(", ")})` : `${b.with_pdf} with PDF`);
  }
  if (b.references > 0) out.push(`${b.references} without PDF`);
  if (b.merged) out.push(`${b.merged} merged into ${b.merged === 1 ? "an existing paper" : "existing papers"}`);
  if (b.duplicates > 0) out.push(`${b.duplicates} already in library`);
  return out;
}

/** "3 files not in the export": attachments Zotero listed but did not write
 *  out (never downloaded, or linked from elsewhere on disk). */
export function missingFilesPhrase(n: number): string {
  return `${n} file${n === 1 ? "" : "s"} not in the export`;
}

export function formatBatchETA(seconds: number): string {
  if (!isFinite(seconds) || seconds <= 0) return "";
  if (seconds < 60) return `~${Math.max(1, Math.round(seconds))}s left`;
  const m = Math.floor(seconds / 60);
  const s = Math.round(seconds % 60);
  if (m < 60) return s > 0 ? `~${m}m ${s}s left` : `~${m}m left`;
  const h = Math.floor(m / 60);
  const mm = m % 60;
  return mm > 0 ? `~${h}h ${mm}m left` : `~${h}h left`;
}

/** How far a batch import has got, 0–1. Stages before "importing" sit near
 *  the start of the bar; they are quick next to adding the papers. */
export function batchFraction(job: UploadJob): number {
  if (job.stage === "done") return 1;
  const b = job.batch;
  if (job.stage === "importing" && b && b.total > 0) {
    return 0.05 + 0.95 * Math.min(1, b.processed / b.total);
  }
  return job.stage === "queued" ? 0.01 : 0.03;
}

/** The short status for the tray's collapsed header and the row's meta line. */
export function batchProgressText(job: UploadJob): string {
  const b = job.batch;
  if (job.stage === "awaiting_confirm" && b?.preview) return `${b.preview.total - b.preview.duplicates} new · waiting for you`;
  if (job.stage === "awaiting_review") {
    // The entries new to the library go in while the duplicates wait.
    const added = batchAdded(b);
    const review = `${b?.conflicts ?? 0} to review`;
    return added > 0 ? `${review} · ${added} added` : review;
  }
  if (job.stage === "importing" && b && b.total > 0) return `${b.processed} of ${b.total}`;
  return batchStageLabel(job.stage);
}
