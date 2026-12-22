import { useCallback, useEffect, useRef, useState } from "react";
import { Link, useLocation } from "react-router-dom";
import { authFetch } from "../lib/authFetch";
import { rateLimitedFetch } from "../lib/rateLimitedFetch";
import { uploadWithProgress } from "../lib/uploadWithProgress";
import { uploadZoteroInChunks, ZOTERO_MAX_BYTES } from "../lib/chunkedUpload";
import ZoteroHelpModal from "./ZoteroHelpModal";
import ImportLinkField from "./library/ImportLinkField";
import UploadCollectionPicker, { AUTO_TARGET, targetPhrase, type SharedTarget } from "./library/UploadCollectionPicker";
import { emitStorageChanged } from "../hooks/useStorageUsage";
import { classifyLibraryDrop, formatFileSize, isPdf } from "../lib/uploadFiles";
import { useExtension } from "../hooks/useExtension";
import { isOverlayPath, overlayLinkState } from "../lib/overlayRoutes";
import { useAICredits } from "../hooks/useAICredits";
import { creditsBlockAnswers, creditsUploadNote, renewalDay } from "../lib/aiCredits";
import { canRetryUpload } from "../lib/importFailure";

// ── Types ──────────────────────────────────────────────────────

type PendingStatus = "extracting" | "ready" | "submitting" | "queued" | "error" | "duplicate" | "confirm-shared";

/** Where Auto put (or proposes to put) a file. Only the destination: the
 *  classifier gives no reasons and none are shown. */
interface AutoTarget {
  id: string;
  path: string;
  shared: boolean;
  owner_name?: string;
  preselect: boolean;
}

type AutoFileMode = "off" | "suggest" | "on";

interface PendingFile {
  id: string;
  file: File;
  status: PendingStatus;
  /** Destination chosen when the file was added, so a retry files it in the
   *  same place even if the picker has moved on since. */
  collection: string;
  token?: string;
  description: string;
  authors: string;
  version: string;
  is_research_paper: boolean;
  errorMsg?: string;
  /** Sending the same file again could go through. */
  canRetry?: boolean;
  duplicate_of?: string;
  /** The collection Auto picked. */
  autoTarget?: AutoTarget;
  /** Where the file was sent: a collection value ("" is the main library).
   *  Unset until that is settled. */
  filedIn?: string;
  /** Auto proposed a shared collection and the reader kept the file out. */
  declinedShared?: boolean;
  /** Held while a shared-collection suggestion waits for the reader's OK. */
  heldPayload?: UploadReadyPayload;
}

export interface QueuedFileInfo {
  localId: string;
  fileName: string;
  title: string;
  authors: string;
  collection: string;
  isResearchPaper: boolean;
}

interface UploadReadyPayload {
  id: string;
  file: File;
  token: string;
  description: string;
  authors: string;
  version: string;
  is_research_paper: boolean;
  collection: string;
  /** What the leading pages said about the kind of work (a report, a
   *  standard, a book), sent back as read. */
  work: {
    item_type: string;
    publisher: string;
    number: string;
    pub_date: string;
    genre: string;
    isbn: string;
    /** The type's other facts (a chapter's book, a talk's event, a book's
     *  place and edition), keyed as lib/workFields.json. */
    extra: Record<string, string>;
    /** What came of the server's read of the pages ("ok", "unknown",
     *  "failed", "no_text"); a failed read is made again after upload. */
    work_inference: string;
  };
}

/** Which source the importer is pointed at. */
export type ImportMode = "pdf" | "zotero";

interface UploadPageProps {
  documents: unknown[];
  collections: string[];
  sharedCollections?: SharedTarget[];
  /** Collection to pre-select, derived from the user's current library view. */
  initialCollection?: string;
  /** Import source to open on. Lets a caller that already knows what the user
   *  asked for (e.g. the first-run "import from Zotero" button) land them on
   *  it directly instead of on the default PDF dropzone. */
  initialMode?: ImportMode;
  onDocumentsChange: () => void;
  onCollectionsChange: () => void;
  onClose?: () => void;
  onFileQueued?: (info: QueuedFileInfo) => void;
  onFileTitleResolved?: (
    localId: string,
    patch: { title?: string; authors?: string; isResearchPaper?: boolean },
  ) => void;
  onFileFailed?: (localId: string) => void;
  /** Open an existing document (used when a dropped file duplicates one). */
  onViewDuplicate?: (docId: string) => void;
  /** PDFs dropped directly onto the library, handed in to queue once on mount. */
  initialFiles?: File[];
  /** A link or DOI handed over by the phone's share sheet, ready to import. */
  initialLink?: string;
}

function placeholderTitleFor(file: File): string {
  const name = file.name;
  const dot = name.lastIndexOf(".");
  return dot > 0 ? name.slice(0, dot) : name;
}

function dragHasFiles(e: React.DragEvent): boolean {
  return Array.from(e.dataTransfer?.types ?? []).includes("Files");
}

function zoteroTooLargeMessage(size: number): string {
  return `This export is ${formatFileSize(size)}; the limit is ${formatFileSize(ZOTERO_MAX_BYTES)}. Export a few sub-collections at a time instead.`;
}

function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

// Mirrors the backend's ConcurrencyLimiter("ingest.parse", 2) on
// /extract-metadata (backend/user/handlers.go): past that many requests in
// flight the rest would bounce with a 429, so a drop runs through a pool of
// this size. Both upload endpoints also sit behind per-user rate budgets
// (ingest.parse, ingest.document) that a large drop outruns, so their calls go
// through rateLimitedFetch, which waits out a 429 per its Retry-After instead
// of marking the file failed.
const EXTRACT_METADATA_CONCURRENCY = 2;

