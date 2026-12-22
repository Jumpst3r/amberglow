import { useJobsOptional } from "../../hooks/JobsContext";
import { useDocuments } from "../../lib/documentsStore";
import { failureReason } from "../../lib/importFailure";
import { rangeFor } from "./UploadProgress";

/** A paper sent to the importer from the link field. */
export interface LinkImport {
  jobId: string;
  docId?: string;
  /** What the reader pasted: it stands in until the paper has a title. */
  source: string;
}

/**
 * One imported link, from the moment it is accepted to its outcome. Reads the
 * import jobs the app already follows, so it says the same as the tray.
 */
export default function LinkImportRow({ item }: { item: LinkImport }) {
  const job = useJobsOptional()?.allJobs.find((j) => j.id === item.jobId);
  const { documents } = useDocuments();
  const doc = item.docId ? documents.find((d) => d.id === item.docId) : undefined;

  // The paper is listed while its job is still saving, so the job decides;
  // one that has left the job list is told by its paper.
  const failed = job?.stage === "failed";
  const done = !failed && (job ? job.stage === "done" : !!doc);
  const title = doc?.description || job?.description || item.source;
  const filed = (doc?.collections?.length ? doc.collections : doc?.collection ? [doc.collection] : [])
    .map((path) => path.split("/").join(" › "));

  let status: string;
  if (failed) status = /cancell?ed/i.test(job?.error ?? "") ? "Import canceled" : `Couldn't import: ${failureReason(job?.error)}`;
  else if (done) status = !doc ? "Added" : `Added to ${filed.length > 0 ? filed.join(", ") : "your main library"}`;
  else status = job ? rangeFor(job.stage).label : "Importing…";

  return (
    <li className={`import-link__job import-link__job--${failed ? "failed" : done ? "done" : "working"}`}>
      <span className="import-link__job-icon" aria-hidden="true">
        {!failed && !done ? <span className="spinner" /> : (
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
            {done
              ? <polyline points="20 6 9 17 4 12" />
              : <><circle cx="12" cy="12" r="10" /><line x1="12" y1="8" x2="12" y2="12" /><line x1="12" y1="16" x2="12.01" y2="16" /></>}
          </svg>
        )}
      </span>
      <span className="import-link__job-copy">
        <span className="import-link__job-title" title={title}>{title}</span>
        <span className="import-link__job-status" role="status">{status}</span>
      </span>
    </li>
  );
}
