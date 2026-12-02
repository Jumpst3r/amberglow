import { createContext, useContext, type ReactNode } from "react";
import type { UserDocument } from "../types/library";
import { useLibraryJobs } from "./useLibraryJobs";

type JobsValue = ReturnType<typeof useLibraryJobs>;

const JobsContext = createContext<JobsValue | null>(null);

interface JobsProviderProps {
  documents: UserDocument[];
  onDocumentsChange: () => void;
  children: ReactNode;
}

export function JobsProvider({ documents, onDocumentsChange, children }: JobsProviderProps) {
  const jobs = useLibraryJobs(documents, onDocumentsChange);
  return <JobsContext.Provider value={jobs}>{children}</JobsContext.Provider>;
}

// eslint-disable-next-line react-refresh/only-export-components
export function useJobs(): JobsValue {
  const ctx = useContext(JobsContext);
  if (!ctx) {
    throw new Error("useJobs must be used inside <JobsProvider>");
  }
  return ctx;
}

// Optional variant for places that may render outside the provider (rare).
// eslint-disable-next-line react-refresh/only-export-components
export function useJobsOptional(): JobsValue | null {
  return useContext(JobsContext);
}
