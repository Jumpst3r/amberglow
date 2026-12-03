import { isSingleUser } from "../lib/currentUser";
import { Suspense, lazy, useEffect, useState, useRef, useMemo, useCallback, startTransition } from "react";
import BrandMark from "./BrandMark";
import { useBackDismiss } from "../hooks/useBackDismiss";
import { useIsPhone } from "../hooks/useMediaQuery";
import { useResizablePane } from "../hooks/useResizablePane";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import { rehypeKatexLazy, useKatexReady } from "../lib/lazyKatex";

import LazyPaneFallback from "./LazyPaneFallback";

// pdf.js is fetched when the first citation is opened, not with the answer
// (SourcePane loads it lazily). usePreloadCitedPdfs warms it in the background
// once sources arrive.
const PublicPdfViewer = lazy(() => import("./PublicPdfViewer"));
import FeedbackForm from "./FeedbackForm";
import NerdStats from "./conversation/NerdStats";
import { LivePipelineStatus } from "./OnboardingOverlay";
import { useStreamingConversation } from "../hooks/useStreamingConversation";
import { renderCitedAnswer, renderMarkdownAnswer } from "./conversation/AnswerRenderer";
import ReferenceList from "./conversation/ReferenceList";
import CopyAnswerButton from "./conversation/CopyAnswerButton";
import { PublicShareBar, PublicShareCta, PublicShareUnavailable } from "./conversation/PublicShareChrome";
import CitationHoverCard from "./conversation/CitationHoverCard";
import SharePopover from "./conversation/SharePopover";
import ReadingControls from "./conversation/ReadingControls";
import SourcePane from "./conversation/SourcePane";
import ErrorModal from "./conversation/ErrorModal";
import { CompletedFollowUp, ActiveFollowUp } from "./conversation/FollowUpSection";
import { ConversationSkeleton, FollowUpBar } from "./conversation/ConversationHelpers";
import { useAnswerParsing } from "../hooks/useAnswerParsing";
import { usePreloadCitedPdfs } from "../hooks/usePreloadCitedPdfs";
import { polishQuery } from "../utils/polishQuery";
import {
  createConversationShareLink,
  getConversationShareStatus,
  revokeConversationShareLink,
  setConversationShareLinkPermanent,
  ShareRestrictedError,
  type ConversationShareLink,
  type RestrictedSource,
} from "../lib/conversationSharing";
import { getConversation } from "../lib/conversationCache";
import { displayTitle, formatPages, passagePreview } from "../lib/sourceDisplay";
import {
  addPendingChat,
  detachPendingChat,
  findPendingChat,
  removePendingChat,
  setPendingChatId,
} from "../lib/pendingChats";

import {
  preprocessMath,
  sharedReferenceItems,
  stripCiteMarkers,
  parseCitedAnswer,
  parseMarkdownAnswer,
  parseCitationsFromMarkdown,
  buildMarkdownExport,
  downloadMarkdown,
} from "../utils/citationHelpers";

import type {
  PendingQuery,
  Source,
  MarkdownAnswer,
  ConversationData,
  ActivePdf,
  CitationItem,
} from "../types/conversation";

/** Narrowest the source rail can be dragged: a page any narrower is unreadable. */
const SOURCE_PANE_MIN_W = 360;
/** Room the answer always keeps beside the rail. */
const ANSWER_MIN_W = 520;

