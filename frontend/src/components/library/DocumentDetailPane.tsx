import DocPaneNavbar from "./DocPaneNavbar";
import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { downloadPdfWithAnnotations } from "../../lib/pdfAnnotations/download";
import { authFetch } from "../../lib/authFetch";
import { fetchDocMetadata, invalidateDocMetadata } from "../../lib/docMetadataCache";
import { getPrefetchable } from "../../lib/prefetch";
import { lazyWithPreload } from "../../lib/lazyWithPreload";
import { preloadPdf } from "../../lib/pdfCache";
import { whenIdle } from "../../lib/idle";
import { useIsPhone } from "../../hooks/useMediaQuery";
import { useSwipeDismiss } from "../../hooks/useSwipeDismiss";
import { preloadCitationEngine } from "../../lib/csl";
import { type Highlight, fetchHighlights } from "../../lib/highlights";
import type { UserDocument, Tag, Citation, CitedByPaper, UploadJob, Creator, DocumentArtifact } from "../../types/library";
import DocPaneEditField from "../DocPaneEditField";
import DocPaneAuthorsField from "./DocPaneAuthorsField";
import DocPaneEditBadge from "./DocPaneEditBadge";
import DocPaneTags from "../DocPaneTags";
import DocPaneHighlights from "../DocPaneHighlights";
import { IconDownload, IconFolder, IconTrash } from "./icons";
import AttachPdfPanel from "./AttachPdfPanel";
import { filelessKind, isWebPage, isWebUrl, itemTypeInfo, itemTypeLabel, kindOf, pdfPending, untypedLabel, webHost } from "../../lib/workKind";
import { fieldPatch, sourceOf, workFieldsFor } from "../../lib/workFields";
import WebPageDetails, { type WebFieldSave } from "./WebPageDetails";
import WorkDetails, { type WorkFieldConfirm, type WorkFieldSave } from "./WorkDetails";
import TypePicker from "./TypePicker";
import MoveToCollectionModal from "./MoveToCollectionModal";
import RefetchMetadataModal from "./RefetchMetadataModal";
import CitePopover from "./CitePopover";
import DocPaneRefsPanel, { type RefsPanelMode } from "./DocPaneRefsPanel";
import DuplicateNotice from "./DuplicateNotice";
import AutofileNotice from "./AutofileNotice";
import PublishedVersionNotice from "./PublishedVersionNotice";
import { retractionFact, retractionTitle } from "../../lib/retraction";
import DocAiSummary from "./DocAiSummary";
import LazyPaneFallback from "../LazyPaneFallback";
import { paperShareUrl } from "../../lib/paperLink";
import { discoveryMapUrl } from "../../lib/discovery";
import { rememberLibraryView } from "../../lib/libraryReturn";
import { useNavigate } from "react-router-dom";

// The PDF viewer (pdf.js), the collaborative notes editor (TipTap + Yjs) and
// the citation chart (recharts) are each fetched the first time their tab or
// section opens, rather than with the library.
// Preloadable: the viewer is the largest chunk a paper opens, and the pane
// fetches it in the background so the PDF tab does not wait on its code.
const PdfViewer = lazyWithPreload(() => import("../PdfViewer"));

/** The fields a citation is rendered from: a change to one refreshes it. */
const CITATION_FIELDS = new Set(["authors", "description", "pub_year", "venue", "doi", "publisher", "volume", "number", "pages", "source_url", "pub_date", "access_date", "version", "item_type", "work_fields"]);

/** Papers up to this long have their PDF fetched ahead on intent; longer
 *  ones stream when opened (see warmPdf). */
const PRELOAD_MAX_PAGES = 40;

/** The fields of `/api/documents/{id}/metadata` this pane reads. */
interface DocMetaResponse {
  abstract?: string;
  creators?: Creator[];
  artifacts?: DocumentArtifact[];
  artifacts_pending?: boolean;
  license?: string;
  license_label?: string;
  license_url?: string;
  license_permissive?: boolean;
}
const DocPaneNotes = lazy(() => import("./DocPaneNotes"));
const CitationTrendChart = lazy(() => import("./CitationTrendChart"));

interface DocumentDetailPaneProps {
  docId: string;
  doc: UserDocument | undefined;
  /** The owner's library, used to name the paper a duplicate flag points at. */
  allDocuments?: UserDocument[];
  collections: string[];
  allJobs: UploadJob[];
  allTags: Tag[];
  filterCollection: string;
  filterTags: string[];
  search: string;
  sharedOwnerName?: string | null;
  sharedPermission?: "read" | "write" | null;
  canWriteNotes?: boolean;
  onClose: () => void;
  onDocumentsChange: () => void;
  onCollectionsChange: () => void;
  onTagsChange?: () => void;
  onChatWithPaper: (doc: { id: string; title: string }) => void;
  /** Move the paper to the trash the way the list does it — at once, with an
   *  undo toast. Without it the pane asks first and deletes on its own. */
  onDelete?: (docId: string) => void;
  onOpenDoc?: (docId: string) => void;
  /** Open author discovery in the master column (keeps this pane docked). */
  onOpenAuthor?: (name: string, doi?: string) => void;
  /** Where this paper sits in the list behind the pane, 1-based, and how long
   *  that list is. Drives the pane's own prev/next, so a reader can walk a
   *  shelf without going back to it. Omitted when there is no list to walk. */
  navIndex?: number;
  navTotal?: number;
  onNavPrev?: () => void;
  onNavNext?: () => void;
  initialTab?: "summary" | "notes" | "highlights" | "pdf";
  /** Open the PDF at this page, as a highlight found by the library search
   *  asks. `nonce` makes a second jump to the same page a new request. */
  initialPage?: { page: number; nonce: number } | null;
  /** When opening on the PDF tab, jump straight into full-screen reading mode. */
  autoReadingMode?: boolean;
  /** Render flat inside the library's own side sheet (no backdrop and no
   *  animation of its own — the sheet supplies both — filling its container)
   *  instead of as the fixed, full-viewport drop panel. */
  docked?: boolean;
}

