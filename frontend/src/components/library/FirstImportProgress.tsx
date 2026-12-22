import { useJobsOptional } from "../../hooks/JobsContext";
import { useAnnounceFirstImport } from "../../lib/firstImportView";
import { EXAMPLE_FIRST_QUESTION } from "../../lib/firstQuestion";
import { stageProgressMidpoint } from "./UploadProgress";

/** How a pipeline stage reads to someone who has never seen the pipeline. */
function stageLabel(stage: string | undefined): string {
  switch (stage) {
    case undefined: return "Fetching";
    case "queued": return "Waiting its turn";
    case "processing":
    case "extracting": return "Reading the text";
    case "embedding":
    case "indexing": return "Preparing for questions";
    case "saving": return "Almost ready";
    default: return "Working";
  }
}

const ROWS_SHOWN = 8;

const EXAMPLE_QUESTIONS = [
  EXAMPLE_FIRST_QUESTION,
  "What goes into Kimera's 3D dynamic scene graph?",
  "How does memory help parse a video scene frame to frame?",
];
const ONE_PAPER_QUESTIONS = [
  "What are the main claims of this paper, and what evidence supports them?",
  "Which methods does it use, and what are their limits?",
];
const OWN_QUESTIONS = [
  "What are the main claims of these papers, and what evidence supports them?",
  "Which methods do they use, and what are their limits?",
  "Where do these papers disagree with one another?",
];

interface Row {
  key: string;
  title: string;
  label: string;
  /** 0..1 through the pipeline. */
  progress: number;
  state: "working" | "ready" | "failed";
  /** The import job, once there is one to cancel. */
  jobId?: string;
}

/**
 * The library while a new account's very first papers are still being
 * imported.
 *
 * Says what is happening to each paper and what the reader can do once it is
 * done, instead of an empty list while the first import runs.
 *
 * For papers of the reader's own it only stands in for an empty list: the
 * first one to land brings the real list back, with the rest in the dock.
 * The example shelf is different. It is one thing being set up, so this view
 * stays until every paper on it is in, counting them off.
 *
 * Either way the dock stands down for as long as this shows the same papers
 * (lib/firstImportView), so each row can cancel its import as the dock's do.
 */
export default function FirstImportProgress() {
  const jobs = useJobsOptional();
  const shelf = jobs?.exampleShelf;
  const cards = jobs?.placeholderCards ?? [];
  const isExample = !!shelf?.active;
  useAnnounceFirstImport(isExample || cards.length > 0);
  if (!isExample && cards.length === 0) return null;

  let rows: Row[];
  let hidden = 0;
  if (isExample) {
    rows = shelf.rows.map(({ paper, status, stage }) => ({
      key: paper.arxivId,
      title: paper.title,
      label: status === "ready" ? "Ready" : status === "failed" ? "Couldn't import" : stageLabel(stage),
      progress: status === "ready" ? 1 : status === "failed" ? 0 : stage ? stageProgressMidpoint(stage) : 0.03,
      state: status === "ready" ? "ready" : status === "failed" ? "failed" : "working",
    }));
  } else {
    rows = cards.slice(0, ROWS_SHOWN).map((card) => {
      const job = jobs?.jobByFileName.get(card.fileName);
      return {
        key: card.localId,
        title: card.title || card.fileName,
        label: stageLabel(job?.stage),
        progress: job ? stageProgressMidpoint(job.stage) : 0.03,
        state: "working",
        jobId: job?.id,
      };
    });
    hidden = cards.length - rows.length;
  }

  const many = isExample || cards.length > 1;
  const questions = isExample ? EXAMPLE_QUESTIONS : many ? OWN_QUESTIONS : ONE_PAPER_QUESTIONS;
  const ready = rows.filter((r) => r.state === "ready").length;
  const settled = rows.filter((r) => r.state !== "working").length;
  const overall = rows.length ? rows.reduce((sum, r) => sum + (r.state === "failed" ? 1 : r.progress), 0) / rows.length : 0;

  return (
    <section className="first-import" aria-labelledby="first-import-title">
      <h2 id="first-import-title" className="first-import__title">
        {isExample ? "Loading the example papers" : many ? `Reading your ${cards.length} papers` : "Reading your paper"}
      </h2>
      <p className="first-import__sub">
        {isExample
          ? "Usually under a minute."
          : many
            ? "Papers appear as they finish. Usually a minute or two."
            : "Usually under a minute."}
      </p>

      {isExample && (
        <div className="first-import__overall">
          <div
            className="first-import__overall-bar"
            role="progressbar"
            aria-label="Example papers imported"
            aria-valuemin={0}
            aria-valuemax={rows.length}
            aria-valuenow={settled}
            aria-valuetext={`${ready} of ${rows.length} papers ready`}
          >
            <span style={{ width: `${Math.round(overall * 100)}%` }} />
          </div>
          <p className="first-import__overall-count" role="status">
            {ready} of {rows.length} ready
          </p>
        </div>
      )}

      <ul className="first-import__rows" aria-label="Papers being imported">
        {rows.map((row) => (
          <li key={row.key} className={`first-import__row first-import__row--${row.state}`}>
            <span className="first-import__row-title" title={row.title}>{row.title}</span>
            <span className="first-import__row-stage">{row.label}</span>
            {row.jobId && (
              <button
                type="button"
                className="first-import__cancel"
                onClick={() => void jobs?.handleCancel(row.jobId!)}
                aria-label={`Cancel ${row.title}`}
                title="Cancel"
              >
                <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
                </svg>
              </button>
            )}
            <span className="first-import__bar" aria-hidden="true">
              <span style={{ width: `${Math.round(row.progress * 100)}%` }} />
            </span>
          </li>
        ))}
        {hidden > 0 && <li className="first-import__row first-import__row--more">and {hidden} more</li>}
      </ul>

      <div className="first-import__next">
        <p className="first-import__next-label">{many ? "Once they are in, ask things like" : "Once it is in, ask things like"}</p>
        <ul className="first-import__questions">
          {questions.map((q) => <li key={q}>{q}</li>)}
        </ul>
        <p className="first-import__next-hint">
          You can leave this page.
        </p>
      </div>
    </section>
  );
}