async function runWithConcurrency<T>(items: T[], limit: number, worker: (item: T) => Promise<void>): Promise<void> {
  let next = 0;
  const lane = async () => {
    while (next < items.length) {
      const item = items[next++];
      await worker(item);
    }
  };
  await Promise.all(Array.from({ length: Math.min(limit, items.length) }, lane));
}

// ── Icons ──────────────────────────────────────────────────────

function IconSpinner() { return <span className="spinner" aria-hidden="true" />; }

function IconCheck() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="20 6 9 17 4 12" />
    </svg>
  );
}

function IconAlert() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="12" cy="12" r="10" /><line x1="12" y1="8" x2="12" y2="12" /><line x1="12" y1="16" x2="12.01" y2="16" />
    </svg>
  );
}

function IconCopy() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="9" y="9" width="13" height="13" rx="2" ry="2" />
      <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
    </svg>
  );
}

function IconX() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
    </svg>
  );
}

function IconUpload({ size = 28 }: { size?: number }) {
  return (
    <svg className="upload-v2__dropzone-icon" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
      <polyline points="17 8 12 3 7 8" />
      <line x1="12" y1="3" x2="12" y2="15" />
    </svg>
  );
}

function IconZotero({ size = 14 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={size > 20 ? 1.6 : 2} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20" /><path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z" />
    </svg>
  );
}

function IconPuzzle() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M20.5 13.5a3.5 3.5 0 0 1-5.8 2.65V20a2 2 0 0 1-4 0v-3.85A3.5 3.5 0 1 1 7.5 10.5H11V7a3.5 3.5 0 1 1 7 0v3.5h2.5a3 3 0 0 1 0 6Z" />
    </svg>
  );
}

function IconBack() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <line x1="19" y1="12" x2="5" y2="12" /><polyline points="12 19 5 12 12 5" />
    </svg>
  );
}

function StatusIcon({ status }: { status: PendingStatus }) {
  if (status === "extracting" || status === "ready" || status === "submitting") return <IconSpinner />;
  if (status === "queued") return <IconCheck />;
  if (status === "duplicate") return <IconCopy />;
  if (status === "confirm-shared") return <IconShared />;
  return <IconAlert />;
}

const STATUS_LABEL: Record<PendingStatus, string> = {
  extracting: "Reading metadata…",
  ready: "Adding…",
  submitting: "Adding…",
  queued: "Added",
  duplicate: "Already in your library",
  error: "Failed",
  "confirm-shared": "Waiting for you",
};

function IconShared() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" /><circle cx="9" cy="7" r="4" />
      <path d="M23 21v-2a4 4 0 0 0-3-3.87" /><path d="M16 3.13a4 4 0 0 1 0 7.75" />
    </svg>
  );
}

/** "Thesis/Ch2 Retrieval" → "Thesis › Ch2 Retrieval". */
function prettyPath(path: string): string {
  return path.split("/").join(" › ");
}

// ── Main Component ─────────────────────────────────────────────

interface ZoteroState {
  status: "idle" | "uploading" | "started" | "error";
  jobId?: string;
  message?: string;
  fileName?: string;
  /** Upload progress, 0–1, while uploading. */
  progress?: number;
  /** A bare .rdf: its items come in without the PDFs a zip would carry. */
  rdfOnly?: boolean;
  /** A reference file went to the reference importer. */
  refs?: boolean;
  withPdfs?: boolean;
}