// ── Main component ──────────────────────────────────────────
export default function ConversationPage({ onNewConversation, shareToken, signedIn = true }: { onNewConversation?: () => void; shareToken?: string; signedIn?: boolean }) {
  // Re-render with KaTeX once an answer with math has loaded it (lib/lazyKatex).
  useKatexReady();
  const { id } = useParams<{ id: string }>();
  const location = useLocation();
  const navigate = useNavigate();
  const rawState = location.state as (ConversationData | PendingQuery | null);

  const isPending = rawState !== null && "kind" in rawState && rawState.kind === "pending";
  const fullStateData = (!isPending ? rawState : null) as ConversationData | null;

  const pendingQuery = isPending ? (rawState as PendingQuery).query : null;
  const pendingCollections = isPending ? (rawState as PendingQuery).collections : undefined;
  const pendingPreviousQuery = isPending ? (rawState as PendingQuery).previousQuery : undefined;
  const pendingPreviousTLDR = isPending ? (rawState as PendingQuery).previousTLDR : undefined;
  const pendingDocId = isPending ? (rawState as PendingQuery).docId : undefined;
  const pendingDocTitle = isPending ? (rawState as PendingQuery).docTitle : undefined;
  const pendingCollectionId = isPending ? (rawState as PendingQuery).collectionId : undefined;
  const pendingSelfCritique = isPending ? (rawState as PendingQuery).selfCritique : undefined;
  const pendingDocIds = isPending ? (rawState as PendingQuery).docIds : undefined;
  const pendingScopeLabel = isPending ? (rawState as PendingQuery).scopeLabel : undefined;

  const [data, setData] = useState<ConversationData | null>(fullStateData);
  const [loading, setLoading] = useState(!fullStateData && !isPending);
  const [fetchError, setFetchError] = useState(false);
  // A public link refused because a cited paper's licence does not allow it:
  // the server's explanation, shown in place of "not found".
  const [shareRefusal, setShareRefusal] = useState<string | null>(null);
  const [activePdf, setActivePdf] = useState<ActivePdf | null>(null);
  // On a phone the source covers the answer, so back returns to the answer.
  const isPhoneViewport = useIsPhone();
  const closeActivePdf = useCallback(() => setActivePdf(null), []);
  useBackDismiss(isPhoneViewport && activePdf ? 1 : 0, closeActivePdf);
  const [shareLink, setShareLink] = useState<ConversationShareLink | null>(null);
  const [shareBusy, setShareBusy] = useState(false);
  const [shareRevoked, setShareRevoked] = useState(false);
  const [shareOpen, setShareOpen] = useState(false);
  const contentRef = useRef<HTMLDivElement | null>(null);
  // The source rail's width, once the reader has dragged its edge. The answer
  // keeps room for a comfortable measure; the rail never gets too narrow to
  // read a page in.
  const sourcePane = useResizablePane({ storageKey: "conv-source-w", min: SOURCE_PANE_MIN_W, keep: ANSWER_MIN_W });
  const [shareError, setShareError] = useState<string | null>(null);
  // Cited papers whose licence keeps this conversation off a public link.
  const [shareRestricted, setShareRestricted] = useState<RestrictedSource[] | null>(null);
  const [warningDismissed, setWarningDismissed] = useState(false);
  // Stop leaves the question on the page with a way forward, rather than
  // backing out of it.
  const [stopped, setStopped] = useState(false);
  const [editing, setEditing] = useState(false);
  const [followUpQuery, setFollowUpQuery] = useState<string | null>(null);
  const [completedFollowUps, setCompletedFollowUps] = useState<ConversationData[]>([]);
  const [conversationDocId] = useState(() => pendingDocId);
  const [conversationDocTitle] = useState(() => pendingDocTitle);
  // The scope the question was asked against. Follow-ups stay inside it: a
  // chat about three papers should not wander off into the whole library on
  // its second question.
  const [conversationCollections] = useState(() => pendingCollections);
  const [conversationDocIds] = useState(() => pendingDocIds);
  const [conversationScopeLabel] = useState(() => pendingScopeLabel);
  // Self-critique is a conversation-level setting: follow-ups inherit it.
  // Tracked in state (not just read from location) because the paper-chat
  // landing re-navigates within the same mounted component.
  const [conversationSelfCritique, setConversationSelfCritique] = useState(() => pendingSelfCritique ?? false);
  useEffect(() => {
    if (pendingSelfCritique !== undefined) setConversationSelfCritique(pendingSelfCritique);
  }, [pendingSelfCritique]);
  const [refsHintVisible, setRefsHintVisible] = useState(
    () => localStorage.getItem("refs-hint-seen") !== "1",
  );

  const readOnly = !!shareToken;

  const onNewConversationRef = useRef(onNewConversation);
  useEffect(() => { onNewConversationRef.current = onNewConversation; }, [onNewConversation]);

  // ── Primary stream ────────────────────────────────────────
  const stream = useStreamingConversation(
    pendingQuery,
    pendingCollections,
    undefined,
    pendingPreviousQuery,
    pendingPreviousTLDR,
    undefined,
    pendingDocId ?? conversationDocId,
    pendingCollectionId,
    pendingSelfCritique ?? conversationSelfCritique,
    pendingDocIds,
  );

  const hasAnswerContent = stream.tldr !== null || stream.markdownChunks.length > 0;
  const streamingAnswer = isPending && hasAnswerContent && !stream.finalData;
  const showOverlay = isPending && !hasAnswerContent && !stream.finalData && !stream.error && !stopped;

  // ── Follow-up stream ──────────────────────────────────────
  const lastFollowUp = completedFollowUps[completedFollowUps.length - 1];
  const fuPrevQuery = lastFollowUp?.query ?? data?.query ?? pendingQuery ?? "";
  const fuPrevTldr = (() => {
    if (lastFollowUp?.structured_answer) {
      const parsed = parseCitedAnswer(lastFollowUp.structured_answer) ?? parseMarkdownAnswer(lastFollowUp.structured_answer);
      if (parsed) return parsed.tldr;
    }
    if (data?.structured_answer) {
      const parsed = parseCitedAnswer(data.structured_answer) ?? parseMarkdownAnswer(data.structured_answer);
      if (parsed) return parsed.tldr;
    }
    return stream.tldr ?? "";
  })();

  const followUpStream = useStreamingConversation(
    followUpQuery,
    conversationCollections,
    undefined,
    fuPrevQuery || undefined,
    fuPrevTldr || undefined,
    id,
    conversationDocId,
    pendingCollectionId,
    conversationSelfCritique,
    conversationDocIds,
  );

  const fuHasContent = followUpStream.tldr !== null || followUpStream.markdownChunks.length > 0;
  const fuStreaming = followUpQuery !== null && fuHasContent && !followUpStream.finalData;
  const fuShowOverlay = followUpQuery !== null && !fuHasContent && !followUpStream.finalData && !followUpStream.error;
  const fuActive = followUpQuery !== null;
  // A failed follow-up must not lock the composer.
  const fuBusy = fuActive && !followUpStream.error;

  // Follow-up answer format detection
  const fuMdAnswer: MarkdownAnswer | null = fuStreaming && followUpStream.markdownChunks.length > 0
    ? { tldr: followUpStream.tldr ?? "", markdown: followUpStream.markdownChunks }
    : null;
  const fuSources = useMemo<Source[]>(() => (followUpStream.sources as Source[] | null) ?? [], [followUpStream.sources]);
  const fuMarkdownText = fuMdAnswer?.markdown ?? "";
  const fuTldrText = fuMdAnswer?.tldr ?? followUpStream.tldr ?? "";
  const { displayNumberMap: fuDisplayNumberMap, citedItems: fuCitedItems } = useMemo(() => {
    if (followUpStream.markdownChunks.length > 0) return parseCitationsFromMarkdown(followUpStream.markdownChunks);
    return { displayNumberMap: new Map<string, number>(), citedItems: [] as CitationItem[] };
  }, [followUpStream.markdownChunks]);

  const fuHandleCiteClick = (zeroBasedIndex: number, verbatimQuote?: string) => {
    const source = fuSources[zeroBasedIndex];
    if (source) setActivePdf({ docId: source.doc_id, page: source.page, highlightText: verbatimQuote ?? "" });
  };

  const [cameFromStream, setCameFromStream] = useState(false);

  // Re-show the warning banner for each new follow-up, even if a prior one was dismissed.
  useEffect(() => { setWarningDismissed(false); }, [followUpQuery]);

  // ── Finalization effects ──────────────────────────────────
  const navigatedRef = useRef(false);
  const streamKeyRef = useRef(location.key);
  useEffect(() => {
    if (!stream.finalData || navigatedRef.current) return;
    navigatedRef.current = true;
    const d = stream.finalData;
    startTransition(() => {
      setCameFromStream(true);
      setData(d as unknown as ConversationData);
    });
    onNewConversationRef.current?.();
    // streamKey tells the route this is the same page settling on its saved
    // URL, so it is not remounted (see conversationRouteKey).
    navigate(`/conversation/${d.id}`, { replace: true, state: { ...d, streamKey: streamKeyRef.current } });
  }, [stream.finalData, navigate]);

  const fuNavigatedRef = useRef(false);
  useEffect(() => { fuNavigatedRef.current = false; }, [followUpQuery]);
  useEffect(() => {
    if (!followUpStream.finalData || fuNavigatedRef.current) return;
    fuNavigatedRef.current = true;
    const d = followUpStream.finalData;
    startTransition(() => {
      setCompletedFollowUps((prev) => [...prev, d as unknown as ConversationData]);
      setFollowUpQuery(null);
    });
    onNewConversationRef.current?.();
  }, [followUpStream.finalData]);

  // ── In-progress tracking ───────────────────────────────────
  // The sidebar lists a question from the moment it is sent. If the reader
  // leaves before the answer lands, the server still finishes and saves it;
  // the entry stays (detached) until the saved chat appears in the list.
  const pendingKeyRef = useRef<string | null>(null);
  const streamQuery = pendingQuery;
  const streamFinished = !!stream.finalData || !!stream.error;
  useEffect(() => {
    if (!streamQuery || streamFinished) return;
    if (!pendingKeyRef.current) pendingKeyRef.current = addPendingChat(streamQuery);
    // startedAt changes on each attempt, so Ask again / Retry list it again.
  }, [streamQuery, streamFinished, stream.startedAt]);
  useEffect(() => {
    if (pendingKeyRef.current && stream.conversationId) {
      setPendingChatId(pendingKeyRef.current, stream.conversationId);
    }
  }, [stream.conversationId]);
  useEffect(() => {
    if (!streamFinished || !pendingKeyRef.current) return;
    removePendingChat(pendingKeyRef.current);
    pendingKeyRef.current = null;
  }, [streamFinished]);
  useEffect(() => () => {
    const key = pendingKeyRef.current;
    if (key) detachPendingChat(key);
  }, []);

  // Fetch existing conversation by id. An answer still being written (the
  // reader left its page mid-stream and came back from the sidebar) is not
  // saved yet: wait for it instead of reporting it missing.
  const [stillWriting, setStillWriting] = useState(false);
  const [fetchAttempt, setFetchAttempt] = useState(0);
  useEffect(() => {
    if (fullStateData || isPending || (!id && !shareToken)) return;
    let cancelled = false;
    let retryTimer = 0;
    startTransition(() => setLoading(true));
    const request: Promise<ConversationData | null> = shareToken
      ? fetch(`/api/share/conversation/${encodeURIComponent(shareToken)}`)
        .then(async (res) => {
          if (res.ok) return res.json();
          const body = await res.json().catch(() => ({}));
          if (body.code === "license_restricted" && typeof body.error === "string" && !cancelled) {
            setShareRefusal(body.error);
          }
          return null;
        })
        .catch(() => null)
      : getConversation(id!);
    request.then((d) => {
      if (cancelled) return;
      if (d) {
        setData(d);
        setStillWriting(false);
        setLoading(false);
        return;
      }
      if (!shareToken && id && findPendingChat(id)) {
        setStillWriting(true);
        retryTimer = window.setTimeout(() => setFetchAttempt((n) => n + 1), 3000);
        return;
      }
      setStillWriting(false);
      setFetchError(true);
      setLoading(false);
    });
    return () => { cancelled = true; window.clearTimeout(retryTimer); };
  }, [id, fullStateData, isPending, shareToken, fetchAttempt]);

  // ── Tab title ─────────────────────────────────────────────
  // A reader who switches tabs while waiting can see from the tab when the
  // answer is ready. A system notification is shown only if the reader has
  // already allowed them; this page never asks.
  const answering = (isPending && !streamFinished && !stopped) || (followUpQuery !== null && !followUpStream.finalData && !followUpStream.error);
  const wasAnsweringRef = useRef(false);
  useEffect(() => {
    const base = "Conversation · Amberglow";
    if (answering) {
      wasAnsweringRef.current = true;
      document.title = "Answering… · Amberglow";
      return;
    }
    if (!wasAnsweringRef.current) return;
    wasAnsweringRef.current = false;
    if (!document.hidden) {
      document.title = base;
      return;
    }
    document.title = "Answer ready · Amberglow";
    if (typeof Notification !== "undefined" && Notification.permission === "granted") {
      try {
        new Notification("Your answer is ready", { body: polishQuery(data?.query ?? pendingQuery ?? ""), tag: "techno-rag-answer" });
      } catch { /* unsupported in this context */ }
    }
    const onVisible = () => { if (!document.hidden) document.title = base; };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, [answering, data?.query, pendingQuery]);

  // A shared answer's tab says what was asked, not just the site's name.
  useEffect(() => {
    if (!readOnly || !data?.query) return;
    const prev = document.title;
    document.title = `${polishQuery(data.query)} · Amberglow`;
    return () => { document.title = prev; };
  }, [readOnly, data?.query]);

  // ── Answer format / parsing ───────────────────────────────
  const {
    answerFormat, citedAnswerParsed, mdAnswer,
    activeSources, markdownText, tldrText,
    displayNumberMap, citedItems, usedCitations,
  } = useAnswerParsing(data, stream);

  const displayQuery = polishQuery(data?.query ?? pendingQuery ?? "");

  // Preload cited PDFs in the background (main answer + streaming follow-up)
  // so citation clicks open the viewer instantly.
  usePreloadCitedPdfs(readOnly ? [] : citedItems, readOnly ? [] : activeSources);
  usePreloadCitedPdfs(readOnly ? [] : fuCitedItems, readOnly ? [] : fuSources);
  // Prefer the active follow-up's warning when one is streaming, else the main stream's.
  const activeWarning = (fuActive ? followUpStream.warning : null) ?? stream.warning;
  const hasError = !!data?.error || !!stream.error;
  const errorCode = data?.error ?? stream.error?.error;
  const errorMessage = data?.message ?? stream.error?.message;
  const hasCitations = !hasError && usedCitations.size > 0;
  const shareSourceItems = useMemo<CitationItem[]>(
    () => readOnly ? sharedReferenceItems(citedItems, activeSources) : citedItems,
    [activeSources, citedItems, readOnly],
  );
  const sharedPaperCount = useMemo(
    () => new Set(activeSources.map((s) => s.doc_id)).size,
    [activeSources],
  );
  const hasPublicSources = readOnly && !hasError && activeSources.length > 0;
  const hasReferences = hasCitations || hasPublicSources;
  const hasAnswer = answerFormat !== null || !!data?.answer;
  const isFinalized = !!data;
  // The source rail is part of the conversation workspace rather than
  // something that appears when a citation is clicked. It renders from the
  // start, holding a placeholder that says what will land in it: the answer
  // keeps one measure from the first token to the last, clicking a reference
  // fills the rail in place instead of halving the column mid-sentence, and a
  // conversation that picks up its first citation on a follow-up does not
  // re-flow the paragraph being read. An error has no sources to open, so it
  // keeps the single column.
  const showTwoColumn = !hasError && (isPending || hasAnswer || hasReferences || fuActive);

  // While an answer is written, the rail lists the papers retrieval found
  // (the stream's "sources" event) instead of an empty placeholder.
  const railPapers = useMemo(() => {
    const src = (stream.sources as Source[] | null) ?? [];
    // In rank order: the first passage seen for a paper is its best one, so
    // its page is where "Open" lands and its text is the preview.
    const byDoc = new Map<string, Source & { passages: number; pages: number[] }>();
    for (const s of src) {
      const hit = byDoc.get(s.doc_id);
      if (hit) {
        hit.passages += 1;
        if (!hit.pages.includes(s.page)) hit.pages.push(s.page);
      } else byDoc.set(s.doc_id, { ...s, passages: 1, pages: [s.page] });
    }
    return [...byDoc.values()];
  }, [stream.sources]);

  // The rail lists the papers while the answer is written (desktop); the
  // loading panel then leaves its own copy of the list out.
  const railListsPapers = showTwoColumn && !activePdf && railPapers.length > 0 && !isFinalized && !stopped;
  const railPassageCount = railPapers.reduce((n, p) => n + p.passages, 0);
  const railMaxPassages = railPapers.reduce((n, p) => Math.max(n, p.passages), 1);

  // The open paper's identity, from whichever answer cited it.
  const activeSourceInfo = useMemo<Source | undefined>(() => {
    if (!activePdf) return undefined;
    const pools: Source[][] = [activeSources, fuSources, ...completedFollowUps.map((f) => f.sources ?? [])];
    for (const pool of pools) {
      const hit = pool.find((src) => src.doc_id === activePdf.docId);
      if (hit) return hit;
    }
    return undefined;
  }, [activePdf, activeSources, fuSources, completedFollowUps]);

  // ── Callbacks ─────────────────────────────────────────────
  const stopStream = stream.cancel;
  const handleStopGenerating = useCallback(() => {
    stopStream();
    if (pendingKeyRef.current) {
      removePendingChat(pendingKeyRef.current);
      pendingKeyRef.current = null;
    }
    setStopped(true);
  }, [stopStream]);
  const retryStream = stream.retry;
  const handleAskAgain = useCallback(() => {
    setStopped(false);
    setEditing(false);
    retryStream();
  }, [retryStream]);
  const handleSubmitEdit = useCallback((q: string) => {
    setStopped(false);
    setEditing(false);
    const prev = rawState as PendingQuery;
    navigate("/conversation/pending", { replace: true, state: { ...prev, kind: "pending" as const, query: q } });
  }, [navigate, rawState]);
  const dismissError = useCallback(() => { navigate(-1); }, [navigate]);
  // A stream that failed (as opposed to an answer the server refused) can
  // simply be tried again.
  const canRetry = !!stream.error && isPending && !data;

  const handleExportMarkdown = () => {
    if (!data) return;
    const md = buildMarkdownExport(data, answerFormat, mdAnswer, citedItems, completedFollowUps, citedAnswerParsed);
    downloadMarkdown(md, `conversation-${data.id}.md`);
  };

  const exportText = () => (data
    ? buildMarkdownExport(data, answerFormat, mdAnswer, citedItems, completedFollowUps, citedAnswerParsed)
    : "");

  const handleShare = async () => {
    if (!data || readOnly) return;
    if (shareOpen) { setShareOpen(false); return; }
    setShareOpen(true);
    setShareError(null);
    setShareRevoked(false);
    setShareRestricted(null);
    try {
      // Show a link made earlier rather than minting another: that is how a
      // permanent link stays reachable, and revocable, later. The status is
      // asked for again on every open: a cited paper's licence may have been
      // looked up since.
      const status = await getConversationShareStatus(data.id).catch(() => null);
      if (status && !status.shareable) {
        setShareRestricted(status.restricted);
        setShareLink(status.links[0] ?? null);
        return;
      }
      if (shareLink) return;
      const link = status?.links[0] ?? await createConversationShareLink(data.id);
      if (!link?.url) throw new Error("Could not create share link.");
      setShareLink(link);
      await navigator.clipboard?.writeText(link.url).catch(() => {});
    } catch (err) {
      if (err instanceof ShareRestrictedError) {
        setShareRestricted(err.restricted);
        return;
      }
      setShareError(err instanceof Error ? err.message : "Could not create share link.");
    }
  };

  const handleSharePermanent = async (permanent: boolean) => {
    if (!shareLink) return;
    setShareBusy(true);
    setShareError(null);
    try {
      setShareLink(await setConversationShareLinkPermanent(shareLink.id, permanent));
    } catch (err) {
      setShareError(err instanceof Error ? err.message : "Could not update the link.");
    } finally {
      setShareBusy(false);
    }
  };

  const handleShareRevoke = async () => {
    if (!shareLink) return;
    setShareBusy(true);
    setShareError(null);
    try {
      await revokeConversationShareLink(shareLink.id);
      setShareLink(null);
      setShareRevoked(true);
    } catch (err) {
      setShareError(err instanceof Error ? err.message : "Could not revoke the link.");
    } finally {
      setShareBusy(false);
    }
  };

  const handleCiteClick = (zeroBasedIndex: number, verbatimQuote?: string) => {
    const sources = data?.sources ?? activeSources;
    if (!sources) return;
    const source = sources[zeroBasedIndex];
    if (source) setActivePdf({ docId: source.doc_id, page: source.page, highlightText: verbatimQuote ?? "" });
  };

  const handleOpenPdf = (docId: string, page: number, highlightText: string) => {
    setActivePdf({ docId, page, highlightText });
  };

  // ── Early returns ─────────────────────────────────────────
  if (loading) return <ConversationSkeleton stillWriting={stillWriting} />;

  if (fetchError || (!data && !streamingAnswer && !showOverlay && !stream.error && !stopped)) {
    if (readOnly) return <PublicShareUnavailable message={shareRefusal} signedIn={signedIn} />;
    return (
      <div className="conversation-page">
        <div className="conversation-error">
          <p>{shareRefusal ?? "Conversation not found."}</p>
          <div className="conversation-error__actions">
            <button className="conversation-error__btn" onClick={() => navigate("/search")}>Start a new search</button>
            <button className="conversation-error__btn conversation-error__btn--secondary" onClick={() => navigate("/library")}>Go to library</button>
          </div>
        </div>
      </div>
    );
  }

  // ── Main render ───────────────────────────────────────────
  // Back goes where the reader came from (search, a chat, the library) when
  // there is in-app history to return to; a cold open falls back to the library.
  const answerInProgress = !isFinalized && !stopped && !hasError && (showOverlay || streamingAnswer);
  const canGoBack = typeof window !== "undefined" && ((window.history.state as { idx?: number } | null)?.idx ?? 0) > 0;

  return (
    <div
      ref={sourcePane.containerRef}
      className={`conversation-page${cameFromStream ? "" : " page-enter"}${showTwoColumn ? " conversation-page--with-viewer" : ""}${showTwoColumn && sourcePane.width !== null ? " conversation-page--sized" : ""}${readOnly ? " conversation-page--read-only" : ""}`}
      style={sourcePane.width !== null ? { ["--source-pane-w" as string]: `${sourcePane.width}px` } : undefined}
    >
      <div className="conversation-content" ref={contentRef}>
        {readOnly && <PublicShareBar signedIn={signedIn} createdAt={data?.created_at} />}
        {!readOnly && (<div className="conversation-topbar">
        {canGoBack ? (
          <button
            type="button"
            className="conversation-back"
            onClick={() => navigate(-1)}
            title={answerInProgress ? "Back to the previous page. This answer keeps going and is saved to your chats." : "Back to the previous page"}
          >
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <polyline points="15 18 9 12 15 6" />
            </svg>
            Back
          </button>
        ) : (
          <Link to="/library" className="conversation-back">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <polyline points="15 18 9 12 15 6" />
            </svg>
            Library
          </Link>
        )}
          <Link to="/search" className="conversation-new" title="Start a new chat">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <line x1="12" y1="5" x2="12" y2="19" />
              <line x1="5" y1="12" x2="19" y2="12" />
            </svg>
            New chat
          </Link>
        </div>)}

        {conversationDocId && (
          <div className="conversation-meta" role="status" aria-live="polite">
            <span className="conversation-meta__paper">
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
                <polyline points="14 2 14 8 20 8" />
              </svg>
              <span>{conversationDocTitle || "Paper"}</span>
            </span>
          </div>
        )}

        {!conversationDocId && conversationScopeLabel && (
          <div className="conversation-meta">
            <span className="conversation-meta__scope" title={`Answered from ${conversationScopeLabel}`}>
              {/* A scope is a collection of papers, not one file. */}
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
              </svg>
              <span>{conversationScopeLabel}</span>
            </span>
          </div>
        )}

        <div className="conversation-query">
          {/* The heading is plainly the question; the label is for screen readers. */}
          <span className="sr-only">Question: </span>
          <h1>{displayQuery}</h1>
        </div>

        {activeWarning && !warningDismissed && (
          <div className="pipeline-warning" role="status">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
              <line x1="12" y1="9" x2="12" y2="13" />
              <line x1="12" y1="17" x2="12.01" y2="17" />
            </svg>
            <span>{activeWarning}</span>
            <button type="button" className="pipeline-warning__dismiss" onClick={() => setWarningDismissed(true)} aria-label="Dismiss warning">
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" /></svg>
            </button>
          </div>
        )}

        {hasError ? (
          <ErrorModal
            errorCode={errorCode}
            errorMessage={errorMessage}
            onDismiss={dismissError}
            onRetry={canRetry ? handleAskAgain : undefined}
          />
        ) : (
          <div className="conversation-answer">
            <div className="conversation-answer__head">
              <span className="conversation-label">Answer</span>
              {!readOnly && (streamingAnswer || (isFinalized && hasAnswer)) && (
                <div className="answer-toolbar">
                  <ReadingControls />
                  {isFinalized && hasAnswer && (
                    <>
                      <CopyAnswerButton getText={exportText} />
                      <button type="button" className="answer-tool-btn" onClick={handleExportMarkdown} title="Download the conversation as a Markdown file">
                        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                          <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                          <polyline points="7 10 12 15 17 10" />
                          <line x1="12" y1="15" x2="12" y2="3" />
                        </svg>
                        Download
                      </button>
                      {/* A single-user install publishes nothing. */}
                      {!isSingleUser() && (
                      <div className="share-anchor">
                        <button
                          type="button"
                          className={`answer-tool-btn${shareOpen ? " answer-tool-btn--on" : ""}`}
                          onClick={handleShare}
                          title="Create a read-only share link"
                          aria-expanded={shareOpen}
                        >
                          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                            <circle cx="18" cy="5" r="3" /><circle cx="6" cy="12" r="3" /><circle cx="18" cy="19" r="3" />
                            <line x1="8.59" y1="13.51" x2="15.42" y2="17.49" /><line x1="15.41" y1="6.51" x2="8.59" y2="10.49" />
                          </svg>
                          Share
                        </button>
                        {shareOpen && (
                          <SharePopover
                            link={shareLink}
                            error={shareError}
                            restricted={shareRestricted}
                            busy={shareBusy}
                            revoked={shareRevoked}
                            onClose={() => setShareOpen(false)}
                            onSetPermanent={handleSharePermanent}
                            onRevoke={handleShareRevoke}
                          />
                        )}
                      </div>
                      )}
                    </>
                  )}
                </div>
              )}
            </div>
            {isFinalized && hasCitations && refsHintVisible && (
              <div className="refs-hint" role="status" aria-live="polite">
                <span>
                  {/* Two readings of the same instruction; the pointer media
                      query picks one, so the copy matches the device rather
                      than the build (the upload dropzone does the same). */}
                  <span className="pointer-verb">Click</span><span className="touch-verb">Tap</span>
                  {" "}a reference number like <sup className="conversation-meta__ref-example">1</sup> to open the source PDF at the exact passage.
                </span>
                <button
                  type="button"
                  className="conversation-meta__dismiss"
                  onClick={() => { setRefsHintVisible(false); localStorage.setItem("refs-hint-seen", "1"); }}
                  aria-label="Dismiss hint"
                >
                  Got it
                </button>
              </div>
            )}
            <div className="answer-text">
              {stopped && !hasAnswerContent ? (
                <StoppedPanel
                  query={pendingQuery ?? ""}
                  editing={editing}
                  onEdit={() => setEditing(true)}
                  onCancelEdit={() => setEditing(false)}
                  onAskAgain={handleAskAgain}
                  onSubmitEdit={handleSubmitEdit}
                />
              ) : showOverlay ? (
                <LivePipelineStatus
                  stages={stream.stages}
                  onStop={handleStopGenerating}
                  sources={stream.sources}
                  startedAt={stream.startedAt}
                  critiqueIteration={stream.critiqueIteration}
                  selfCritique={conversationSelfCritique}
                  draft={stream.draft}
                  foundInRail={railListsPapers}
                />
              ) : answerFormat === "cited" && citedAnswerParsed ? (
                renderCitedAnswer(citedAnswerParsed, activeSources, displayNumberMap, handleCiteClick, undefined, activePdf)
              ) : (answerFormat === "cited" || answerFormat === "markdown" || stream.markdownChunks.length > 0) ? (
                renderMarkdownAnswer(
                  answerFormat === "cited" ? stripCiteMarkers(stream.markdownChunks) : (markdownText || stream.markdownChunks),
                  tldrText,
                  activeSources,
                  displayNumberMap,
                  handleCiteClick,
                  streamingAnswer,
                  activePdf,
                )
              ) : data?.answer ? (
                <ReactMarkdown remarkPlugins={[remarkGfm, remarkMath]} rehypePlugins={[rehypeKatexLazy]}>{preprocessMath(data.answer)}</ReactMarkdown>
              ) : null}
            </div>

            {/* The answer's own sources, directly under it. */}
            {hasReferences && (
              <ReferenceList
                citedItems={shareSourceItems}
                sources={activeSources}
                activePdf={activePdf}
                onOpenPdf={handleOpenPdf}
                readOnly={readOnly}
              />
            )}

            {readOnly && !signedIn && <PublicShareCta paperCount={sharedPaperCount} />}

            {!readOnly && isFinalized && (
              <div className="answer-footer">
                <FeedbackForm conversationId={id || data?.id || ""} />
                <NerdStats
                  stats={data?.stats}
                  sources={activeSources}
                  citedItems={citedItems}
                  durationMs={data?.duration_ms}
                  traceId={data?.trace_id}
                />
              </div>
            )}
          </div>
        )}

        {/* Completed follow-ups, each with its own references and rating */}
        {!readOnly && completedFollowUps.map((fu, i) => (
          <CompletedFollowUp
            key={fu.id || i}
            followUp={fu}
            activePdf={activePdf}
            onCiteClick={(docId, page, highlightText) => setActivePdf({ docId, page, highlightText })}
          />
        ))}

        {/* Active follow-up stream */}
        {!readOnly && fuActive && (
          <ActiveFollowUp
            query={followUpQuery!}
            markdownChunks={followUpStream.markdownChunks}
            markdownText={fuMarkdownText}
            tldrText={fuTldrText}
            sources={fuSources}
            displayNumberMap={fuDisplayNumberMap}
            streaming={fuStreaming}
            showOverlay={fuShowOverlay}
            error={followUpStream.error}
            activePdf={activePdf}
            stages={followUpStream.stages}
            onCiteClick={fuHandleCiteClick}
            LivePipelineStatus={LivePipelineStatus}
            startedAt={followUpStream.startedAt}
            critiqueIteration={followUpStream.critiqueIteration}
            selfCritique={conversationSelfCritique}
            draft={followUpStream.draft}
            onStop={() => { followUpStream.cancel(); setFollowUpQuery(null); }}
            onRetry={() => followUpStream.retry()}
          />
        )}

        {/* The composer closes the column and stays in reach while reading. */}
        {!readOnly && !hasError && (isFinalized || completedFollowUps.length > 0 || streamingAnswer || showOverlay) && (
          <div className="followup-dock">
            {!fuBusy && (isFinalized || completedFollowUps.length > 0) ? (
              <FollowUpBar onSubmit={(q) => setFollowUpQuery(q)} />
            ) : (
              <div className="followup-bar followup-bar--disabled" aria-disabled="true">
                <input type="text" placeholder="Ask a follow-up" disabled aria-describedby="followup-wait-note" />
                <span id="followup-wait-note" className="followup-bar__wait">Available when this answer is done</span>
                <button type="button" disabled aria-label="Send">
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <line x1="22" y1="2" x2="11" y2="13" />
                    <polygon points="22 2 15 22 11 13 2 9 22 2" />
                  </svg>
                </button>
              </div>
            )}
          </div>
        )}
        <CitationHoverCard rootRef={contentRef} />
      </div>

      {/* PDF viewer pane */}
      {showTwoColumn && (
        <div ref={sourcePane.paneRef} className={`pdf-viewer-pane${activePdf ? " pdf-viewer-pane--open" : ""}${readOnly ? " pdf-viewer-pane--public" : ""}`}>
          {/* Drag edge, on the rail's leading border. */}
          <div
            className="source-resizer"
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize source pane"
            aria-valuemin={SOURCE_PANE_MIN_W}
            aria-valuenow={sourcePane.width ?? undefined}
            tabIndex={0}
            title="Drag to resize · double-click to reset"
            onPointerDown={sourcePane.onPointerDown}
            onDoubleClick={sourcePane.reset}
            onKeyDown={sourcePane.onKeyDown}
          >
            <span className="source-resizer__grip" aria-hidden="true" />
          </div>
          <div className="pdf-viewer-pane__mobile-bar">
            <button
              type="button"
              className="pdf-viewer-pane__back"
              onClick={() => setActivePdf(null)}
              aria-label="Back to answer"
            >
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="15 18 9 12 15 6" /></svg>
              Back to answer
            </button>
          </div>
          <div className="pdf-viewer-pane-main">
            {activePdf ? (
              <Suspense fallback={<LazyPaneFallback />}>
              {readOnly && shareToken ? (
                <PublicPdfViewer
                  key={`${activePdf.docId}-${activePdf.page}-${activePdf.highlightText}`}
                  token={shareToken}
                  docId={activePdf.docId}
                  page={activePdf.page}
                  highlightText={activePdf.highlightText}
                />
              ) : (
                <SourcePane
                  key={activePdf.docId}
                  activePdf={activePdf}
                  title={activeSourceInfo?.description || activeSourceInfo?.file_name}
                  authors={activeSourceInfo?.authors}
                  onClose={() => setActivePdf(null)}
                />
              )}
              </Suspense>
            ) : railListsPapers ? (
              <div className="rail-found">
                <div className="rail-found__head">
                  <p className="rail-found__title">Sources for this answer</p>
                  <span className="rail-found__count">
                    {railPapers.length} paper{railPapers.length === 1 ? "" : "s"} · {railPassageCount} passage{railPassageCount === 1 ? "" : "s"}
                  </span>
                </div>
                <p className="rail-found__hint">
                  Open a paper to read along.
                </p>
                <ul className="rail-found__list">
                  {railPapers.map((p, i) => {
                    const title = displayTitle(p.description || p.file_name);
                    return (
                      <li key={p.doc_id}>
                        <button
                          type="button"
                          className="rail-found__item"
                          style={{ animationDelay: `${Math.min(i, 6) * 50}ms` }}
                          onClick={() => setActivePdf({ docId: p.doc_id, page: p.page, highlightText: "" })}
                          aria-label={`Open ${title} at page ${p.page}`}
                        >
                          <span className="rail-found__icon" aria-hidden="true">
                            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round">
                              <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
                              <polyline points="14 2 14 8 20 8" />
                            </svg>
                          </span>
                          <span className="rail-found__body">
                            <span className="rail-found__name">{title}</span>
                            {p.text && <span className="rail-found__snippet">{passagePreview(p.text)}</span>}
                            <span className="rail-found__meta">
                              <span className="rail-found__strength" aria-hidden="true">
                                <span style={{ width: `${Math.round((p.passages / railMaxPassages) * 100)}%` }} />
                              </span>
                              {p.passages} passage{p.passages === 1 ? "" : "s"} · {formatPages(p.pages)}
                            </span>
                          </span>
                          <span className="rail-found__open" aria-hidden="true">
                            Open
                            <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><polyline points="9 18 15 12 9 6" /></svg>
                          </span>
                        </button>
                      </li>
                    );
                  })}
                </ul>
              </div>
            ) : (
              <div className="pdf-placeholder">
                <BrandMark className="pdf-placeholder__mark" />
                <p className="pdf-placeholder__title">Every claim opens at its source</p>
                <p className="pdf-placeholder__hint">
                  Click a reference number to read the passage in the paper.
                </p>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

/** What the answer area shows after Stop: the way back into the question. */
function StoppedPanel({
  query,
  editing,
  onEdit,
  onCancelEdit,
  onAskAgain,
  onSubmitEdit,
}: {
  query: string;
  editing: boolean;
  onEdit: () => void;
  onCancelEdit: () => void;
  onAskAgain: () => void;
  onSubmitEdit: (q: string) => void;
}) {
  const [draft, setDraft] = useState(query);
  if (editing) {
    return (
      <form
        className="stopped-panel stopped-panel--editing"
        onSubmit={(e) => { e.preventDefault(); if (draft.trim()) onSubmitEdit(draft.trim()); }}
      >
        <label className="sr-only" htmlFor="stopped-edit">Edit your question</label>
        <textarea
          id="stopped-edit"
          className="stopped-panel__input"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); if (draft.trim()) onSubmitEdit(draft.trim()); }
            if (e.key === "Escape") onCancelEdit();
          }}
          rows={3}
          autoFocus
        />
        <div className="stopped-panel__actions">
          <button type="submit" className="stopped-panel__btn stopped-panel__btn--primary" disabled={!draft.trim()}>Ask</button>
          <button type="button" className="stopped-panel__btn" onClick={onCancelEdit}>Cancel</button>
        </div>
      </form>
    );
  }
  return (
    <div className="stopped-panel" role="status">
      <p className="stopped-panel__text">You stopped this answer.</p>
      <div className="stopped-panel__actions">
        <button type="button" className="stopped-panel__btn stopped-panel__btn--primary" onClick={onAskAgain}>Ask again</button>
        <button type="button" className="stopped-panel__btn" onClick={onEdit}>Edit question</button>
      </div>
    </div>
  );
}
