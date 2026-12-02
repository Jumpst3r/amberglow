import { useCallback, useEffect, useState } from "react";
import { authFetch } from "../lib/authFetch";

/** OpenAlex metadata for one paper, fetched lazily when it is opened. */
export interface Enrichment {
  /** Title from OpenAlex, used to fill in rows OpenCitations left untitled. */
  title?: string;
  oa_authors?: string;
  oa_year?: string;
  oa_venue?: string;
  abstract?: string;
  cited_by_count?: number;
  topics?: string[];
  oa_url?: string;
}

/** Per-DOI lazy-fetch state for a detail pane's OpenAlex metadata. */
export interface EnrichState {
  data?: Enrichment;
  loading: boolean;
  error: boolean;
}

interface CachedEnrichment {
  data: Enrichment;
  expiresAt: number;
}

// A preview unmounts when its popover closes, so component-local state alone
// makes opening the same cited paper repeatedly hit OpenAlex. Metadata is
// public and DOI-keyed, so a small session cache can safely be shared by the
// reader and the discovery surfaces. Keep in-flight requests here too: two
// previews opened near-simultaneously should make one request, not two.
const CACHE_TTL_MS = 10 * 60 * 1000;
const enrichmentCache = new Map<string, CachedEnrichment>();
const enrichmentRequests = new Map<string, Promise<Enrichment>>();

function cachedEnrichment(key: string): Enrichment | undefined {
  const cached = enrichmentCache.get(key);
  if (!cached) return undefined;
  if (cached.expiresAt <= Date.now()) {
    enrichmentCache.delete(key);
    return undefined;
  }
  return cached.data;
}

function requestEnrichment(doi: string, key: string): Promise<Enrichment> {
  const existing = enrichmentRequests.get(key);
  if (existing) return existing;

  const request = authFetch(`/api/user/paper-enrichment?doi=${encodeURIComponent(doi)}`, { credentials: "include" })
    .then(async (response) => {
      if (!response.ok) throw new Error(`Enrichment failed (${response.status})`);
      return await response.json() as Enrichment;
    })
    .then((data) => {
      enrichmentCache.set(key, { data, expiresAt: Date.now() + CACHE_TTL_MS });
      return data;
    })
    .finally(() => enrichmentRequests.delete(key));
  enrichmentRequests.set(key, request);
  return request;
}

/**
 * Lazily fetches and caches OpenAlex metadata (abstract, global citations,
 * topics, OA url) per DOI, keyed lowercase. The discovery surfaces' master-detail
 * panes share this so opening a paper enriches it once and re-opening is instant.
 * Failed requests remain retryable. Pass the currently-selected DOI; the hook
 * fetches it on first open and returns that DOI's load state plus a manual
 * refetch for "try again".
 */
export function usePaperEnrichment(selectedDoi: string | null) {
  const [enrich, setEnrich] = useState<Record<string, EnrichState>>(() => {
    if (!selectedDoi) return {};
    const key = selectedDoi.toLowerCase();
    const data = cachedEnrichment(key);
    return data ? { [key]: { data, loading: false, error: false } } : {};
  });

  const fetchEnrichment = useCallback(async (doi: string) => {
    const key = doi.toLowerCase();
    const cached = cachedEnrichment(key);
    if (cached) {
      setEnrich((p) => ({ ...p, [key]: { data: cached, loading: false, error: false } }));
      return;
    }
    setEnrich((p) => ({ ...p, [key]: { loading: true, error: false, data: p[key]?.data } }));
    try {
      const data = await requestEnrichment(doi, key);
      setEnrich((p) => ({ ...p, [key]: { loading: false, error: false, data } }));
    } catch {
      setEnrich((p) => ({ ...p, [key]: { loading: false, error: true, data: p[key]?.data } }));
    }
  }, []);

  useEffect(() => {
    if (!selectedDoi) return;
    const s = enrich[selectedDoi.toLowerCase()];
    if (s && (s.data || s.loading || s.error)) return;
    fetchEnrichment(selectedDoi);
  }, [selectedDoi, enrich, fetchEnrichment]);

  const state = selectedDoi ? enrich[selectedDoi.toLowerCase()] : undefined;
  return {
    /** The OpenAlex metadata cache, keyed by lowercase DOI. */
    enrich,
    /** Fetch (or refetch) metadata for one DOI; used for the pane's "try again". */
    fetchEnrichment,
    /** Loaded metadata for the open DOI, if any. */
    data: state?.data,
    /** A fetch is in flight for the open DOI. */
    loading: !!state?.loading,
    /** The open DOI failed to load and has no cached data to fall back on. */
    error: !!state?.error && !state?.data,
  };
}
