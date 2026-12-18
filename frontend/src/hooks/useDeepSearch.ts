import { useEffect, useRef, useState } from "react";
import { authFetch } from "../lib/authFetch";

export interface SearchHit {
  id: string;
  file_name: string;
  description: string;
  authors: string;
  venue: string;
  pub_year: string;
  doi: string;
  collection: string;
  rank: number;
  /** Where the query matched: "metadata", "abstract", "notes", "highlights", "tags". */
  matched_in: string[];
  /** Excerpt around the match in the notes, highlights or tags, with
   *  [[hl]]…[[/hl]] around the matched terms. */
  snippet?: string;
  /** The passage of the abstract the query landed in, marked up the same
   *  way, with "…" where it is cut. */
  abstract_snippet?: string;
}

/** One of the reader's notes or highlights that matches the query. */
export interface AnnotationHit {
  kind: "note" | "highlight";
  /** The highlight's id; the paper's for a note. */
  id: string;
  document_id: string;
  document_title: string;
  authors: string;
  pub_year: string;
  /** 1-based page of a highlight; 0 for a note. */
  page: number;
  color?: string;
  /** The matching passage, with [[hl]]…[[/hl]] around the matched terms. */
  snippet: string;
  /** A highlight's own comment, marked up the same way. */
  comment?: string;
  updated_at: string;
}

/** Below this, a query matches too much to be worth a round trip. Notes and
 *  highlights are matched on word prefixes, so two letters already narrow. */
const MIN_QUERY_LENGTH = 2;
const DEBOUNCE_MS = 250;

interface DeepSearchState {
  hits: SearchHit[];
  /** Matching notes and highlights, one per annotation (see AnnotationHit). */
  annotations: AnnotationHit[];
  loading: boolean;
  /** Set when the search could not run, so the UI can say so rather than
   *  showing an empty result that looks like "nothing found". */
  error: string;
}

/**
 * Full-text search across the library: abstracts, notes, highlights and tag
 * names, none of which the instant client-side filter can see (the list's
 * papers come without their abstracts).
 *
 * Runs alongside that filter rather than replacing it: the filter keeps the
 * list responsive on every keystroke, and this fills in the papers it cannot
 * reach.
 */
export function useDeepSearch(query: string, enabled = true): DeepSearchState {
  const [state, setState] = useState<DeepSearchState>({ hits: [], annotations: [], loading: false, error: "" });
  // Lets a slow response for an earlier query be discarded when a newer one
  // has already been issued.
  const requestRef = useRef(0);

  useEffect(() => {
    const trimmed = query.trim();
    if (!enabled || trimmed.length < MIN_QUERY_LENGTH) {
      setState({ hits: [], annotations: [], loading: false, error: "" });
      return;
    }

    const requestId = ++requestRef.current;
    const controller = new AbortController();
    setState((s) => ({ ...s, loading: true, error: "" }));

    const timer = window.setTimeout(() => {
      authFetch(`/api/user/search?annotations=1&q=${encodeURIComponent(trimmed)}`, {
        credentials: "include",
        signal: controller.signal,
      })
        .then((res) => {
          if (!res.ok) throw new Error(`search failed (${res.status})`);
          return res.json();
        })
        .then((data) => {
          if (requestId !== requestRef.current) return;
          setState({
            hits: Array.isArray(data.hits) ? data.hits : [],
            annotations: Array.isArray(data.annotations) ? data.annotations : [],
            loading: false,
            error: "",
          });
        })
        .catch((err) => {
          if (controller.signal.aborted || requestId !== requestRef.current) return;
          setState({
            hits: [],
            annotations: [],
            loading: false,
            error: err instanceof Error && err.message.startsWith("search failed")
              ? "Search is unavailable right now."
              : "Couldn't reach the server.",
          });
        });
    }, DEBOUNCE_MS);

    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [query, enabled]);

  return state;
}
