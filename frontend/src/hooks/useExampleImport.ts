import { useCallback } from "react";
import { useJobsOptional } from "./JobsContext";
import { importExampleCollection, useExampleImportState, type ExampleImportState } from "../lib/exampleCollection";

/**
 * Starts the example shelf from wherever it is offered: the empty library,
 * and the ask screens a new account reaches before it has any papers.
 *
 * Placeholder cards go up through the import queue at once, so the library
 * shows the papers arriving rather than nothing at all.
 */
export function useExampleImport(): { state: ExampleImportState; start: () => void } {
  const jobs = useJobsOptional();
  const state = useExampleImportState();
  const onQueued = jobs?.handleFileQueued;
  const onFailed = jobs?.handleFileFailed;
  const start = useCallback(() => {
    void importExampleCollection({ onQueued, onFailed });
  }, [onQueued, onFailed]);
  return { state, start };
}