export default function UploadPage({ documents, collections, sharedCollections = [], initialCollection = "", initialMode = "pdf", onDocumentsChange, onCollectionsChange, onClose, onFileQueued, onFileTitleResolved, onFileFailed, onViewDuplicate, initialFiles, initialLink = "" }: UploadPageProps) {
  const { credits: aiCredits } = useAICredits();
  const location = useLocation();
  const { detected: extensionDetected } = useExtension();
  const [selectedCollection, setSelectedCollectionState] = useState<string>(initialCollection);
  // The reader's own choice always wins over the Auto default, which only
  // arrives once the account's auto-file setting has loaded.
  const pickerTouched = useRef(initialCollection !== "");
  const setSelectedCollection = useCallback((value: string) => {
    pickerTouched.current = true;
    setSelectedCollectionState(value);
  }, []);
  const [autoFileMode, setAutoFileMode] = useState<AutoFileMode>("off");
  const destinationCount = collections.length + sharedCollections.length;
  const allowAuto = autoFileMode !== "off" && destinationCount > 0;
  const [pending, setPending] = useState<PendingFile[]>([]);
  const [isDragOver, setIsDragOver] = useState(false);
  // Counts dragenter/dragleave so the highlight doesn't flicker when the
  // cursor crosses child elements inside the dialog.
  const dragDepth = useRef(0);
  const [rejectedMsg, setRejectedMsg] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const zoteroInputRef = useRef<HTMLInputElement>(null);
  const [zoteroState, setZoteroState] = useState<ZoteroState>({ status: "idle" });
  const [showZoteroHelp, setShowZoteroHelp] = useState(false);
  const [zoteroAutoFetch, setZoteroAutoFetch] = useState(true);
  const [zoteroKeepCollections, setZoteroKeepCollections] = useState(true);
  const [importMode, setImportMode] = useState<ImportMode>(initialMode);
  const [linkImported, setLinkImported] = useState(false);

  const isAuto = selectedCollection === AUTO_TARGET;
  // Auto reads each PDF as it is uploaded, which a library import does not
  // do: there the picker shows, and the import uses, the main library.
  const zoteroTarget = isAuto ? "" : selectedCollection;
  const destination = importMode === "zotero" ? zoteroTarget : selectedCollection;
  const targetText = targetPhrase(destination, sharedCollections);
  const sharedTarget = selectedCollection.startsWith("shared:");

  useEffect(() => {
    let cancelled = false;
    authFetch("/api/user/preferences/auto-file", { credentials: "include" })
      .then((r) => (r.ok ? r.json() : null))
      .then((data) => {
        if (cancelled || !data) return;
        const mode = (data.mode ?? "off") as AutoFileMode;
        setAutoFileMode(mode);
        // Auto is the default destination once there is a real choice to
        // make; with a single collection the reader can just pick it.
        if (mode !== "off" && !pickerTouched.current && destinationCount >= 2) {
          setSelectedCollectionState(AUTO_TARGET);
        }
      })
      .catch(() => { /* Auto stays unavailable */ });
    return () => { cancelled = true; };
    // destinationCount is read once; collections arriving later must not
    // flip a destination the reader may already be looking at.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // A setting turned off elsewhere, or the last collection deleted, takes
  // Auto away; fall back to the main library rather than a dead value.
  useEffect(() => {
    if (!allowAuto && selectedCollection === AUTO_TARGET) setSelectedCollectionState("");
  }, [allowAuto, selectedCollection]);

  // ── State helpers ────────────────────────────────────────────

  const updatePending = useCallback((id: string, patch: Partial<PendingFile>) => {
    setPending((prev) => prev.map((f) => (f.id === id ? { ...f, ...patch } : f)));
  }, []);

  // ── Metadata extraction + auto-upload ────────────────────────

  const resolveCollectionName = useCallback((collection: string) => {
    if (collection === AUTO_TARGET) return "";
    if (collection.startsWith("shared:")) {
      const sc = sharedCollections.find((s) => s.id === collection.replace("shared:", ""));
      return sc?.path ?? sc?.name ?? "";
    }
    return collection;
  }, [sharedCollections]);

  const confirmUpload = useCallback(async (payload: UploadReadyPayload) => {
    updatePending(payload.id, { status: "submitting", filedIn: payload.collection });
    try {
      const uploadRes = await rateLimitedFetch("/api/user/confirm-upload", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          token: payload.token,
          description: payload.description,
          authors: payload.authors,
          version: payload.version,
          is_research_paper: payload.is_research_paper,
          ...payload.work,
          ...(payload.collection.startsWith("shared:")
            ? { collection_id: payload.collection.replace("shared:", "") }
            : { collection: payload.collection }),
        }),
      });
      if (!uploadRes.ok) {
        const err = await uploadRes.json().catch(() => ({ error: "unknown error" }));
        updatePending(payload.id, { status: "error", errorMsg: err.error ?? "Upload failed", canRetry: canRetryUpload(uploadRes.status, err) });
        onFileFailed?.(payload.id);
        return;
      }
      updatePending(payload.id, { status: "queued" });
      // The staged bytes already count against the limit, so the meter moves
      // now rather than when the paper finishes being indexed.
      emitStorageChanged();
      onDocumentsChange();
      onCollectionsChange();
    } catch {
      updatePending(payload.id, { status: "error", errorMsg: "Couldn't reach the server. Check your connection.", canRetry: true });
      onFileFailed?.(payload.id);
    }
  }, [updatePending, onDocumentsChange, onCollectionsChange, onFileFailed]);

  const extractMetadata = useCallback(async (id: string, file: File, collection: string): Promise<UploadReadyPayload | null> => {
    const form = new FormData();
    form.append("file", file);
    const auto = collection === AUTO_TARGET;
    if (auto) form.append("auto_collection", "1");
    try {
      const res = await rateLimitedFetch("/api/user/extract-metadata", {
        method: "POST",
        credentials: "include",
        body: form,
      });
      if (!res.ok) {
        const err = await res.json().catch(() => ({ error: "unknown error" }));
        updatePending(id, { status: "error", errorMsg: err.error ?? "Couldn't read this PDF", canRetry: canRetryUpload(res.status, err) });
        // Pull the placeholder out of the import tray: nothing was queued.
        onFileFailed?.(id);
        return null;
      }
      const data = await res.json();
      if (data.is_duplicate) {
        updatePending(id, {
          status: "duplicate",
          token: data.token,
          description: data.description ?? "",
          authors: data.authors ?? "",
          version: data.version ?? "",
          is_research_paper: data.is_research_paper ?? false,
          duplicate_of: data.duplicate_of ?? "",
        });
        // Pull the placeholder back out of the tray so the user is not
        // confused by a phantom "importing" row for a file that was never
        // actually queued.
        onFileFailed?.(id);
        return null;
      }
      // Auto: a pre-selected suggestion in one of the reader's own
      // collections is where the file goes. A shared one waits for an
      // explicit OK, because everyone it is shared with will see the PDF.
      // Anything weaker leaves the paper in the main library.
      const suggestion: AutoTarget | null = auto && data.auto_collection?.id ? data.auto_collection : null;
      let destination = collection;
      let holdForShared = false;
      if (auto) {
        destination = "";
        if (suggestion?.preselect) {
          if (suggestion.shared) holdForShared = true;
          else destination = suggestion.path;
        }
      }
      const readyPayload: UploadReadyPayload = {
        id,
        file,
        token: data.token,
        description: data.description ?? "",
        authors: data.authors ?? "",
        version: data.version ?? "",
        is_research_paper: data.is_research_paper ?? false,
        collection: destination,
        work: {
          item_type: data.item_type ?? "",
          publisher: data.publisher ?? "",
          number: data.number ?? "",
          pub_date: data.pub_date ?? "",
          genre: data.genre ?? "",
          isbn: data.isbn ?? "",
          extra: data.extra ?? {},
          work_inference: data.work_inference ?? "",
        },
      };
      const autoTarget = suggestion?.preselect ? suggestion : undefined;
      if (holdForShared) {
        updatePending(id, {
          status: "confirm-shared",
          token: readyPayload.token,
          description: readyPayload.description,
          authors: readyPayload.authors,
          version: readyPayload.version,
          is_research_paper: readyPayload.is_research_paper,
          autoTarget,
          heldPayload: readyPayload,
        });
        if (readyPayload.description) {
          onFileTitleResolved?.(id, {
            title: readyPayload.description,
            authors: readyPayload.authors,
            isResearchPaper: readyPayload.is_research_paper,
          });
        }
        return null;
      }
      updatePending(id, {
        status: "ready",
        token: readyPayload.token,
        description: readyPayload.description,
        authors: readyPayload.authors,
        version: readyPayload.version,
        is_research_paper: readyPayload.is_research_paper,
        autoTarget: autoTarget && !autoTarget.shared ? autoTarget : undefined,
      });
      // Replace the filename placeholder in the tray with the LLM-extracted
      // title/authors as soon as they are available.
      if (readyPayload.description) {
        onFileTitleResolved?.(id, {
          title: readyPayload.description,
          authors: readyPayload.authors,
          isResearchPaper: readyPayload.is_research_paper,
        });
      }
      return readyPayload;
    } catch {
      updatePending(id, { status: "error", errorMsg: "Couldn't reach the server. Check your connection.", canRetry: true });
      onFileFailed?.(id);
      return null;
    }
  }, [updatePending, onFileTitleResolved, onFileFailed]);

  const processEntries = useCallback((entries: PendingFile[]) => {
    // Drop the entries into the import tray immediately with a placeholder
    // title (filename without extension). extractMetadata swaps in the real
    // title once the LLM finishes; if upload fails the placeholder is pulled
    // back out via onFileFailed.
    for (const entry of entries) {
      onFileQueued?.({
        localId: entry.id,
        fileName: entry.file.name,
        title: placeholderTitleFor(entry.file),
        authors: "",
        collection: resolveCollectionName(entry.collection),
        isResearchPaper: false,
      });
    }
    void runWithConcurrency(entries, EXTRACT_METADATA_CONCURRENCY, async (entry) => {
      const ready = await extractMetadata(entry.id, entry.file, entry.collection);
      if (ready) await confirmUpload(ready);
    });
  }, [extractMetadata, confirmUpload, onFileQueued, resolveCollectionName]);

  // ── Add files ────────────────────────────────────────────────

  const addFiles = useCallback((files: FileList | File[], collection: string) => {
    const all = Array.from(files);
    const pdfs = all.filter(isPdf);
    const skipped = all.length - pdfs.length;
    if (pdfs.length === 0) {
      setRejectedMsg(
        all.length === 1
          ? "That file isn't a PDF. Only PDF files can be added here."
          : `None of those ${all.length} files are PDFs. Only PDF files can be added here.`,
      );
      return;
    }
    // Some PDFs made it through; warn about any non-PDFs dropped alongside.
    setRejectedMsg(skipped > 0 ? `Skipped ${plural(skipped, "file")} that ${skipped === 1 ? "isn't a PDF" : "aren't PDFs"}.` : null);
    const newEntries: PendingFile[] = pdfs.map((file) => ({
      id: crypto.randomUUID(),
      file,
      status: "extracting" as const,
      collection,
      description: "",
      authors: "",
      version: "",
      is_research_paper: false,
    }));
    setPending((prev) => [...newEntries, ...prev]);
    processEntries(newEntries);
  }, [processEntries]);

  /** The reader's answer to a shared-collection suggestion. */
  const resolveShared = useCallback((entry: PendingFile, intoShared: boolean) => {
    const held = entry.heldPayload;
    if (!held || !entry.autoTarget) return;
    const payload = { ...held, collection: intoShared ? `shared:${entry.autoTarget.id}` : "" };
    updatePending(entry.id, { heldPayload: undefined, autoTarget: intoShared ? entry.autoTarget : undefined, declinedShared: !intoShared });
    void confirmUpload(payload);
  }, [confirmUpload, updatePending]);

  const retryEntry = useCallback((entry: PendingFile) => {
    const fresh: PendingFile = { ...entry, status: "extracting", errorMsg: undefined, autoTarget: undefined, filedIn: undefined };
    updatePending(entry.id, { status: "extracting", errorMsg: undefined, autoTarget: undefined, filedIn: undefined });
    processEntries([fresh]);
  }, [processEntries, updatePending]);

  // Files dropped directly onto the library are handed in via initialFiles.
  // Queue them once on mount against the pre-selected collection, exactly as
  // an in-dialog drop would, so the drop-anywhere path and the dialog share
  // one ingestion flow (per-file results + import tray + duplicate detection).
  const initialFilesHandled = useRef(false);
  useEffect(() => {
    if (initialFilesHandled.current) return;
    if (initialFiles && initialFiles.length > 0) {
      initialFilesHandled.current = true;
      addFiles(initialFiles, selectedCollection);
    }
  }, [initialFiles, addFiles, selectedCollection]);

  // ── Zotero RDF import ────────────────────────────────────────
  // The dialog only handles the upload. Once the server returns a job id the
  // importing tray at the bottom of the screen owns progress, as it does for
  // any other import; the dialog says so and can be closed.

  const importZotero = useCallback(async (file: File, collection: string) => {
    const rdfOnly = file.name.toLowerCase().endsWith(".rdf");
    setZoteroState({ status: "uploading", fileName: file.name, progress: 0, rdfOnly });
    if (file.size > ZOTERO_MAX_BYTES) {
      setZoteroState({ status: "error", fileName: file.name, message: zoteroTooLargeMessage(file.size) });
      return;
    }
    const fields: Record<string, string> = {};
    if (collection.startsWith("shared:")) {
      fields.collection_id = collection.replace("shared:", "");
    } else if (collection) {
      fields.collection = collection;
    }
    fields.auto_fetch = zoteroAutoFetch ? "true" : "false";
    fields.keep_collections = zoteroKeepCollections ? "true" : "false";
    fields.import_notes = zoteroKeepCollections ? "true" : "false";
    fields.review = "false";
    try {
      // In pieces: one request cannot carry a large export past the edge proxy.
      const res = await uploadZoteroInChunks(file, fields, (progress) =>
        setZoteroState((prev) => (prev.status === "uploading" ? { ...prev, progress } : prev)));
      const data = res.data as { error?: string; job_id?: string };
      if (!res.ok) {
        const message = res.status === 413 && !data.error
          ? zoteroTooLargeMessage(file.size)
          : data.error ?? "The import couldn't start. Try again.";
        setZoteroState({ status: "error", fileName: file.name, message });
        return;
      }
      if (!data.job_id) {
        setZoteroState({ status: "error", fileName: file.name, message: "The server didn't start the import. Try again." });
        return;
      }
      setZoteroState({ status: "started", fileName: file.name, jobId: data.job_id, rdfOnly });
      // Refresh now so the import shows in the tray without waiting for a poll.
      onDocumentsChange();
    } catch {
      setZoteroState({ status: "error", fileName: file.name, message: "Couldn't reach the server. Check your connection." });
    }
  }, [onDocumentsChange, zoteroAutoFetch, zoteroKeepCollections]);

  // A reference list (.bib, .ris, CSL-JSON) goes to the reference importer,
  // with a zip of its PDFs when one was dropped alongside. It stops for review
  // only when an entry looks like a paper already in the library.
  const importRefs = useCallback(async (file: File, pdfs: File | undefined, collection: string) => {
    setZoteroState({ status: "uploading", fileName: file.name, progress: 0 });
    const form = new FormData();
    form.append("file", file);
    if (pdfs) form.append("pdfs", pdfs);
    if (collection.startsWith("shared:")) {
      form.append("collection_id", collection.replace("shared:", ""));
    } else if (collection) {
      form.append("collection", collection);
    }
    form.append("auto_fetch", zoteroAutoFetch ? "true" : "false");
    try {
      const res = await uploadWithProgress("/api/user/import-refs", form, (progress) =>
        setZoteroState((prev) => (prev.status === "uploading" ? { ...prev, progress } : prev)));
      const data = res.data as { error?: string; job_id?: string };
      if (!res.ok || !data.job_id) {
        setZoteroState({ status: "error", fileName: file.name, message: data.error ?? "The import couldn't start. Try again." });
        return;
      }
      setZoteroState({ status: "started", fileName: file.name, jobId: data.job_id, refs: true, withPdfs: !!pdfs });
      onDocumentsChange();
    } catch {
      setZoteroState({ status: "error", fileName: file.name, message: "Couldn't reach the server. Check your connection." });
    }
  }, [onDocumentsChange, zoteroAutoFetch]);

  const handleZoteroFiles = useCallback((files: FileList | File[]) => {
    const drop = classifyLibraryDrop(Array.from(files));
    if (drop.kind === "refs") void importRefs(drop.file, drop.pdfs, zoteroTarget);
    else if (drop.kind === "zotero") void importZotero(drop.file, zoteroTarget);
    else setZoteroState({ status: "error", message: "Choose a Zotero export (.rdf or .zip) or a reference file (.bib, .ris, CSL-JSON)." });
  }, [importZotero, importRefs, zoteroTarget]);

  // ── Drag-drop: the whole dialog is the target ────────────────

  const handleDragEnter = (e: React.DragEvent) => {
    if (!dragHasFiles(e)) return;
    e.preventDefault();
    dragDepth.current += 1;
    setIsDragOver(true);
  };
  const handleDragOver = (e: React.DragEvent) => {
    if (!dragHasFiles(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
  };
  const handleDragLeave = (e: React.DragEvent) => {
    if (!dragHasFiles(e)) return;
    e.preventDefault();
    dragDepth.current = Math.max(0, dragDepth.current - 1);
    if (dragDepth.current === 0) setIsDragOver(false);
  };
  const handleDrop = (e: React.DragEvent) => {
    if (!dragHasFiles(e)) return;
    e.preventDefault();
    dragDepth.current = 0;
    setIsDragOver(false);
    if (importMode === "zotero") handleZoteroFiles(e.dataTransfer.files);
    else addFiles(e.dataTransfer.files, selectedCollection);
  };

  const removeEntry = (id: string) => setPending((prev) => prev.filter((f) => f.id !== id));
  const clearFinished = () => setPending((prev) => prev.filter((f) => f.status !== "queued" && f.status !== "duplicate"));

  // Escape closes the dialog, unless something inside already handled it (the
  // collection picker closes itself first) or the Zotero help sheet is on top
  // and owns the key.
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented || showZoteroHelp) return;
      onClose?.();
    };
    window.addEventListener("keydown", handler);
    return () => window.removeEventListener("keydown", handler);
  }, [onClose, showZoteroHelp]);

  // ── Derived results ──────────────────────────────────────────

  const counts = {
    added: pending.filter((f) => f.status === "queued").length,
    dup: pending.filter((f) => f.status === "duplicate").length,
    failed: pending.filter((f) => f.status === "error").length,
    working: pending.filter((f) => f.status === "extracting" || f.status === "ready" || f.status === "submitting").length,
    waiting: pending.filter((f) => f.status === "confirm-shared").length,
  };
  const summaryParts = [
    counts.waiting > 0 && `${counts.waiting} need${counts.waiting === 1 ? "s" : ""} your OK`,
    counts.working > 0 && `${counts.working} in progress`,
    counts.added > 0 && `${counts.added} added`,
    counts.dup > 0 && `${counts.dup} already in library`,
    counts.failed > 0 && `${counts.failed} failed`,
  ].filter(Boolean) as string[];
  // Closing never cancels anything — files in flight keep processing — so a
  // "Done" button appears once anything is on its way.
  const somethingAdded = counts.added > 0 || counts.working > 0 || linkImported || zoteroState.status === "started";
  const canClear = counts.added + counts.dup > 0;

  // Where a library import files its papers, as the options stand: a Zotero
  // export can bring its own collections, a reference list has none.
  const keepsCollections = zoteroKeepCollections && !sharedTarget;
  const zoteroDestinationLine = (
    <p className="upload-v2__dest">
      {zoteroTarget
        ? <>Papers go to <strong>{targetText}</strong>{keepsCollections && ", with your Zotero collections recreated inside it"}.</>
        : keepsCollections
          ? "Papers keep the collections they have in Zotero. The rest go to your main library."
          : "Papers go to your main library, outside any collection."}
    </p>
  );
  const creditsNote = aiCredits && creditsBlockAnswers(aiCredits) ? creditsUploadNote(aiCredits) : null;
  const renews = renewalDay(aiCredits?.resets_at);

  /** Where a file went, for its row: a collection's path, or that Auto left
   *  it out of one. */
  const filedLabel = (entry: PendingFile): string | null => {
    if (entry.filedIn === undefined || entry.status === "error" || entry.status === "duplicate") return null;
    if (entry.filedIn) return prettyPath(resolveCollectionName(entry.filedIn) || entry.autoTarget?.path || "Shared collection");
    // A shared suggestion the reader turned down was a close match.
    return entry.collection === AUTO_TARGET && !entry.declinedShared ? "Main library, no close match" : "Main library";
  };

  return (
    <div
      className={`upload-page-v2${isDragOver ? " upload-page-v2--dragging" : ""}`}
      onDragEnter={handleDragEnter}
      onDragOver={handleDragOver}
      onDragLeave={handleDragLeave}
      onDrop={handleDrop}
    >
      {/* Whole-dialog drop target: dropping anywhere in the dialog adds the
          files, rather than only on the dashed box (a near miss would
          otherwise let the browser open the PDF). */}
      {isDragOver && (
        <div className="upload-v2__drop-overlay" aria-hidden="true">
          <IconUpload size={36} />
          <p className="upload-v2__drop-overlay-title">
            {importMode === "zotero" ? "Drop your library export" : "Drop to add"}
          </p>
          <p className="upload-v2__drop-overlay-hint">to {targetText}</p>
        </div>
      )}

      {/* ── Header ── */}
      <div className="upload-v2__header">
        <div className="upload-v2__header-text">
          <h2 id="upload-dialog-title">{importMode === "zotero" ? "Import a library" : "Add papers"}</h2>
        </div>
        {onClose && (
          <button type="button" className="upload-v2__close-btn" onClick={onClose} aria-label="Close" title="Close">
            <IconX />
          </button>
        )}
      </div>

      <div className="upload-v2__body">
        {importMode === "pdf" && creditsNote && (
          <p className="credits-blocked" role="status">
            <svg className="credits-blocked__icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor"
              strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M4 18a8 8 0 1 1 16 0" /><path d="M12 18l4-5" />
            </svg>
            <span>
              {creditsNote.lead} New papers are still saved and readable; {creditsNote.which} marked{" "}
              <strong>Not indexed yet</strong> and added to search, chat and summaries when credits renew{renews ? ` on ${renews}` : ""}.
            </span>
          </p>
        )}
        <UploadCollectionPicker
          collections={collections}
          documents={documents as { collection?: string | null }[]}
          sharedCollections={sharedCollections}
          value={destination}
          onChange={setSelectedCollection}
          allowAuto={allowAuto && importMode === "pdf"}
        />

        {importMode === "pdf" ? (
          <>
            <div
              className={`upload-v2__dropzone${pending.length > 0 ? " upload-v2__dropzone--slim" : ""}${isDragOver ? " upload-v2__dropzone--active" : ""}`}
              role="button"
              tabIndex={0}
              data-autofocus
              aria-label={`Choose PDFs to add to ${targetText}. You can also drop files anywhere in this dialog.`}
              onClick={() => fileInputRef.current?.click()}
              onKeyDown={(e) => {
                if (e.key === "Enter" || e.key === " ") {
                  e.preventDefault();
                  fileInputRef.current?.click();
                }
              }}
            >
              <input
                ref={fileInputRef}
                type="file"
                multiple
                accept=".pdf,application/pdf"
                hidden
                onChange={(e) => { if (e.target.files) addFiles(e.target.files, selectedCollection); e.target.value = ""; }}
              />
              <span className="upload-v2__dropzone-badge"><IconUpload /></span>
              <div className="upload-v2__dropzone-text">
                <p className="upload-v2__dropzone-label">
                  {/* There is nothing to drop on a touchscreen, and telling
                      someone to "drop" a file is how a phone build tells them
                      it was written for a mouse. */}
                  <span className="upload-v2__dropzone-label-pointer">{pending.length > 0 ? "Add more PDFs: drop or " : "Drop PDFs here or "}<span className="upload-v2__dropzone-link">browse</span></span>
                  <span className="upload-v2__dropzone-label-touch">Tap to choose PDFs</span>
                </p>
                {/* Where the PDFs go is the picker right above, so it is not
                    repeated here. */}
              </div>
            </div>

            {rejectedMsg && (
              <div className="upload-v2__reject-msg" role="alert">
                <IconAlert />
                <span>{rejectedMsg}</span>
                <button
                  type="button"
                  className="upload-v2__inline-dismiss"
                  onClick={() => setRejectedMsg(null)}
                  aria-label="Dismiss"
                  title="Dismiss"
                >
                  <IconX />
                </button>
              </div>
            )}

            {pending.length === 0 && <div className="upload-v2__or" aria-hidden="true"><span>or</span></div>}

            <ImportLinkField
              collection={resolveCollectionName(selectedCollection)}
              autoCollection={isAuto}
              initialValue={initialLink}
              onImported={() => { setLinkImported(true); onDocumentsChange(); emitStorageChanged(); }}
              onUploadPdf={() => fileInputRef.current?.click()}
            />

            {/* Per-file results: every file stays listed with its outcome, so
                "added", "already there" and "failed" are told apart instead of
                one optimistic banner covering all three. */}
            {pending.length > 0 && (
              <section className="upload-v2__results" aria-label="Files">
                <div className="upload-v2__results-head">
                  <p className="upload-v2__results-summary" role="status" aria-live="polite">
                    {summaryParts.join(" · ")}
                  </p>
                  {canClear && (
                    <button type="button" className="upload-v2__text-btn" onClick={clearFinished}>
                      Clear finished
                    </button>
                  )}
                </div>
                <ul className="upload-v2__file-rows">
                  {pending.map((entry) => {
                    const title = entry.description || placeholderTitleFor(entry.file);
                    const label = STATUS_LABEL[entry.status];
                    const filed = filedLabel(entry);
                    return (
                      <li key={entry.id} className={`upload-v2__frow upload-v2__frow--${entry.status}`}>
                        <span className="upload-v2__frow-icon"><StatusIcon status={entry.status} /></span>
                        <span className="upload-v2__frow-main">
                          <span className="upload-v2__frow-title" title={title}>{title}</span>
                          <span className="upload-v2__frow-meta">
                            {entry.description && <span className="upload-v2__frow-file" title={entry.file.name}>{entry.file.name}</span>}
                            <span>{formatFileSize(entry.file.size)}</span>
                            <span className="upload-v2__frow-status" title={label}>{label}</span>
                          </span>
                          {entry.status === "error" && entry.errorMsg && (
                            <span className="upload-v2__frow-error">{entry.errorMsg}</span>
                          )}
                          {filed && (
                            <span className="upload-v2__frow-dest">
                              {entry.collection === AUTO_TARGET && <span className="upload-v2__auto-tag">Auto</span>}
                              {entry.filedIn?.startsWith("shared:") && <IconShared />}
                              <span className="upload-v2__frow-dest-path" title={filed}>{filed}</span>
                            </span>
                          )}
                          {entry.status === "confirm-shared" && entry.autoTarget && (
                            <span className="upload-v2__shared-warn" role="alert">
                              <span>
                                Best fit: <strong>{prettyPath(entry.autoTarget.path)}</strong>
                                {entry.autoTarget.owner_name ? <>, shared by {entry.autoTarget.owner_name}</> : null}.
                                Everyone with access to that collection will be able to open this PDF.
                              </span>
                              <span className="upload-v2__shared-warn-actions">
                                <button type="button" className="upload-v2__frow-btn" onClick={() => resolveShared(entry, true)}>
                                  Add to shared collection
                                </button>
                                <button type="button" className="upload-v2__frow-btn" onClick={() => resolveShared(entry, false)}>
                                  Keep it private
                                </button>
                              </span>
                            </span>
                          )}
                        </span>
                        <span className="upload-v2__frow-actions">
                          {entry.status === "duplicate" && entry.duplicate_of && onViewDuplicate && (
                            <button type="button" className="upload-v2__frow-btn" onClick={() => onViewDuplicate(entry.duplicate_of!)}>
                              View
                            </button>
                          )}
                          {entry.status === "error" && entry.canRetry && (
                            <button type="button" className="upload-v2__frow-btn" onClick={() => retryEntry(entry)}>
                              Retry
                            </button>
                          )}
                          {(entry.status === "error" || entry.status === "duplicate" || entry.status === "queued") && (
                            <button
                              type="button"
                              className="upload-v2__inline-dismiss"
                              onClick={() => removeEntry(entry.id)}
                              aria-label={`Remove ${entry.file.name} from this list`}
                              title="Remove from list"
                            >
                              <IconX />
                            </button>
                          )}
                        </span>
                      </li>
                    );
                  })}
                </ul>
                {(counts.added > 0 || counts.working > 0) && (
                  <p className="upload-v2__results-note">
                    You can close this; papers keep importing.
                  </p>
                )}
              </section>
            )}
          </>
        ) : (
          <div className="upload-v2__zotero">
            <input
              ref={zoteroInputRef}
              type="file"
              accept=".zip,.rdf,.bib,.bibtex,.ris,.json"
              multiple
              hidden
              onChange={(e) => {
                if (e.target.files) handleZoteroFiles(e.target.files);
                e.target.value = "";
              }}
            />
            <div
              className={`upload-v2__dropzone upload-v2__dropzone--compact${isDragOver ? " upload-v2__dropzone--active" : ""}${zoteroState.status === "uploading" ? " upload-v2__dropzone--busy" : ""}`}
              role="button"
              tabIndex={0}
              data-autofocus
              aria-disabled={zoteroState.status === "uploading"}
              aria-label="Choose a Zotero export or a reference file"
              onClick={() => { if (zoteroState.status !== "uploading") zoteroInputRef.current?.click(); }}
              onKeyDown={(e) => {
                if ((e.key === "Enter" || e.key === " ") && zoteroState.status !== "uploading") {
                  e.preventDefault();
                  zoteroInputRef.current?.click();
                }
              }}
            >
              <span className="upload-v2__dropzone-badge"><IconZotero size={28} /></span>
              <p className="upload-v2__dropzone-label">
                <span className="upload-v2__dropzone-label-pointer">Drop a Zotero export or reference file, or <span className="upload-v2__dropzone-link">browse</span></span>
                <span className="upload-v2__dropzone-label-touch">Tap to choose a Zotero export or reference file</span>
              </p>
              <p className="upload-v2__dropzone-hint">Zotero .rdf or .zip · .bib, .ris or CSL-JSON (add a .zip of PDFs alongside)</p>
            </div>
            {zoteroDestinationLine}
            <div className="upload-v2__zotero-options" role="group" aria-label="Import options">
              <label className="upload-v2__zotero-option">
                <input
                  type="checkbox"
                  checked={zoteroAutoFetch}
                  disabled={zoteroState.status === "uploading"}
                  onChange={(e) => setZoteroAutoFetch(e.target.checked)}
                />
                <span>
                  Fetch open-access PDFs
                  <span className="upload-v2__zotero-option-hint">For items without one, from arXiv, bioRxiv or medRxiv when a copy exists</span>
                </span>
              </label>
              <label className="upload-v2__zotero-option">
                <input
                  type="checkbox"
                  checked={zoteroKeepCollections && !sharedTarget}
                  disabled={zoteroState.status === "uploading" || sharedTarget}
                  onChange={(e) => setZoteroKeepCollections(e.target.checked)}
                />
                <span>
                  Recreate Zotero collections and notes
                  <span className="upload-v2__zotero-option-hint">
                    {sharedTarget
                      ? "Not available when importing into a shared collection"
                      : "Tags and citation keys always come along"}
                  </span>
                </span>
              </label>
            </div>
            <p className="upload-v2__zotero-hint">
              <button type="button" className="upload-v2__inline-link" onClick={() => setShowZoteroHelp(true)}>
                How to export from Zotero
              </button>
            </p>
            {zoteroState.status === "uploading" && (
              <div className="upload-v2__zotero-status" role="status" aria-live="polite">
                <IconSpinner />
                <span>
                  Uploading {zoteroState.fileName}
                  {(zoteroState.progress ?? 0) > 0 && ` · ${Math.round((zoteroState.progress ?? 0) * 100)}%`}
                  {(zoteroState.progress ?? 0) >= 0.999 ? ". Starting the import…" : ". Large exports can take a while."}
                </span>
              </div>
            )}
            {zoteroState.status === "started" && (
              <div className="upload-v2__zotero-status upload-v2__zotero-status--done" role="status" aria-live="polite">
                <IconCheck />
                <span>
                  Import started. Track it in the import tray.
                  {zoteroState.rdfOnly && " This .rdf has no files with it, so items come in as references (with any open-access PDFs found)."}
                  {zoteroState.refs && !zoteroState.withPdfs && " Without a .zip of PDFs, entries come in as references (with any open-access PDFs found)."}
                </span>
              </div>
            )}
            {zoteroState.status === "error" && (
              <div className="upload-v2__zotero-status upload-v2__zotero-status--error" role="alert">
                <IconAlert /> <span>{zoteroState.message}</span>
              </div>
            )}
          </div>
        )}
      </div>

      {/* ── Footer: secondary sources on the left, the way out on the right ── */}
      <div className="upload-v2__footer">
        <div className="upload-v2__footer-links">
          {importMode === "pdf" ? (
            <button type="button" className="upload-v2__footer-link" onClick={() => { setImportMode("zotero"); setRejectedMsg(null); }}>
              <IconZotero /> Import from Zotero or BibTeX
            </button>
          ) : (
            <button type="button" className="upload-v2__footer-link" onClick={() => setImportMode("pdf")}>
              <IconBack /> Add PDFs instead
            </button>
          )}
          {!extensionDetected && (
            <Link
              className="upload-v2__footer-link upload-v2__ext"
              to="/extension"
              state={overlayLinkState(location)}
              replace={isOverlayPath(location.pathname)}
              onClick={() => onClose?.()}
              title="Add PDFs from any page you're reading"
            >
              <IconPuzzle /> Get the browser extension
            </Link>
          )}
        </div>
        {/* "Done" once something is on its way. Before that the dialog's own
            × is the way out. */}
        {onClose && somethingAdded && (
          <button
            type="button"
            className="upload-v2__done-btn upload-v2__done-btn--primary"
            onClick={onClose}
          >
            Done
          </button>
        )}
      </div>

      {showZoteroHelp && <ZoteroHelpModal onClose={() => setShowZoteroHelp(false)} />}
    </div>
  );
}
