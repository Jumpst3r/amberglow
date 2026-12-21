import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { authFetch } from "../lib/authFetch";
import {
  buildGraphView,
  emptyPaperGraph,
  mergeGraph,
  type GraphView,
  type PaperGraphResponse,
} from "../lib/paperGraph";

/**
 * Loads the citation map: every paper the reader can see, and the citations
 * between them.
 *
 * It is one request for the whole library, not one per collection: the map is
 * about where collections meet (the paper two reading lists both cite), which
 * per-collection fetches would lose. A failure is quiet; nothing on the page
 * waits for the graph. `enabled` lets a surface that will not draw the map (a
 * phone) skip the request.
 *
 * The map draws each paper's best few citers. "Everything citing this paper"
 * and "what cites both of these" are asked on demand and laid over the map
 * (`expand`, `fetchCommon`, `add`), kept apart from the payload so a reload
 * (the citation backfill finding more) does not drop them.
 */
export function usePaperGraph(refreshKey = 0, enabled = true, citerCap?: number) {
  const [data, setData] = useState<PaperGraphResponse>(emptyPaperGraph);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(false);
  /** Papers the reader asked onto the map, on top of what the payload drew. */
  const [extras, setExtras] = useState<Pick<PaperGraphResponse, "nodes" | "links">>({ nodes: [], links: [] });
  /** Library papers whose citers are being fetched, or have been, by id. */
  const [expanding, setExpanding] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set());

  // A response from a superseded request must not overwrite a newer one.
  const generation = useRef(0);

  // Whether a map has been drawn. A reload (the citation backfill finding
  // more) keeps it on screen rather than tearing the canvas down to a
  // "Drawing…" note: the reader may be pointing at it, and a canvas drawn
  // again from nothing loses its framing.
  const hasData = useRef(false);

  const load = useCallback(async () => {
    const gen = ++generation.current;
    if (!hasData.current) setLoading(true);
    setError(false);
    try {
      const query = citerCap ? `?citer_cap=${citerCap}` : "";
      const r = await authFetch(`/api/user/paper-graph${query}`, { credentials: "include" });
      if (!r.ok) throw new Error(`Paper graph failed (${r.status})`);
      const next = (await r.json()) as PaperGraphResponse;
      if (gen !== generation.current) return;
      hasData.current = (next.nodes ?? []).length > 0;
      setData({
        nodes: next.nodes ?? [],
        links: next.links ?? [],
        citer_cap: next.citer_cap ?? 0,
      });
    } catch {
      if (gen !== generation.current) return;
      // A failed reload keeps the map already drawn; only a first load that
      // failed has nothing to show but the error.
      if (hasData.current) return;
      setData(emptyPaperGraph);
      setError(true);
    } finally {
      if (gen === generation.current) setLoading(false);
    }
  }, [citerCap]);

  // Loads on mount, and again whenever the citation backfill reports that it
  // found data the first load could not have had. The key is compared rather
  // than depended on directly so React's development double-mount still only
  // fetches once.
  const seen = useRef<number | null>(null);
  useEffect(() => {
    if (!enabled) return;
    if (seen.current === refreshKey) return;
    seen.current = refreshKey;
    void load();
  }, [enabled, refreshKey, load]);

  // The view is derived once per payload rather than per render: the picker
  // re-renders on every collection hover, and reshaping a few thousand nodes
  // each time would make pointing at a row feel heavy.
  const view: GraphView = useMemo(() => buildGraphView(mergeGraph(data, extras)), [data, extras]);

  /** Lay more papers over the map. */
  const add = useCallback((more: Pick<PaperGraphResponse, "nodes" | "links">) => {
    setExtras((prev) => ({
      nodes: [...prev.nodes, ...(more.nodes ?? [])],
      links: [...prev.links, ...(more.links ?? [])],
    }));
  }, []);

  /**
   * Bring every outside citer of one library paper onto the map. Resolves to
   * whether it worked, so the surface can say so when it did not.
   */
  const expand = useCallback(async (docId: string): Promise<boolean> => {
    setExpanding(docId);
    try {
      const r = await authFetch(`/api/user/paper-graph/citers?id=${encodeURIComponent(docId)}`, { credentials: "include" });
      if (!r.ok) throw new Error(`Citers failed (${r.status})`);
      add((await r.json()) as PaperGraphResponse);
      setExpanded((prev) => new Set(prev).add(docId));
      return true;
    } catch {
      return false;
    } finally {
      setExpanding((id) => (id === docId ? null : id));
    }
  }, [add]);

  return { view, loading, error, reload: load, add, expand, expanding, expanded };
}

/**
 * What a handful of library papers share: the outside papers citing all of
 * them and the unowned references all of them cite, uncapped. Throws on
 * failure; the caller is showing a list and has somewhere to say so.
 */
export async function fetchCommonPapers(ids: readonly string[]): Promise<PaperGraphResponse> {
  const r = await authFetch(
    `/api/user/paper-graph/common?ids=${ids.map(encodeURIComponent).join(",")}`,
    { credentials: "include" }
  );
  if (!r.ok) throw new Error(`Common papers failed (${r.status})`);
  const data = (await r.json()) as Partial<PaperGraphResponse>;
  return { nodes: data.nodes ?? [], links: data.links ?? [], citer_cap: 0, total: data.total ?? 0 };
}