export default function DocumentDetailPane({
  docId, doc, allDocuments = [], collections, allJobs, allTags,
  filterCollection, filterTags, search,
  sharedOwnerName, sharedPermission,
  canWriteNotes = true,
  onClose, onDocumentsChange, onCollectionsChange, onTagsChange, onChatWithPaper, onDelete, onOpenDoc, onOpenAuthor,
  navIndex, navTotal, onNavPrev, onNavNext,
  initialTab = "summary", initialPage = null, autoReadingMode = false, docked = false,
}: DocumentDetailPaneProps) {
  const [paneClosing, setPaneClosing] = useState(false);
  const isPhone = useIsPhone();
  const navigate = useNavigate();
  const [summaryTab, setSummaryTab] = useState<"summary" | "notes" | "highlights" | "pdf">(initialTab);
  const [citeOpen, setCiteOpen] = useState(false);
  // References and cited-by are a sub-panel of this one rather than two lists
  // stacked in the body; null is the paper itself.
  const [refsPanel, setRefsPanel] = useState<RefsPanelMode | null>(null);
  // The abstract is clamped to a few lines until asked for in full: it is the
  // longest thing above the AI summary and the only one nobody reads twice.
  const [abstractExpanded, setAbstractExpanded] = useState(false);
  // Whether the clamp is actually hiding anything. How many lines it leaves is
  // a matter of how wide the pane is — a rail can show more than a narrow
  // column — so the "more" control is offered on what the layout did, not on a
  // guess from the character count.
  const [abstractClipped, setAbstractClipped] = useState(false);
  const abstractRef = useRef<HTMLParagraphElement | null>(null);

  // Bibtex
  const [bibtex, setBibtex] = useState("");
  const [bibtexLoading, setBibtexLoading] = useState(false);
  const [abstract, setAbstract] = useState("");
  // The structured creator list. Served by the per-document metadata endpoint
  // rather than the library list, which carries only the display string.
  const [creators, setCreators] = useState<Creator[]>([]);
  const [artifacts, setArtifacts] = useState<DocumentArtifact[]>([]);
  // The licence of the paper's open-access copy, when one is known.
  const [license, setLicense] = useState<{ label: string; url: string; permissive: boolean } | null>(null);

  // Summary
  const [summary, setSummary] = useState("");
  const [summaryLoading, setSummaryLoading] = useState(false);

  // Citations
  const [citations, setCitations] = useState<Citation[]>([]);
  const [citationsLoading, setCitationsLoading] = useState(false);
  const [citedBy, setCitedBy] = useState<CitedByPaper[]>([]);
  const [citedByLoading, setCitedByLoading] = useState(false);
  const [citationTrends, setCitationTrends] = useState<{year: string; count: number}[]>([]);
  const [citationTrendsOpen, setCitationTrendsOpen] = useState(false);

  // Delete
  const [confirmDeleteDocId, setConfirmDeleteDocId] = useState<string | null>(null);
  const [overflowMenuOpen, setOverflowMenuOpen] = useState(false);
  // Phone: the metadata is read, not edited, until the reader asks to edit it.
  // A pencil beside the title, the authors and the DOI made three edit
  // controls compete with the paper they describe; "Edit details" in the ⋮
  // menu brings them all out at once, and Done puts them away.
  const [editingMeta, setEditingMeta] = useState(false);
  // Phone: the sheet opens at a medium height, the list still showing above
  // it, and grows to full height once the reader scrolls into it or drags
  // the handle up — the medium/large detents of a phone's own sheets.
  const [sheetExpanded, setSheetExpanded] = useState(false);
  // Which way the last swipe between papers went, so the next one slides in
  // from that side.
  const [swapFrom, setSwapFrom] = useState<"left" | "right" | null>(null);

  // Move to collection
  const [moveModalOpen, setMoveModalOpen] = useState(false);

  // Manual metadata refetch (references / cited-by) + its right-click menu
  const [refetchModalOpen, setRefetchModalOpen] = useState(false);
  const [ctxMenu, setCtxMenu] = useState<{ x: number; y: number } | null>(null);

  // Highlights
  const [sharedHighlights, setSharedHighlights] = useState<Highlight[]>([]);
  const [hlScrollToPage, setHlScrollToPage] = useState<number | undefined>(undefined);

  // Tags
  const [docTags, setDocTags] = useState<Tag[]>([]);

  // Bumped when the paper's record changes under the pane (switching to its
  // published version), so the details below are loaded again.
  const [reloadKey, setReloadKey] = useState(0);

  // Read from the cited-by callback below, which belongs to the docId effect
  // and must not re-run it when the parent hands down a new document object.
  const docRef = useRef(doc);
  docRef.current = doc;
  // Whether the summary and citation graph are read depends on the kind of
  // work, so a change of type (from the facts line) reloads them.
  const workKindKey = isWebPage(doc) ? "web" : "other";
  const onDocumentsChangeRef = useRef(onDocumentsChange);
  onDocumentsChangeRef.current = onDocumentsChange;

  // Fetch all detail data when docId changes
  useEffect(() => {
    setCiteOpen(false);
    setRefsPanel(null);
    setAbstractExpanded(false);
    setAbstractClipped(false);
    setSummary(""); setSummaryLoading(true);
    setCitations([]); setCitationsLoading(true);
    setCitedBy([]); setCitedByLoading(true);
    setCitationTrends([]); setCitationTrendsOpen(false);
    setOverflowMenuOpen(false);
    setConfirmDeleteDocId(null);
    setRefetchModalOpen(false);
    setCtxMenu(null);
    setBibtex(""); setBibtexLoading(true);
    setAbstract("");
    setCreators([]);
    setArtifacts([]);

    // The abstract is served per document rather than on the library list,
    // where it was the largest column on every row and displayable on none.
    let artifactPoll: ReturnType<typeof setTimeout> | undefined;
    let cancelled = false;
    // The first read is shared with the PDF viewer this pane opens; a poll for
    // pending artifacts must see the server's new answer, so it skips the cache.
    const loadMetadata = (fresh = false) => fetchDocMetadata<DocMetaResponse>(docId, { fresh })
      .then((data) => {
        if (cancelled) return;
        setAbstract(data?.abstract ?? "");
        setCreators(Array.isArray(data?.creators) ? data.creators : []);
        setArtifacts(Array.isArray(data?.artifacts) ? data.artifacts : []);
        setLicense(data?.license
          ? { label: data.license_label || data.license, url: data.license_url || "", permissive: data.license_permissive === true }
          : null);
        const pending = data?.artifacts_pending === true;
        if (pending) artifactPoll = setTimeout(() => loadMetadata(true), 8000);
      })
      .catch(() => { if (!cancelled) { setAbstract(""); setCreators([]); setArtifacts([]); setLicense(null); } });
    loadMetadata();

    getPrefetchable(`/api/user/documents/${docId}/bib`)
      .then((res) => res.ok ? res.text() : "")
      .then((text) => setBibtex(text))
      .catch(() => setBibtex(""))
      .finally(() => setBibtexLoading(false));

    getPrefetchable(`/api/user/documents/${docId}/tags`)
      .then((r) => r.json())
      .then((data) => setDocTags(Array.isArray(data) ? data : []))
      .catch(() => setDocTags([]));

    // A web page has no summary and no place in the citation graph: none of
    // those reads is made for one (the server answers them empty anyway).
    const web = isWebPage(docRef.current);
    if (web) {
      setSummaryLoading(false);
      setCitationsLoading(false);
      setCitedByLoading(false);
    }

    if (!web) getPrefetchable(`/api/user/documents/${docId}/summary`)
      .then((res) => res.json())
      .then((data) => setSummary(data.summary ?? ""))
      .catch(() => setSummary("Failed to load summary."))
      .finally(() => setSummaryLoading(false));

    if (!web) getPrefetchable(`/api/user/documents/${docId}/citations`)
      .then((res) => res.json())
      .then((data) => setCitations(Array.isArray(data) ? data : []))
      .catch(() => setCitations([]))
      .finally(() => setCitationsLoading(false));

    if (!web) getPrefetchable(`/api/user/documents/${docId}/cited-by`)
      .then((res) => res.json())
      .then((data) => {
        const list = Array.isArray(data) ? data : [];
        setCitedBy(list);
        // The cited-by request raises the stored count when the merged list
        // has outgrown it (raiseCitationCountSQL). When that is what just
        // happened, reload the library so its column and sort show the same
        // figure as this pane. After the reload the two agree, so this fires
        // at most once per stale paper.
        const d = docRef.current;
        if (!cancelled && d?.id === docId && d.citation_count_fetched_at && list.length > (d.citation_count ?? 0)) {
          onDocumentsChangeRef.current();
        }
      })
      .catch(() => setCitedBy([]))
      .finally(() => setCitedByLoading(false));

    if (!web) getPrefetchable(`/api/user/documents/${docId}/citation-trends`)
      .then((res) => res.json())
      .then((data) => setCitationTrends(Array.isArray(data) ? data : []))
      .catch(() => setCitationTrends([]));
    return () => { cancelled = true; if (artifactPoll) clearTimeout(artifactPoll); };
  }, [docId, reloadKey, workKindKey]);

  // Measure the clamp rather than predict it: the same abstract is cut at a
  // different point in a 340px column and in a wide rail, and a "more" that
  // opens nothing is worse than no control at all. Only measured while the
  // clamp is on — expanded, the last measurement is what keeps "less" there.
  useEffect(() => {
    const el = abstractRef.current;
    if (!el || abstractExpanded) return;
    const measure = () => setAbstractClipped(el.scrollHeight - el.clientHeight > 1);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [abstract, abstractExpanded, summaryTab]);

  // Re-apply requested initial tab when caller asks to open the same doc in a different tab
  // (e.g. double-click on an already-open card to jump to the PDF reader).
  useEffect(() => { setSummaryTab(initialTab); }, [initialTab, docId]);

  // A phone's own share sheet (Safari's, and Chrome's on Android) hands out
  // the page's canonical link when it has one. While a paper with a DOI is
  // open, that link is the DOI — what a reader sharing a paper means to send —
  // rather than an app page the person receiving it cannot open.
  const shareDoi = doc?.doi;
  useEffect(() => {
    if (!shareDoi) return;
    const href = paperShareUrl({ id: docId, doi: shareDoi });
    if (!href.startsWith("https://doi.org/")) return;
    const link = document.createElement("link");
    link.rel = "canonical";
    link.href = href;
    link.dataset.paperShare = "";
    document.head.appendChild(link);
    return () => link.remove();
  }, [docId, shareDoi]);

  // Fetch highlights
  useEffect(() => {
    let cancelled = false;
    fetchHighlights(docId).then((hs) => {
      if (!cancelled) setSharedHighlights(hs);
    }).catch(() => {});
    return () => { cancelled = true; };
  }, [docId]);

  // Auto-refresh citations when upload job finishes
  const detailDocJob = doc ? allJobs.find((j) => j.file_name === doc.file_name) : undefined;
  const detailDocJobPending = detailDocJob ? detailDocJob.stage !== "done" && detailDocJob.stage !== "failed" : false;
  const prevDetailJobStageRef = useRef<string | undefined>(undefined);
  useEffect(() => {
    const curStage = detailDocJob?.stage;
    const prevStage = prevDetailJobStageRef.current;
    prevDetailJobStageRef.current = curStage;
    if (prevStage && prevStage !== "done" && prevStage !== "failed" && curStage === "done") {
      authFetch(`/api/user/documents/${docId}/citations`, { credentials: "include" })
        .then((res) => res.json()).then((data) => setCitations(Array.isArray(data) ? data : [])).catch(() => {});
      authFetch(`/api/user/documents/${docId}/cited-by`, { credentials: "include" })
        .then((res) => res.json()).then((data) => setCitedBy(Array.isArray(data) ? data : [])).catch(() => {});
    }
  }, [detailDocJob?.stage, docId]);

  // The identity block folds away on the PDF tab and nowhere else. It used to
  // collapse on scroll, which meant a wheel listener that ate the reader's
  // first gesture, hysteresis to stop it flickering, and an observer to catch
  // the case where a short tab left no gesture to undo it. Tying it to the tab
  // makes the same trade — room to read against the facts about the paper —
  // without asking a scroll to mean two things at once.
  const reading = summaryTab === "pdf";

  // Phone: "Read" opens the paper full screen straight from the sheet, and
  // leaving reading mode lands back on the tab it was opened from — not on the
  // inline PDF tab, which is a page fitted into a sheet and not a place to read.
  const [readLaunch, setReadLaunch] = useState(false);
  const readReturnTabRef = useRef<typeof summaryTab>("summary");
  useEffect(() => { setReadLaunch(false); }, [docId]);
  const startReading = useCallback(() => {
    readReturnTabRef.current = summaryTab === "pdf" ? "summary" : summaryTab;
    setSummaryTab("pdf");
    setReadLaunch(true);
  }, [summaryTab]);
  const readLaunchRef = useRef(false);
  readLaunchRef.current = readLaunch;
  const handleReadingModeExit = useCallback(() => {
    if (!readLaunchRef.current) return;
    setReadLaunch(false);
    setSummaryTab(readReturnTabRef.current);
  }, []);

  // Preloading. The viewer's code is fetched once the pane is idle: a reader
  // who opened a paper's details often reads it next, and the chunk then
  // costs nothing at the click. The PDF itself (up to tens of MB) is fetched
  // only on intent — the PDF tab hovered or focused, or a tab/launch that
  // shows it — and then alongside the chunk rather than after it.
  // Long documents are not fetched ahead: the viewer streams a cold open by
  // Range and draws page 1 early, which a whole-file preload already in
  // flight would hold up until the last byte (12MB in one trace).
  const hasNoPdf = doc?.has_pdf === false;
  const pdfPages = doc?.page_count ?? 0;
  const preloadBytes = pdfPages > 0 && pdfPages <= PRELOAD_MAX_PAGES;
  useEffect(() => whenIdle(() => { void PdfViewer.preload().catch(() => {}); }), []);
  const warmPdf = useCallback(() => {
    if (hasNoPdf) return;
    void PdfViewer.preload().catch(() => {});
    if (preloadBytes) preloadPdf(docId);
  }, [docId, hasNoPdf, preloadBytes]);
  useEffect(() => {
    if (summaryTab === "pdf" || autoReadingMode || readLaunch) warmPdf();
  }, [summaryTab, autoReadingMode, readLaunch, warmPdf]);

  const handleHighlightNavigate = useCallback((pageNumber: number) => {
    setSummaryTab("pdf");
    setTimeout(() => setHlScrollToPage(pageNumber), 100);
  }, []);

  // A jump asked for from outside the pane (a highlight in the library
  // search). Keyed on the nonce, so the same page twice still scrolls.
  const initialPageNonce = initialPage?.nonce;
  useEffect(() => {
    if (initialPage && initialPage.page > 0) handleHighlightNavigate(initialPage.page);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialPageNonce, docId]);

  const patchDocMeta = useCallback(async (field: string, value: string) => {
    await authFetch(`/api/user/documents/${docId}/metadata`, {
      method: "PATCH", credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ [field]: value }),
    });
    invalidateDocMetadata(docId);
    onDocumentsChange();
    // Refresh bibtex when a citation-relevant field changes so every Cite tab
    // regenerates from the user's manual entries (the styled tabs refetch
    // their CSL-JSON when the bibtex changes).
    if (CITATION_FIELDS.has(field)) {
      setBibtexLoading(true);
      authFetch(`/api/user/documents/${docId}/bib`, { credentials: "include" })
        .then((res) => res.ok ? res.text() : "")
        .then((text) => setBibtex(text))
        .catch(() => setBibtex(""))
        .finally(() => setBibtexLoading(false));
    }
  }, [docId, onDocumentsChange]);

  // A web page's own fields. Unlike the badges above, a save can be refused
  // (an address that is not one, a date with no year), and the server's
  // reason is handed back to show beside the field.
  const patchFields = useCallback(async (body: Record<string, unknown>): Promise<string | null> => {
    const res = await authFetch(`/api/user/documents/${docId}/metadata`, {
      method: "PATCH", credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    if (!res.ok) {
      const data = await res.json().catch(() => ({}));
      return typeof data.error === "string" ? data.error : "Couldn't save that.";
    }
    invalidateDocMetadata(docId);
    onDocumentsChange();
    setBibtexLoading(true);
    authFetch(`/api/user/documents/${docId}/bib`, { credentials: "include" })
      .then((r) => r.ok ? r.text() : "")
      .then((text) => setBibtex(text))
      .catch(() => setBibtex(""))
      .finally(() => setBibtexLoading(false));
    return null;
  }, [docId, onDocumentsChange]);
  const patchWebField = useCallback<WebFieldSave>((field, value) => patchFields({ [field]: value }), [patchFields]);
  // A report's, book's or talk's own facts: a column or one of its work
  // fields, refused the same way.
  // An untyped entry shown with a document's fields becomes one when
  // a field is saved, so it is cited with what was entered.
  const patchWorkField = useCallback<WorkFieldSave>((ref, value) => {
    const d = docRef.current;
    const untypedKind = d && !itemTypeInfo(d.item_type) ? kindOf(d) : null;
    const typeAs = untypedKind === "document" ? "document" : untypedKind === "book" ? "book" : "";
    return patchFields({ ...fieldPatch(ref, value), ...(typeAs ? { item_type: typeAs } : {}) });
  }, [patchFields]);
  // The kind of work, from the facts line. It decides how the entry is
  // cited, so the citation is re-rendered as it is for any other edit.
  const setItemType = useCallback((itemType: string) => patchFields({ item_type: itemType }), [patchFields]);
  // Keeps a fact read off the PDF as the owner's own.
  const confirmWorkField = useCallback<WorkFieldConfirm>((ref) => patchFields({ confirm_fields: ["work" in ref ? ref.work : ref.column] }), [patchFields]);
  // A paper's type is not on its facts line until the reader asks to change
  // it from the menu; it then appears there with its picker open.
  const [typeOnFacts, setTypeOnFacts] = useState(false);
  useEffect(() => { setTypeOnFacts(false); }, [docId]);

  // The cite key is fixed the first time a paper is cited, and can then be
  // changed here. It has to be unique in the library, so unlike the other
  // fields a save can be refused; the server's reason is passed back to show.
  const saveCiteKey = useCallback(async (key: string): Promise<string | null> => {
    const res = await authFetch(`/api/user/documents/${docId}/metadata`, {
      method: "PATCH", credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ citation_key: key }),
    });
    invalidateDocMetadata(docId);
    if (!res.ok) {
      const data = await res.json().catch(() => null);
      return typeof data?.error === "string" ? data.error : "Couldn't save the key";
    }
    setBibtexLoading(true);
    authFetch(`/api/user/documents/${docId}/bib`, { credentials: "include" })
      .then((r) => (r.ok ? r.text() : ""))
      .then(setBibtex)
      .catch(() => setBibtex(""))
      .finally(() => setBibtexLoading(false));
    return null;
  }, [docId]);

  // Saving the creator list is the same PATCH as any other metadata edit, with
  // the structured rows in place of a string. The response carries the rows as
  // stored — positions renumbered, blanks dropped — so the pane shows what the
  // table actually holds rather than what was sent.
  const saveCreators = useCallback(async (next: Creator[]) => {
    const res = await authFetch(`/api/user/documents/${docId}/metadata`, {
      method: "PATCH", credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ creators: next }),
    });
    invalidateDocMetadata(docId);
    const data = await res.json().catch(() => null);
    setCreators(Array.isArray(data?.creators) ? data.creators : next);
    onDocumentsChange();
    // The names drive every citation format, so re-render the cached bibtex.
    setBibtexLoading(true);
    authFetch(`/api/user/documents/${docId}/bib`, { credentials: "include" })
      .then((r) => (r.ok ? r.text() : ""))
      .then(setBibtex)
      .catch(() => setBibtex(""))
      .finally(() => setBibtexLoading(false));
  }, [docId, onDocumentsChange]);

  const refreshDocTags = useCallback(() => {
    authFetch(`/api/user/documents/${docId}/tags`, { credentials: "include" })
      .then((r) => r.json()).then((data) => setDocTags(Array.isArray(data) ? data : [])).catch(() => setDocTags([]));
    onDocumentsChange();
  }, [docId, onDocumentsChange]);

  // Reload the citation-derived sections after a manual metadata refetch.
  const reloadCitationData = useCallback(() => {
    setCitationsLoading(true);
    authFetch(`/api/user/documents/${docId}/citations`, { credentials: "include" })
      .then((res) => res.json()).then((data) => setCitations(Array.isArray(data) ? data : [])).catch(() => {})
      .finally(() => setCitationsLoading(false));
    setCitedByLoading(true);
    authFetch(`/api/user/documents/${docId}/cited-by`, { credentials: "include" })
      .then((res) => res.json()).then((data) => setCitedBy(Array.isArray(data) ? data : [])).catch(() => {})
      .finally(() => setCitedByLoading(false));
    authFetch(`/api/user/documents/${docId}/citation-trends`, { credentials: "include" })
      .then((res) => res.json()).then((data) => setCitationTrends(Array.isArray(data) ? data : [])).catch(() => {});
    onDocumentsChange();
  }, [docId, onDocumentsChange]);

  // Right-clicking the pane (outside editable fields, links, the PDF, or an
  // active text selection) offers the manual metadata refetch.
  const handlePaneContextMenu = useCallback((e: React.MouseEvent) => {
    const t = e.target as HTMLElement;
    if (t.closest("input, textarea, [contenteditable='true'], a, button, .pdf-viewer-container, .pdf-reading-overlay")) return;
    const sel = window.getSelection();
    if (sel && !sel.isCollapsed && sel.toString().trim()) return;
    // There is nowhere to refetch a web page's metadata from.
    if (isWebPage(docRef.current)) return;
    e.preventDefault();
    setCtxMenu({ x: e.clientX, y: e.clientY });
  }, []);

  const handleDeleteDoc = useCallback(async (id: string) => {
    const res = await authFetch(`/api/user/documents/${id}`, { method: "DELETE", credentials: "include" });
    if (res.ok) {
      onClose();
      onDocumentsChange();
      onCollectionsChange();
    }
  }, [onClose, onDocumentsChange, onCollectionsChange]);

  useEffect(() => { setEditingMeta(false); }, [docId]);

  const closeWithAnimation = useCallback(() => {
    // Inside the library's sheet the slide-out belongs to the sheet, which
    // keeps the paper rendered while it plays; closing straight through is
    // what starts it.
    if (docked) { onClose(); return; }
    setPaneClosing(true);
    setTimeout(() => onClose(), 200);
  }, [docked, onClose]);

  // Pushing the sheet off the bottom of the screen is how a phone closes
  // things. The hook plays the exit itself, so what it calls is the plain
  // close — `closeWithAnimation` would queue a second one behind it. The
  // backdrop fades in step with the drag, so the gesture reads as one motion.
  // Reading mode is excluded: there the pane is a full-screen PDF, and a pull
  // downward belongs to the page.
  const backdropRef = useRef<HTMLDivElement | null>(null);
  const sheetRef = useSwipeDismiss<HTMLElement>({
    onDismiss: onClose,
    enabled: isPhone && !docked && !reading,
    backdropRef,
    // The pane is a route (/library/doc/:id): back already closes it.
    backDismiss: false,
  });

  const paperRef = useRef<HTMLDivElement | null>(null);
  const headerRef = useRef<HTMLDivElement | null>(null);

  // Medium → full height on the first scroll into the sheet, or a drag up on
  // its handle. It does not fall back to medium: the reader has committed.
  const sheetActive = isPhone && !docked;
  useEffect(() => {
    if (!sheetActive || sheetExpanded) return;
    const paper = paperRef.current;
    const sheet = sheetRef.current;
    if (!paper || !sheet) return;
    const onScroll = () => { if (paper.scrollTop > 4) setSheetExpanded(true); };
    let y0: number | null = null;
    const onStart = (e: TouchEvent) => {
      y0 = (e.target as Element).closest("[data-sheet-handle]") ? e.touches[0].clientY : null;
    };
    const onMove = (e: TouchEvent) => {
      if (y0 !== null && y0 - e.touches[0].clientY > 24) { setSheetExpanded(true); y0 = null; }
    };
    paper.addEventListener("scroll", onScroll, { passive: true });
    sheet.addEventListener("touchstart", onStart, { passive: true });
    sheet.addEventListener("touchmove", onMove, { passive: true });
    return () => {
      paper.removeEventListener("scroll", onScroll);
      sheet.removeEventListener("touchstart", onStart);
      sheet.removeEventListener("touchmove", onMove);
    };
  }, [sheetActive, sheetExpanded, sheetRef]);
  // Any tab but the summary (notes, highlights, the PDF) wants the whole screen.
  useEffect(() => { if (summaryTab !== "summary") setSheetExpanded(true); }, [summaryTab]);

  // Swipe sideways across the paper's title block to step to the next or
  // previous paper on the shelf — how a phone pages between messages or
  // photos. The block follows the finger; past a third of the width (or on a
  // flick) it commits, and the next paper's block slides in from that side.
  const navRef = useRef({ onNavPrev, onNavNext, navIndex, navTotal });
  navRef.current = { onNavPrev, onNavNext, navIndex, navTotal };
  useEffect(() => {
    const el = headerRef.current;
    if (!sheetActive || !el) return;
    let x0 = 0, y0 = 0, t0 = 0, dx = 0, axis: "x" | "y" | null = null, tracking = false;
    const canGo = (dir: number) => {
      const { onNavPrev: p, onNavNext: n, navIndex: i, navTotal: t } = navRef.current;
      if (i === undefined || t === undefined) return false;
      return dir < 0 ? !!n && i < t : !!p && i > 1;
    };
    const onStart = (e: TouchEvent) => {
      if (e.touches.length !== 1 || editingMeta) return;
      if ((e.target as Element).closest("input, textarea, [contenteditable='true'], .doc-pane-tags")) return;
      x0 = e.touches[0].clientX; y0 = e.touches[0].clientY; t0 = Date.now();
      dx = 0; axis = null; tracking = true;
      el.style.transition = "none";
    };
    const onMove = (e: TouchEvent) => {
      if (!tracking) return;
      const mx = e.touches[0].clientX - x0, my = e.touches[0].clientY - y0;
      if (!axis && Math.hypot(mx, my) > 10) axis = Math.abs(mx) > Math.abs(my) * 1.2 ? "x" : "y";
      if (axis !== "x") return;
      // Rubber-band at either end of the shelf.
      dx = canGo(mx) ? mx : mx * 0.25;
      el.style.transform = `translateX(${dx}px)`;
      el.style.opacity = String(1 - Math.min(0.6, Math.abs(dx) / el.offsetWidth));
    };
    const onEnd = () => {
      if (!tracking) return;
      tracking = false;
      const flick = Math.abs(dx) / Math.max(1, Date.now() - t0) > 0.5 && Math.abs(dx) > 40;
      const commit = axis === "x" && canGo(dx) && (Math.abs(dx) > el.offsetWidth / 3 || flick);
      el.style.transition = "transform var(--dur-2) var(--ease-out), opacity var(--dur-2) var(--ease-out)";
      el.style.transform = "";
      el.style.opacity = "";
      if (!commit) return;
      navigator.vibrate?.(6);
      setSwapFrom(dx < 0 ? "right" : "left");
      paperRef.current?.scrollTo({ top: 0 });
      if (dx < 0) navRef.current.onNavNext?.(); else navRef.current.onNavPrev?.();
    };
    el.addEventListener("touchstart", onStart, { passive: true });
    el.addEventListener("touchmove", onMove, { passive: true });
    el.addEventListener("touchend", onEnd);
    el.addEventListener("touchcancel", onEnd);
    return () => {
      el.removeEventListener("touchstart", onStart);
      el.removeEventListener("touchmove", onMove);
      el.removeEventListener("touchend", onEnd);
      el.removeEventListener("touchcancel", onEnd);
    };
  }, [sheetActive, editingMeta, docId]);

  // A narrow detail pane has no outer library detail column to receive focus.
  // Give it the same entry point when it is opened from the paper list, so the
  // next `l` advances its tabs and `h` closes it instead of acting on the row
  // underneath the drawer.
  useEffect(() => {
    if (!docked) sheetRef.current?.focus({ preventScroll: true });
  }, [docked, sheetRef]);

  // In split view the pane has no backdrop. Keep the same outside-dismiss
  // contract as the overlay pane by treating the list and library chrome as
  // the outside surface, while leaving nested menus/dialogs in control of
  // their own clicks.
  useEffect(() => {
    if (!docked) return;
    const onDown = (e: MouseEvent) => {
      if (ctxMenu || moveModalOpen || refetchModalOpen) return;
      // Reading mode is portaled to document.body, so it is not contained by
      // the docked sheet. Its toolbar and PDF body are still part of this
      // detail view and must not dismiss the sheet underneath them.
      // Annotation surfaces are portaled there too. Without this guard, a
      // click on a colour/style/note control is mistaken for an outside click
      // and closes the document detail pane before the annotation action runs.
      // The chat-with-paper dialog is portaled there as well, and typing a
      // question about this paper must not close it behind the dialog. So is
      // the card a citation link opens: importing the cited paper from it must
      // not throw the reader back to the library.
      if (e.target instanceof Element && e.target.closest(".pdf-reading-overlay, .anno-toolbar, .anno-card, .ref-card, .pdf-link-back, .paper-chat-backdrop")) return;
      // A paper or pick row is not "outside": its click re-points the open
      // sheet (or does nothing, for the paper already shown). Closing on the
      // press would slide the sheet out only for the click to bring it back.
      if (e.target instanceof Element && e.target.closest("[data-doc-id], [data-pick-id]")) return;
      if (!sheetRef.current?.contains(e.target as Node)) closeWithAnimation();
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [closeWithAnimation, ctxMenu, docked, moveModalOpen, refetchModalOpen, sheetRef]);
  // The overflow menu is its own sheet at this width, and it draws a handle,
  // so it has to move under one.
  const overflowSheetRef = useSwipeDismiss<HTMLDivElement>({
    onDismiss: () => setOverflowMenuOpen(false),
    enabled: isPhone && overflowMenuOpen,
  });

  const overflowWrapperRef = useRef<HTMLDivElement | null>(null);

  // The overflow menu is anchored to the toolbar on desktop, so it has no
  // backdrop to receive an outside press. Treat it like the other menus and
  // close it as soon as the press lands elsewhere. The next frame guard keeps
  // the button press that opened it from closing it again.
  useEffect(() => {
    if (!overflowMenuOpen) return;
    let live = false;
    const arm = requestAnimationFrame(() => { live = true; });
    const onDown = (e: MouseEvent) => {
      if (live && !overflowWrapperRef.current?.contains(e.target as Node)) setOverflowMenuOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    return () => {
      cancelAnimationFrame(arm);
      document.removeEventListener("mousedown", onDown);
    };
  }, [overflowMenuOpen]);

  // Keyboard: b copies bibtex, Escape closes the active menu or pane. Escape
  // must work while an editor has focus too, unlike the page-level shortcuts.
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        // Nested dialogs own Escape while they are open.
        if (moveModalOpen || refetchModalOpen) return;
        // Annotation controls are portaled to document.body, outside the
        // docked sheet in the DOM. Let their own Escape handling dismiss the
        // active draft/card instead of closing the document detail pane.
        if (e.target instanceof Element && e.target.closest(".anno-toolbar, .anno-card")) return;
        // An open reference card closes first; it handles its own Escape.
        if (document.querySelector(".ref-card")) return;
        // The full-screen reader owns Escape while it is open.
        if (document.querySelector(".pdf-reading-overlay")) return;
        e.preventDefault();
        if (ctxMenu) { setCtxMenu(null); return; }
        if (citeOpen) { setCiteOpen(false); return; }
        if (overflowMenuOpen) { setOverflowMenuOpen(false); return; }
        closeWithAnimation();
        return;
      }
      if (e.key === "b" && bibtex && !(e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement || (e.target instanceof HTMLElement && e.target.isContentEditable))) {
        e.preventDefault();
        navigator.clipboard.writeText(bibtex);
      }
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [bibtex, citeOpen, closeWithAnimation, ctxMenu, moveModalOpen, overflowMenuOpen, refetchModalOpen]);

  // Every DOI the reader already holds, so the sub-panel can mark a reference
  // that is on a shelf even when the server never matched it to a document.
  const libraryDois = useMemo(() => {
    const s = new Set<string>();
    for (const d of allDocuments) if (d.doi) s.add(d.doi.toLowerCase());
    if (doc?.doi) s.add(doc.doi.toLowerCase());
    return s;
  }, [allDocuments, doc?.doi]);

  // True once an authoritative citation fetch has run for this paper. An empty
  // result paired with this flag means "found, 0 citations", not "unavailable".
  const citationsFetched = !!doc?.citation_count_fetched_at || !!doc?.citations_refreshed_at;
  const noDoiUnavailable = !!doc?.is_research_paper && !doc?.doi && !detailDocJobPending;
  // Only surface the "not indexed" warning when we have never successfully
  // fetched citation data. Once fetched, an empty result is a real "0 citations"
  // and is shown through the section counts below rather than a scary banner.
  const doiNotIndexed = !!doc?.is_research_paper && !!doc?.doi && !detailDocJobPending && !citationsLoading && !citedByLoading && citations.length === 0 && citedBy.length === 0 && !citationsFetched;
  const refDisabled = (noDoiUnavailable || doiNotIndexed) && !citationsLoading && citations.length === 0;
  const citedByDisabled = (noDoiUnavailable || doiNotIndexed) && !citedByLoading && citedBy.length === 0;

  // The facts a reader checks before deciding whether to open a paper, set as
  // one line of running text rather than a row of pills. Venue and year stay
  // editable in place; the rest are read from the record.
  // A web page is cited like a paper, from fields the reader can correct; it
  // is just never a research paper (no DOI, no index has it).
  const isWeb = isWebPage(doc);
  const webUrl = isWeb && isWebUrl(doc?.source_url) ? doc?.source_url ?? "" : "";
  // Every entry the reader owns is theirs to correct, whatever it is.
  const canEditMeta = !sharedOwnerName;
  // A report, book, talk or thesis has facts of its own beyond venue and
  // year, listed at the top of its first tab and edited there.
  const workKind = kindOf(doc);
  // An untyped entry that is not a paper is asked what any document is.
  const detailType = itemTypeInfo(doc?.item_type) ? doc?.item_type : workKind === "book" ? "book" : workKind === "paper" ? "" : "document";
  const workFields = isWeb ? [] : workFieldsFor(detailType);
  const hasWorkDetails = workFields.length > 0;
  const datedInDetails = workFields.some((f) => "column" in f.ref && f.ref.column === "pub_date");
  // A paper in the library without its file: nothing to read or chat with,
  // so those actions give way to attaching one.
  const noPdf = doc?.has_pdf === false;
  // An imported paper whose PDF is still being processed: on its way, not
  // missing, so nothing offers to attach one.
  const pdfProcessing = !!doc && pdfPending(doc);
  const pageCount = doc?.page_count ?? 0;
  // A count means something only once it has been fetched: without the
  // timestamp, 0 is "never asked", not "nobody cites this".
  const citationCount = doc?.citation_count_fetched_at ? (doc?.citation_count ?? 0) : 0;

  // How many the two sub-panels hold. The stored counts on the document are
  // the authority for cited-by (upstream knows of more than it will list), and
  // the fetched rows for references.
  const refCount = citations.length;
  const citedByCount = Math.max(citedBy.length, citationCount);


  const facts: React.ReactNode[] = [];
  // A retraction leads the line: it changes whether the paper should be cited
  // at all, and it links to the notice that says why.
  if (doc?.retraction) {
    const r = doc.retraction;
    const label = retractionFact(r);
    facts.push(r.notice_doi
      ? <a key="retraction" className="doc-pane-fact doc-pane-fact--retracted" href={`https://doi.org/${r.notice_doi}`} target="_blank" rel="noopener noreferrer" title={retractionTitle(r)}>{label}</a>
      : <span key="retraction" className="doc-pane-fact doc-pane-fact--retracted" title={retractionTitle(r)}>{label}</span>);
  }
  // What a work that is not a paper is leads the line; a paper's type is
  // what a reader assumes, and is changed from the menu.
  if (doc && (workKind !== "paper" || typeOnFacts)) {
    facts.push(<TypePicker key="kind" doc={doc} canEdit={canEditMeta} onChange={setItemType} className="doc-pane-fact" autoOpen={typeOnFacts} />);
  }
  if (isWeb || datedInDetails) {
    // The full date is edited on the Page tab; the line only reads it.
    if (doc?.pub_year) facts.push(<span key="year" className="doc-pane-fact">{doc.pub_year}</span>);
  } else if (canEditMeta) {
    facts.push(<DocPaneEditBadge key="year" value={doc?.pub_year || ""} label="year" placeholder="YYYY" onSave={(v) => patchDocMeta("pub_year", v)} className="doc-pane-fact" />);
  } else if (doc?.pub_year) {
    facts.push(<span key="year" className="doc-pane-fact">{doc.pub_year}</span>);
  }
  if (pageCount > 0 && !isWeb) {
    facts.push(<span key="pages" className="doc-pane-fact">{pageCount} {pageCount === 1 ? "page" : "pages"}</span>);
  }
  // The two citation facts are also the doors to the lists behind them: the
  // count is the thing a reader would click anyway, so it is the control. An
  // authoritative zero still shows, inert: "0 references" is an answer, and
  // leaving the fact out entirely reads as "we never looked".
  // Without a DOI there is nothing upstream to have asked, so a zero there is
  // "unknown", not an answer — and "0 references · cited by 0" on a scanned
  // PDF read as a verdict on it. Only a paper with an identity shows a zero.
  const zeroIsAnswer = citationsFetched && !!doc?.doi;
  if (!refDisabled && (citationsLoading || refCount > 0 || zeroIsAnswer)) {
    facts.push(
      <button
        key="refs"
        type="button"
        className="doc-pane-fact doc-pane-fact--link"
        onClick={() => setRefsPanel("references")}
        disabled={citationsLoading || refCount === 0}
        title={refCount === 0 ? "No references were extracted from this paper" : "See every reference in this paper"}
      >
        {citationsLoading ? "…" : refCount} reference{refCount === 1 ? "" : "s"}
      </button>,
    );
  }
  if (!citedByDisabled && (citedByLoading || citedByCount > 0 || zeroIsAnswer)) {
    facts.push(
      <button
        key="cites"
        type="button"
        className="doc-pane-fact doc-pane-fact--link"
        onClick={() => setRefsPanel("citedby")}
        disabled={citedByLoading || citedBy.length === 0}
        title={citedBy.length === 0 ? "No citing papers are listed for this paper" : "See the papers that cite this one"}
      >
        cited by {citedByLoading ? "…" : citedByCount.toLocaleString()}
      </button>,
    );
  }

  const paneToolbar = (
    <div className="doc-pane-toolbar">
      {isPhone && !noPdf && (
        <button className="doc-pane-toolbar-btn doc-pane-toolbar-btn--primary" onClick={startReading} title="Read this paper full screen">
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M2 3h6a4 4 0 0 1 4 4v14a3 3 0 0 0-3-3H2z" /><path d="M22 3h-6a4 4 0 0 0-4 4v14a3 3 0 0 1 3-3h7z" /></svg>
          <span className="doc-pane-toolbar-btn__label">
            {doc && doc.read_pages_max > 1 && doc.page_count > 0 && doc.read_pages_max < doc.page_count ? "Continue" : "Read"}
          </span>
        </button>
      )}
      {noPdf && pdfProcessing ? (
        <button className="doc-pane-toolbar-btn" onClick={() => setSummaryTab("pdf")} title="Its PDF came with the import and is being processed.">
          <svg className="doc-pane-toolbar-btn__spin" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M21 12a9 9 0 1 1-6.2-8.55" /></svg>
          <span className="doc-pane-toolbar-btn__label">Processing PDF</span>
        </button>
      ) : noPdf ? (
        <button className="doc-pane-toolbar-btn" onClick={() => setSummaryTab("pdf")} title={isWeb ? "No copy of this page is stored. Attach a PDF of it to read and chat with it." : `This ${workKind === "paper" ? "paper" : "entry"} has no PDF yet. Attach one to read and chat with it.`}>
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M21.44 11.05l-9.19 9.19a6 6 0 0 1-8.49-8.49l9.19-9.19a4 4 0 0 1 5.66 5.66l-9.2 9.19a2 2 0 0 1-2.83-2.83l8.49-8.48" /></svg>
          <span className="doc-pane-toolbar-btn__label">Attach PDF</span>
        </button>
      ) : (
      <button className="doc-pane-toolbar-btn" onClick={() => onChatWithPaper({ id: docId, title: doc?.description || doc?.file_name || "Document" })} title={isWeb ? "Chat with this page" : workKind === "paper" ? "Chat with this paper" : "Chat with this document"}>
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" /></svg>
        <span className="doc-pane-toolbar-btn__label">Chat</span>
      </button>
      )}
      <div className="doc-pane-cite-wrapper">
        {(() => {
          const citeUnavailable = !bibtex && !bibtexLoading;
          const citeTitle = bibtexLoading
            ? "Loading citation data…"
            : citeUnavailable
              ? "Couldn't load citation data. Check your connection and reopen this paper."
              : "Cite (APA, IEEE, ACM, MLA, Chicago, BibTeX)";
          return (
            <>
              <button
                className={`doc-pane-toolbar-btn${citeOpen ? " doc-pane-toolbar-btn--active" : ""}${citeUnavailable ? " doc-pane-toolbar-btn--disabled" : ""}`}
                onClick={() => setCiteOpen((o) => !o)}
                // The citation processor is a separate chunk; start fetching it
                // on the way to a click so the first citation is not kept waiting.
                onPointerEnter={preloadCitationEngine}
                onFocus={preloadCitationEngine}
                aria-expanded={citeOpen}
                aria-haspopup="dialog"
                aria-disabled={citeUnavailable}
                title={citeTitle}
                disabled={citeUnavailable}
              >
                <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M3 21c3-3 3-6 3-9V5h6v7c0 3 0 6-3 9"/><path d="M13 21c3-3 3-6 3-9V5h6v7c0 3 0 6-3 9"/></svg>
                <span className="doc-pane-toolbar-btn__label">Cite</span>
              </button>
              {citeOpen && (
                <CitePopover
                  bibtex={bibtex}
                  loading={bibtexLoading}
                  bibUrl={`/api/user/documents/${docId}/bib`}
                  retraction={doc?.retraction ?? null}
                  onCiteKeySave={canEditMeta ? saveCiteKey : undefined}
                  onClose={() => setCiteOpen(false)}
                />
              )}
            </>
          );
        })()}
      </div>
      <div ref={overflowWrapperRef} className="doc-pane-overflow-wrapper" onKeyDown={(e) => { if (e.key === "Escape" && overflowMenuOpen) { e.stopPropagation(); setOverflowMenuOpen(false); } }}>
        <button className="doc-pane-toolbar-btn doc-pane-toolbar-btn--overflow" onClick={() => setOverflowMenuOpen((o) => !o)} title="More actions" aria-label="More actions" aria-expanded={overflowMenuOpen} aria-haspopup="true">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="12" cy="5" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="12" cy="19" r="1"/></svg>
        </button>
        {/* On a phone the menu is a sheet at the bottom of the screen, and a
            tap anywhere off it is the way out — which is most of the screen,
            and the first thing a thumb reaches for. */}
        {overflowMenuOpen && isPhone && (
          <div className="doc-pane-overflow-backdrop" onClick={() => setOverflowMenuOpen(false)} aria-hidden="true" />
        )}
        {overflowMenuOpen && (
          <div className="lib-tab-menu doc-pane-overflow-menu" role="menu" ref={overflowSheetRef}>
            {!noPdf && (
            <a className="lib-tab-menu__item doc-pane-overflow-item" href={`/api/documents/${docId}/download`} onClick={() => setOverflowMenuOpen(false)} role="menuitem">
              <IconDownload /> {isWeb ? "Download snapshot (PDF)" : "Download PDF"}
            </a>
            )}
            {!noPdf && (
            <button type="button" className="lib-tab-menu__item doc-pane-overflow-item" onClick={() => { setOverflowMenuOpen(false); void downloadPdfWithAnnotations(docId, sharedHighlights); }} role="menuitem">
              <IconDownload /> Download with annotations
            </button>
            )}
            {/* Same verb, same place as in the row's menu: the phone's own
                share sheet, or the link on the clipboard where it has none. */}
            {isPhone && doc && (
              <button className="lib-tab-menu__item doc-pane-overflow-item" role="menuitem" onClick={() => {
                const url = paperShareUrl({ id: docId, doi: doc.doi });
                setOverflowMenuOpen(false);
                if (typeof navigator.share === "function") navigator.share({ title: doc.description || doc.file_name || "Paper", url }).catch(() => {});
                else void navigator.clipboard?.writeText(url).catch(() => {});
              }}>
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8"/><polyline points="16 6 12 2 8 6"/><line x1="12" y1="2" x2="12" y2="15"/></svg>
                Share…
              </button>
            )}
            {/* The map is desktop-only, so a phone is not offered a way to it.
                A web page has no place in a citation graph. */}
            {!isPhone && !isWeb && (
              <button className="lib-tab-menu__item doc-pane-overflow-item" role="menuitem" onClick={() => { setOverflowMenuOpen(false); rememberLibraryView({ detailTab: summaryTab }); navigate(discoveryMapUrl(docId)); }}>
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10"/><polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76"/></svg>
                Show on discovery map
              </button>
            )}
            {!sharedOwnerName && (
              <button className="lib-tab-menu__item doc-pane-overflow-item" role="menuitem" onClick={() => { setOverflowMenuOpen(false); setMoveModalOpen(true); }}>
                <IconFolder /> Add to collections…
              </button>
            )}
            {!sharedOwnerName && (
              <button className="lib-tab-menu__item doc-pane-overflow-item" role="menuitem" onClick={() => { setOverflowMenuOpen(false); setEditingMeta(true); setSheetExpanded(true); }}>
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M12 20h9" /><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" /></svg>
                Edit details
              </button>
            )}
            {!sharedOwnerName && doc && (
              // How the entry is cited: a paper, a report, a book, a page. A
              // menu holds only menu items, so this one puts the picker on the
              // facts line and opens it there.
              <button className="lib-tab-menu__item doc-pane-overflow-item doc-pane-overflow-type" role="menuitem" onClick={() => { setOverflowMenuOpen(false); setTypeOnFacts(true); }}>
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" /><polyline points="14 2 14 8 20 8" /></svg>
                <span>Kind of work</span>
                <span className="doc-pane-overflow-type__value">{itemTypeLabel(doc.item_type) || untypedLabel(doc)}</span>
              </button>
            )}
            {!isWeb && (
            <button className="lib-tab-menu__item doc-pane-overflow-item" role="menuitem" onClick={() => { setOverflowMenuOpen(false); setRefetchModalOpen(true); }}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="23 4 23 10 17 10" /><polyline points="1 20 1 14 7 14" /><path d="M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15" /></svg>
              Refetch metadata
            </button>
            )}
            <div className="paper-context-menu__sep" />
            {onDelete ? (
              <button className="lib-tab-menu__item doc-pane-overflow-item lib-tab-menu__item--danger" role="menuitem" onClick={() => { setOverflowMenuOpen(false); onDelete(docId); onClose(); }}>
                <IconTrash /> Delete
              </button>
            ) : confirmDeleteDocId === docId ? (
              <div className="lib-tab-menu__confirm doc-pane-overflow-item doc-pane-overflow-item--confirm">
                <span>Move to trash?</span>
                <button className="doc-pane-overflow-confirm-btn" onClick={() => { setConfirmDeleteDocId(null); setOverflowMenuOpen(false); }}>Cancel</button>
                <button className="doc-pane-overflow-confirm-btn doc-pane-overflow-confirm-btn--danger" onClick={() => handleDeleteDoc(docId)}>Delete</button>
              </div>
            ) : (
              <button className="lib-tab-menu__item doc-pane-overflow-item lib-tab-menu__item--danger" role="menuitem" onClick={() => setConfirmDeleteDocId(docId)}>
                <IconTrash /> Delete
              </button>
            )}
          </div>
        )}
      </div>
    </div>
  );

  return (
    <>
      {!docked && (
        <div ref={backdropRef} className={`doc-summary-backdrop${paneClosing ? " doc-summary-backdrop--closing" : ""}`} onMouseDown={!paneClosing ? closeWithAnimation : undefined} aria-label="Close document details" />
      )}
      <aside ref={sheetRef} tabIndex={-1} data-nav-zone="detail" className={`doc-summary-pane${docked ? " doc-summary-pane--docked" : " doc-summary-pane--drop"}${paneClosing ? " doc-summary-pane--closing" : ""}${reading ? " doc-summary-pane--reading" : ""}${isPhone && editingMeta ? " doc-summary-pane--editing" : ""}${isPhone && !docked && sheetExpanded ? " doc-summary-pane--expanded" : ""}`} onContextMenu={handlePaneContextMenu}>
        {/* The sheet's grab handle — a real element rather than a pseudo, so
            the gesture has something to start on that is unambiguously the
            sheet and not the content under it. */}
        {isPhone && !docked && <div className="doc-sheet-grab" data-sheet-handle aria-hidden="true" />}
        {/* The paper stays mounted underneath while a sub-panel is open, so
            stepping back to it costs nothing — no refetch, and the PDF keeps
            the page it was left on. */}
        <div ref={paperRef} className={`doc-summary-pane__paper${refsPanel ? " doc-summary-pane__paper--hidden" : ""}`}>
        {/* The pane's own chrome: where this paper sits in the shelf behind
            it, the two steps along that shelf, and the way out. The close
            button used to sit on the title's line, which cost the title a
            column of width on every paper to hold one control that never
            moves — and left the reader no way to reach the next paper without
            going back to the list first. */}
        <DocPaneNavbar
          nav={navTotal !== undefined && navTotal > 0 ? {
            index: navIndex ?? 0,
            total: navTotal,
            onPrev: navIndex !== undefined ? onNavPrev : undefined,
            onNext: navIndex !== undefined ? onNavNext : undefined,
          } : undefined}
          actions={<>
            {!isPhone && paneToolbar}
            {isPhone && editingMeta && (
              <button type="button" className="doc-pane-edit-done" onClick={() => setEditingMeta(false)}>Done</button>
            )}
          </>}
          onClose={closeWithAnimation}
          closeProps={{ "data-nav-action": "close-detail" }}
        />

        {/* Identity block. Title, byline, venue, facts, filing — in the order
            a reader asks for them, each on its own line at one step of the
            type scale, so the whole paper is legible in a glance. The actions
            moved down to the tab strip, which had the room and gives them a
            fixed place to live; the close button moved up to the chrome row. */}
        <div ref={headerRef} key={isPhone ? docId : undefined} className={`doc-summary-pane-header${isPhone && swapFrom ? ` doc-summary-pane-header--from-${swapFrom}` : ""}`} onAnimationEnd={(e) => { if (e.target === e.currentTarget) setSwapFrom(null); }}>
          {(filterCollection || filterTags.length > 0 || search) && (
            <div className="doc-pane-breadcrumb">
              <span className="doc-pane-breadcrumb__root">Library</span>
              {filterCollection && <><span className="doc-pane-breadcrumb__sep">&rsaquo;</span><span>{filterCollection === "__uncategorized" ? "Uncategorized" : filterCollection === "__archive" ? "Archive" : filterCollection}</span></>}
              {filterTags.map((id) => { const t = allTags.find((x) => x.id === id); return t ? <span key={id}><span className="doc-pane-breadcrumb__sep">&rsaquo;</span><span className="doc-pane-breadcrumb__tag">{t.name}</span></span> : null; })}
              {search && <><span className="doc-pane-breadcrumb__sep">&rsaquo;</span><span className="doc-pane-breadcrumb__search">&ldquo;{search}&rdquo;</span></>}
            </div>
          )}

          <div className="doc-pane-head__row">
            <DocPaneEditField value={doc?.description || (doc?.file_name || "").replace(/\.pdf$/i, "")} label="Title" placeholder="Add title" onSave={(v) => patchDocMeta("description", v)} className="doc-pane-edit-title" />
          </div>

          {/* Everything under the title folds away while the PDF is open. The
              1fr → 0fr grid row animates an unknown height without measuring
              it; overflow only clips during the fold so the tag dropdown and
              the inline editors are not cut off at rest. */}
          <div className="doc-pane-head__details">
            <div className="doc-pane-head__details-inner">
              <DocPaneAuthorsField value={doc?.authors || ""} creators={creators} label="Authors" placeholder="Add authors" onSave={saveCreators} onAuthorClick={onOpenAuthor && ((name: string) => onOpenAuthor(name, doc?.doi || undefined))} className="doc-pane-edit-authors" />

              {/* The venue gets the line under the byline rather than a slot in
                  the facts run. It is the only one of them long enough to need
                  a line, and the one a reader reads as part of the citation
                  rather than as a statistic about the paper. */}
              {/* Venue and facts share a wrapper that is layout-neutral on a
                  desktop (display: contents) and lets a phone set them as one
                  wrapping run of text. */}
              <div className="doc-pane-factline">
              {isWeb ? (
                // The site the page is on, named or not: a web page always
                // has somewhere it lives, and this line is where to say so.
                canEditMeta ? (
                  <DocPaneEditBadge value={doc?.venue || ""} label="site name" placeholder={webHost(doc?.source_url) || "Site name"} onSave={(v) => patchDocMeta("venue", v)} className="doc-pane-venue" />
                ) : (doc?.venue || webHost(doc?.source_url)) ? (
                  <cite className="doc-pane-venue">{doc?.venue || webHost(doc?.source_url)}</cite>
                ) : null
              ) : hasWorkDetails && (workKind !== "paper" || doc?.item_type === "thesis") ? (
                // Who issued it, or the book or event it is part of; edited
                // with its other facts in the Details tab.
                // Named once when the issuer is also the author ("3GPP").
                doc && sourceOf(doc) && sourceOf(doc).trim().toLowerCase() !== (doc.authors ?? "").trim().toLowerCase()
                  ? <cite className="doc-pane-venue" title={sourceOf(doc)}>{sourceOf(doc)}</cite>
                  : null
              ) : canEditMeta ? (
                <DocPaneEditBadge value={doc?.venue || ""} label="venue" placeholder="e.g. NeurIPS" onSave={(v) => patchDocMeta("venue", v)} className="doc-pane-venue" />
              ) : doc?.venue ? (
                <cite className="doc-pane-venue" title={doc.venue}>{doc.venue}</cite>
              ) : null}

              {(facts.length > 0 || webUrl || doc?.doi || doc?.dblp_rec || artifacts.length > 0 || (!sharedOwnerName && doc?.is_research_paper)) && (
                <div className="doc-pane-facts">
                  {facts.map((f, i) => (
                    <span className="doc-pane-facts__item" key={i}>
                      {i > 0 && <span className="doc-pane-facts__sep" aria-hidden="true">·</span>}
                      {f}
                    </span>
                  ))}
                  {/* The two places the paper lives online close the line on
                      its right edge: they are the only things on it that leave
                      the app, and they belong with the facts they identify
                      rather than in among the shelf and the tags below. */}
                  {isWeb ? (
                    webUrl && (
                      <div className="doc-pane-meta-links doc-pane-facts__links">
                        <a className="doc-pane-meta-badge doc-pane-meta-badge--link doc-pane-meta-badge--visit" href={webUrl} target="_blank" rel="noopener noreferrer" title={webUrl}>
                          <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" /><polyline points="15 3 21 3 21 9" /><line x1="10" y1="14" x2="21" y2="3" /></svg>
                          {webHost(webUrl)}
                        </a>
                      </div>
                    )
                  ) : (doc?.doi || doc?.dblp_rec || license || artifacts.length > 0 || (!sharedOwnerName && doc?.is_research_paper)) && (
                    <div className="doc-pane-meta-links doc-pane-facts__links">
                      {artifacts.length > 0 && (
                        <a
                          className="doc-pane-meta-badge doc-pane-meta-badge--artifact"
                          href={artifacts[0].url}
                          target="_blank"
                          rel="noopener noreferrer"
                          title="Open-source code and artifacts"
                        >
                          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                            <polyline points="16 18 22 12 16 6" /><polyline points="8 6 2 12 8 18" />
                          </svg>
                          Code
                        </a>
                      )}
                      {doc?.doi ? (
                        <span className="doc-pane-meta-badge doc-pane-meta-badge--doi-group">
                          <a className="doc-pane-meta-badge-link" href={`https://doi.org/${doc.doi}`} target="_blank" rel="noopener noreferrer" title={doc.doi}>DOI</a>
                          {!sharedOwnerName && (
                            <DocPaneEditBadge value={doc.doi} label="DOI" placeholder="10.xxxx/yyyy" onSave={(v) => patchDocMeta("doi", v)} className="doc-pane-meta-badge--doi-edit" display={() => (
                            <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-label="Edit DOI"><path d="M12 20h9" /><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" /></svg>
                          )} />
                          )}
                        </span>
                      ) : !sharedOwnerName && doc?.is_research_paper ? (
                        <DocPaneEditBadge value="" label="DOI" placeholder="10.xxxx/yyyy" onSave={(v) => patchDocMeta("doi", v)} />
                      ) : null}
                      {license && (() => {
                        // The licence of the paper's open-access copy, which
                        // decides whether a conversation citing it can be
                        // shared publicly.
                        const title = license.permissive
                          ? `Licence: ${license.label}. Conversations citing it can be shared publicly.`
                          : `Licence: ${license.label}. Conversations citing it can't be shared by public link.`;
                        return license.url && /^https?:\/\//.test(license.url)
                          ? <a className="doc-pane-meta-badge doc-pane-meta-badge--link" href={license.url} target="_blank" rel="noopener noreferrer" title={title}>{license.label}</a>
                          : <span className="doc-pane-meta-badge" title={title}>{license.label}</span>;
                      })()}
                      {doc?.dblp_rec && <a className="doc-pane-meta-badge doc-pane-meta-badge--link" href={`https://dblp.uni-trier.de/rec/${doc.dblp_rec}`} target="_blank" rel="noopener noreferrer" title="View on DBLP (computer science bibliography)">DBLP</a>}
                    </div>
                  )}
                </div>
              )}
              </div>

              {/* How the paper is filed, plus the two places it lives online. */}
              <div className="doc-pane-metadata">
                {(() => {
                  // Every collection the paper is filed in, not just the legacy
                  // primary path: the list row shows them all, so the pane must too.
                  const paths = doc?.collections?.length ? doc.collections : doc?.collection ? [doc.collection] : [];
                  return paths.map((path) => {
                    const label = path.split("/").pop() || path;
                    return sharedOwnerName ? (
                      <span key={path} className="doc-pane-meta-badge doc-pane-meta-badge--collection" title={path}>
                        <IconFolder /> {label}
                      </span>
                    ) : (
                      <button
                        key={path}
                        className="doc-pane-meta-badge doc-pane-meta-badge--collection doc-pane-meta-badge--collection-btn"
                        onClick={() => setMoveModalOpen(true)}
                        title={`${path} (change collections)`}
                      >
                        <IconFolder /> {label}
                      </button>
                    );
                  });
                })()}
                <DocPaneTags docId={docId} tags={docTags} allTags={allTags} onChanged={refreshDocTags} onAllTagsChanged={onTagsChange} />
              </div>
            </div>
          </div>
        </div>

        {/* Shared provenance banner */}
        {sharedOwnerName && (
          <div className="doc-pane-shared-banner">
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" /><circle cx="9" cy="7" r="4" /><path d="M23 21v-2a4 4 0 0 0-3-3.87" /><path d="M16 3.13a4 4 0 0 1 0 7.75" /></svg>
            <span>Shared by {sharedOwnerName}</span>
            {sharedPermission && (
              <span className={`doc-pane-shared-banner__perm doc-pane-shared-banner__perm--${sharedPermission}`}>
                {sharedPermission === "write" ? "Can edit" : "Read only"}
              </span>
            )}
          </div>
        )}

        {doc?.published_version && (
          <PublishedVersionNotice
            doc={doc}
            canEdit={!sharedOwnerName}
            onChanged={() => { onDocumentsChange(); setReloadKey((k) => k + 1); }}
          />
        )}

        {/* Where Auto filed this paper, or would file it */}
        {doc && !sharedOwnerName && (
          <AutofileNotice
            docId={doc.id}
            collectionKey={`${doc.collection_id ?? ""}|${doc.collection ?? ""}`}
            onChanged={() => { onDocumentsChange(); onCollectionsChange(); }}
          />
        )}

        {/* The PDF is stored and readable, but was too large to embed: say so
            here, or chat and search silently never find it. */}
        {doc?.embedding_skipped === "too_large" && (
          <div className="dup-notice" role="note">
            <span className="dup-notice__icon" aria-hidden="true">
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <circle cx="12" cy="12" r="10" /><line x1="12" y1="8" x2="12" y2="12" /><line x1="12" y1="16" x2="12.01" y2="16" />
              </svg>
            </span>
            <div className="dup-notice__body">
              <p className="dup-notice__title">Not searchable</p>
              <p className="dup-notice__text">
                This PDF is too large to process for search, so chat and library search won't find its contents. You can still read it in the PDF tab.
              </p>
            </div>
          </div>
        )}

        {/* Possible-duplicate notice from the post-ingestion check */}
        {doc?.possible_duplicate_of && (
          <DuplicateNotice
            doc={doc}
            original={allDocuments.find((d) => d.id === doc.possible_duplicate_of)}
            onOpenDoc={onOpenDoc}
            onDismissed={onDocumentsChange}
          />
        )}

        {/* The tab strip and the paper's actions. On a desktop the actions
            ride at the right end of the strip, which has the width to spare.
            A phone has none, and the strip is the thing that has to stay
            reachable while the body scrolls — so there the actions take a row
            of their own above it and only the tabs are sticky. */}
        {isPhone && <div className="doc-pane-actionbar">{paneToolbar}</div>}
        <div className="doc-pane-tabbar">
          <div className="doc-summary-pane-tabs" role="tablist" aria-label="Document details"
            onKeyDown={(e) => {
              const tabs = ["summary", "notes", "highlights", "pdf"] as const;
              const idx = tabs.indexOf(summaryTab as typeof tabs[number]);
              if (e.key === "ArrowRight") { e.preventDefault(); setSummaryTab(tabs[(idx + 1) % tabs.length]); (e.currentTarget.children[(idx + 1) % tabs.length] as HTMLElement)?.focus(); }
              if (e.key === "ArrowLeft") { e.preventDefault(); setSummaryTab(tabs[(idx - 1 + tabs.length) % tabs.length]); (e.currentTarget.children[(idx - 1 + tabs.length) % tabs.length] as HTMLElement)?.focus(); }
            }}
          >
            {(["summary", "notes", "highlights", "pdf"] as const).map((tab) => (
              <button key={tab} className={`doc-summary-tab${summaryTab === tab ? " doc-summary-tab--active" : ""}`} onClick={() => setSummaryTab(tab)} onPointerEnter={tab === "pdf" ? warmPdf : undefined} onFocus={tab === "pdf" ? warmPdf : undefined} role="tab" aria-selected={summaryTab === tab} tabIndex={summaryTab === tab ? 0 : -1}>
                {tab === "summary" ? (isWeb ? "Page" : hasWorkDetails && workKind !== "paper" ? "Details" : "Summary") : tab === "notes" ? "Notes" : tab === "highlights" ? "Highlights" : isWeb ? "Snapshot" : "PDF"}
                {tab === "highlights" && sharedHighlights.length > 0 && <span className="doc-summary-tab__badge">{sharedHighlights.length}</span>}
              </button>
            ))}
          </div>
          {/* Desktop: the actions ride the pane's top bar (see below), so
              the tab strip is tabs only and never has to wrap them onto a
              row of their own above it. */}
        </div>

        {/* Tab content */}
        {summaryTab === "notes" ? (
          <div className="doc-summary-pane-body">
            <Suspense fallback={<LazyPaneFallback />}>
              <DocPaneNotes docId={docId} canWrite={canWriteNotes} />
            </Suspense>
          </div>
        ) : summaryTab === "pdf" && noPdf ? (
          <div className="doc-summary-pane-body doc-summary-pane-body--pdf">
            <AttachPdfPanel docId={docId} doi={doc?.doi} canAttach={!sharedOwnerName} kind={filelessKind(doc?.item_type)} web={isWeb} noun={workKind === "paper" ? "paper" : (itemTypeLabel(doc?.item_type) || "document").toLowerCase()} sourceUrl={doc?.source_url} processing={pdfProcessing} onAttached={onDocumentsChange} />
          </div>
        ) : summaryTab === "pdf" ? (
          <div className="doc-summary-pane-body doc-summary-pane-body--pdf">
            <Suspense fallback={<LazyPaneFallback />}>
              <PdfViewer docId={docId} hideMetaHeader floatingReadButton highlightText="" externalHighlights={sharedHighlights} onHighlightsChange={setSharedHighlights} scrollToPage={hlScrollToPage} onScrollToPageDone={() => setHlScrollToPage(undefined)} autoReadingMode={autoReadingMode || readLaunch} onReadingModeExit={isPhone ? handleReadingModeExit : undefined} />
            </Suspense>
          </div>
        ) : summaryTab === "highlights" ? (
          <div className="doc-summary-pane-body">
            <DocPaneHighlights docId={docId} externalHighlights={sharedHighlights} onHighlightsChange={setSharedHighlights} onNavigate={handleHighlightNavigate} />
          </div>
        ) : isWeb && doc ? (
          <div className="doc-summary-pane-body doc-summary-pane-body--summary">
            <WebPageDetails key={docId} doc={doc} canEdit={canEditMeta} onSave={patchWebField} onOpenSnapshot={() => setSummaryTab("pdf")} />
          </div>
        ) : (
          <div className="doc-summary-pane-body doc-summary-pane-body--summary">
            {hasWorkDetails && doc && <WorkDetails key={docId} doc={doc} itemType={detailType} canEdit={canEditMeta} onSave={patchWorkField} onConfirm={confirmWorkField} />}
            {/* Two blocks, one reading order. Stacked — abstract first — while
                the pane is a column; side by side once it is wide enough to
                hold a second rail, where the paper's own abstract and the
                generated summary can be read against each other instead of
                one scrolling the other off the screen. The abstract leads in
                the markup either way, so what a screen reader hears is the
                order it has always been. */}
            <div className={`doc-summary-layout${abstract ? " doc-summary-layout--split" : ""}`}>
            {/* Abstract. Clamped until asked for in full: it is the longest
                block above the summary, and a reader deciding whether to open
                the PDF reads its first sentences, not all of it. How many
                lines the cut leaves is the pane's to say — a rail has room
                for more than a narrow column — so the control appears only
                when there is something still hidden behind it. */}
            {abstract && (
              <aside className="doc-pane-abstract doc-summary-layout__aside">
                <h3 className="doc-pane-abstract__label">Abstract</h3>
                <p ref={abstractRef} className={`doc-pane-abstract__text${abstractExpanded ? "" : " doc-pane-abstract__text--clamped"}`}>
                  {abstract}
                </p>
                {(abstractExpanded || abstractClipped) && (
                  <button
                    type="button"
                    className="doc-pane-abstract__more"
                    onClick={() => setAbstractExpanded((v) => !v)}
                    aria-expanded={abstractExpanded}
                  >
                    {abstractExpanded ? "less" : "more"}
                  </button>
                )}
              </aside>
            )}

            <div className="doc-summary-layout__main">
            {/* AI Summary */}
            <div className="doc-ai-summary-section">
              {/* "AI summary", not "Summary": the tab above already says
                  Summary, and an abstract may sit beside this one. */}
              <h3 className="doc-summary-heading doc-ai-summary-heading">
                AI summary
                <span className="doc-ai-summary-note">Generated from excerpts of the PDF</span>
                {summaryLoading && <span className="spinner spinner--sm" style={{ marginLeft: 6 }} />}
              </h3>
              {summaryLoading ? (
                <div className="doc-summary-skeleton">
                  <div className="skeleton-line skeleton-line--80" /><div className="skeleton-line" /><div className="skeleton-line skeleton-line--90" />
                  <div className="skeleton-line skeleton-line--60" /><div className="skeleton-line" /><div className="skeleton-line skeleton-line--70" />
                </div>
              ) : (
                summary?.trim() ? (
                  <div className="doc-summary-pane-content">
                    <DocAiSummary summary={summary} />
                  </div>
                ) : (
                  // An empty heading read as if the citation note below it
                  // were the summary. Say there is none yet instead.
                  <p className="doc-ai-summary-empty">{doc?.embedding_skipped === "too_large"
                    ? "No summary: this PDF is too large to process."
                    : "Summary appears after processing."}</p>
                )
              )}
            </div>

            {/* Why the citation facts in the header are missing, when they
                are. The banner used to live inside the references section,
                which is a sub-panel now — but the reader who needs to read it
                is the one looking at the header and not finding a count. */}
            {detailDocJobPending && !refDisabled && (
              <div className="doc-refs-pending-banner">
                <span className="spinner spinner--sm" />
                <span>Extracting references{detailDocJob?.stage ? ` (${detailDocJob.stage})` : ""}…</span>
              </div>
            )}
            {/* Citation availability is about the header's citation facts,
                not the summary above, so it is set as a labelled note in the
                citations' own section rather than as an amber alert. */}
            {noDoiUnavailable && (
              <div className="doc-pane-dblp-warning doc-pane-cite-note">
                <span className="doc-pane-cite-note__label">Citations</span>
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10"/><line x1="12" y1="8" x2="12" y2="12"/><line x1="12" y1="16" x2="12.01" y2="16"/></svg>
                <span>Unavailable: this paper has no DOI.</span>
              </div>
            )}
            {doiNotIndexed && (
              <div className="doc-pane-dblp-warning doc-pane-cite-note">
                <span className="doc-pane-cite-note__label">Citations</span>
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10"/><line x1="12" y1="8" x2="12" y2="12"/><line x1="12" y1="16" x2="12.01" y2="16"/></svg>
                <span>Unavailable: the DOI isn't indexed by OpenCitations or OpenAlex yet.</span>
              </div>
            )}

            {/* Citations per year */}
            {citationTrends.length > 1 && (() => {
              return (
                <div className="doc-citations-section">
                  <button className="doc-citations-toggle" onClick={() => setCitationTrendsOpen((o) => !o)} aria-expanded={citationTrendsOpen}>
                    <svg className={`doc-citations-toggle__chevron${citationTrendsOpen ? " doc-citations-toggle__chevron--open" : ""}`} width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="9 18 15 12 9 6" /></svg>
                    Citations per year
                  </button>
                  {citationTrendsOpen && (
                    <div className="doc-pane-citation-trends">
                      <Suspense fallback={<div style={{ height: 80 }} />}>
                        <CitationTrendChart data={citationTrends} />
                      </Suspense>
                      <div className="doc-pane-citation-source">Source: OpenCitations + OpenAlex</div>
                    </div>
                  )}
                </div>
              );
            })()}
            </div>{/* .doc-summary-layout__main */}
            </div>{/* .doc-summary-layout */}
          </div>
        )}
        </div>{/* .doc-summary-pane__paper */}

        {/* References and cited-by, one step deeper — the shape the author
            lookup already uses when it takes over this slot. */}
        {refsPanel && (
          <div className="doc-pane-subpanel">
            <DocPaneRefsPanel
              mode={refsPanel}
              paperTitle={doc?.description || doc?.file_name || "This paper"}
              collection={doc?.collection}
              citations={citations}
              citedBy={citedBy}
              loading={refsPanel === "references" ? citationsLoading : citedByLoading}
              libraryDois={libraryDois}
              onOpenDoc={onOpenDoc}
              onOpenAuthor={onOpenAuthor}
              onBack={() => setRefsPanel(null)}
              onClose={closeWithAnimation}
            />
          </div>
        )}
      </aside>

      {moveModalOpen && doc && (
        <MoveToCollectionModal
          docId={docId}
          docTitle={doc.description || doc.file_name || "Document"}
          currentCollection={doc.collection ?? ""}
          currentCollections={doc.collections}
          collections={collections}
          onClose={() => setMoveModalOpen(false)}
          onMoved={() => { onDocumentsChange(); onCollectionsChange(); }}
        />
      )}

      {ctxMenu && (
        <div className="doc-pane-ctx-backdrop" onClick={() => setCtxMenu(null)} onContextMenu={(e) => { e.preventDefault(); setCtxMenu(null); }}>
          <div className="doc-pane-ctx-menu" role="menu" style={{ top: ctxMenu.y, left: ctxMenu.x }} onClick={(e) => e.stopPropagation()}>
            <button className="doc-pane-ctx-item" role="menuitem" onClick={() => { setCtxMenu(null); setRefetchModalOpen(true); }}>
              <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="23 4 23 10 17 10" /><polyline points="1 20 1 14 7 14" /><path d="M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15" /></svg>
              Refetch metadata
            </button>
          </div>
        </div>
      )}

      {refetchModalOpen && (
        <RefetchMetadataModal
          docId={docId}
          docTitle={doc?.description || doc?.file_name || "Document"}
          onClose={() => setRefetchModalOpen(false)}
          onRefreshed={reloadCitationData}
        />
      )}
    </>
  );
}
