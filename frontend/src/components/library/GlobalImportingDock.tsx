import { useState } from "react";
import ImportingTray from "./ImportingTray";
import { UploadProgressModal } from "./UploadProgress";
import RefImportReviewModal from "./RefImportReviewModal";
import { useJobs } from "../../hooks/JobsContext";
import { useFirstImportShown } from "../../lib/firstImportView";

// App-level mount point for the importing dock. Pulls all state from the
// JobsContext so the dock stays alive across route changes (library,
// citations, search, conversation, etc.).
export default function GlobalImportingDock() {
  const jobs = useJobs();
  const shownOnPage = useFirstImportShown();
  const [progressFileName, setProgressFileName] = useState<string | null>(null);
  const [reviewJobId, setReviewJobId] = useState<string | null>(null);
  const modalJob = progressFileName
    ? jobs.allJobs.find((j) => j.file_name === progressFileName) ?? null
    : null;

  return (
    <>
      {/* While a new account's example shelf is arriving, the onboarding
          progress view is the one place that says so; the dock comes back
          for everything after it. */}
      {!jobs.exampleShelf.active && (
        <ImportingTray
          placeholderCards={jobs.placeholderCards}
          jobByFileName={jobs.jobByFileName}
          allJobs={jobs.allJobs}
          onProgressModalOpen={setProgressFileName}
          onCancelJob={jobs.handleCancel}
          onRetryJob={jobs.handleRetry}
          batchJobs={jobs.batchJobs}
          onDismissBatch={jobs.dismissBatchJob}
          onConfirmBatch={jobs.confirmBatchJob}
          onReviewBatch={setReviewJobId}
          shownOnPage={shownOnPage}
        />
      )}
      {reviewJobId && (
        <RefImportReviewModal
          jobId={reviewJobId}
          onClose={() => setReviewJobId(null)}
          onSubmitted={jobs.refreshJobs}
        />
      )}
      {progressFileName && (
        <UploadProgressModal
          fileName={progressFileName}
          job={modalJob}
          onClose={() => setProgressFileName(null)}
          onRetry={jobs.handleRetry}
        />
      )}
    </>
  );
}
