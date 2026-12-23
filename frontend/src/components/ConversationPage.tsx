import { isSingleUser } from "../lib/currentUser";
import BrandMark from "./BrandMark";
import { Suspense, lazy, useEffect, useLayoutEffect, useState, useRef, useMemo, useCallback, startTransition } from "react";
import { useBackDismiss } from "../hooks/useBackDismiss";
import { useIsPhone } from "../hooks/useMediaQuery";
import { useResizablePane } from "../hooks/useResizablePane";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import { EMPTY_SCOPE } from "../lib/chatScope";
import ExternalSourcePane from "./conversation/ExternalSourcePane";
import RichText from "./RichText";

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
import { PublicFollowUpBar, PublicShareBar, PublicShareCta, PublicShareUnavailable, SharedPapers } from "./conversation/PublicShareChrome";
import CitationHoverCard from "./conversation/CitationHoverCard";
import AskSelection from "./conversation/AskSelection";
import FollowUpDock from "./conversation/FollowUpDock";
import AnswerOutline from "./conversation/AnswerOutline";
import { useQuestionInView } from "./conversation/useQuestionInView";
import SharePopover from "./conversation/SharePopover";
import ReadingControls from "./conversation/ReadingControls";
import SourcePane from "./conversation/SourcePane";
import { FigureImageContext, libraryFigureUrl, sharedFigureUrl } from "../lib/figures";
import CitedPapersRail from "./conversation/CitedPapersRail";
import AnswerError from "./conversation/AnswerError";
import { AskAboutContext } from "../lib/askAbout";
import { AI_CREDITS_EXHAUSTED, creditsBlockAnswers } from "../lib/aiCredits";
import { useAICredits } from "../hooks/useAICredits";
import { FollowUpTurn } from "./conversation/FollowUpSection";
import { scrollToTopOfColumn } from "./conversation/scrollColumn";
import SuggestionPills from "./conversation/SuggestionPills";
import { replySuggestions } from "../lib/replySuggestions";
import { ConversationSkeleton, FollowUpBar, PipelineWarning } from "./conversation/ConversationHelpers";
import StoppedPanel from "./conversation/StoppedPanel";
import ResearchTrail, { ResearchDeeperButton } from "./conversation/ResearchTrail";
import type { OpenTarget } from "./conversation/ActivityTimeline";
import { useAnswerParsing } from "../hooks/useAnswerParsing";
import { citedItemsOf } from "../utils/citationHelpers";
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
import { forgetConversation, getConversation, isTemporaryFailure } from "../lib/conversationCache";
import { displayTitle } from "../lib/sourceDisplay";
import { ActivityTimeline, type ShortlistPaper } from "./conversation/ActivityTimeline";
import { isExternalDocId, openExternalSource } from "../lib/externalSource";
import {
  addPendingChat,
  detachPendingChat,
  findPendingChat,
  removePendingChat,
  setPendingChatId,
} from "../lib/pendingChats";

import {
  citationPage,
  sharedReferenceItems,
  stripCiteMarkers,
  parseCitedAnswer,
  parseMarkdownAnswer,
  parseCitationsFromMarkdown,
  buildMarkdownExport,
  downloadMarkdown,
} from "../utils/citationHelpers";

import type {
  AskAbout,
  PendingQuery,
  Source,
  ConversationData,
  ActivePdf,
  CitationItem,
} from "../types/conversation";

/** Narrowest the source rail can be dragged: a page any narrower is unreadable. */
const SOURCE_PANE_MIN_W = 360;
/** Room the answer always keeps beside the rail. */
const ANSWER_MIN_W = 520;

// ── Main component ──────────────────────────────────────────
// The follow-up Research deeper sends: the planner reads it against the
// answer before it, so the question researched is that answer's own.
const RESEARCH_DEEPER_QUERY = "Research this further";

export default function ConversationPage({ onNewConversation, shareToken, signedIn = true }: { onNewConversation?: () => void; shareToken?: string; signedIn?: boolean }) {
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
  // It could not be read (no connection, a server error), which says nothing
  // about whether it exists.
  const [loadFailed, setLoadFailed] = useState(false);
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
  // The follow-up asks for research whatever its first search finds (Research
  // deeper); a typed follow-up does not.
  const [followUpResearch, setFollowUpResearch] = useState(false);
  // What the reader pointed at for the question being written, and what the
  // follow-up being answered is about.
  const [composerAbout, setComposerAbout] = useState<AskAbout | null>(null);
  const [followUpAbout, setFollowUpAbout] = useState<AskAbout | null>(null);
  // Stop on a follow-up keeps its question on the page, as it does for the
  // first question.
  const [fuStopped, setFuStopped] = useState(false);
  const [completedFollowUps, setCompletedFollowUps] = useState<ConversationData[]>([]);
  // A follow-up's stream warning (e.g. thin evidence) stays with its answer
  // once it lands, by conversation id.
  const [fuWarnings, setFuWarnings] = useState<Record<string, string>>({});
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
  // Opening a source shows its PDF. A paper research found outside the
  // library has none: the same place shows the quoted passage, a link to the
  // paper's own page and a way to add it (ExternalSourcePane), rather than
  // sending the reader off to another site. Its stored link (often an
  // open-access copy) is used when known.
  const externalLinks = useRef(new Map<string, string>());
  // Numbers every request, so the open viewer can tell a second click on the
  // same passage from a re-render (see ActivePdf.request).
  const sourceRequest = useRef(0);
  const openSource = useCallback((pdf: ActivePdf & { url?: string }) => {
    if (pdf.url && isExternalDocId(pdf.docId)) externalLinks.current.set(pdf.docId, pdf.url);
    setActivePdf({ docId: pdf.docId, page: pdf.page, highlightText: pdf.highlightText, request: ++sourceRequest.current });
  }, []);
  const [refsHintVisible, setRefsHintVisible] = useState(
    () => localStorage.getItem("refs-hint-seen") !== "1",
  );

  const readOnly = !!shareToken;
  const { credits } = useAICredits();
  const canAskAbout = !readOnly && !creditsBlockAnswers(credits);
  const clearComposerAbout = useCallback(() => setComposerAbout(null), []);
  const figureUrl = useMemo(() => (shareToken ? sharedFigureUrl(shareToken) : libraryFigureUrl), [shareToken]);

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
  const streamingAnswer = isPending && hasAnswerContent && !stream.finalData && !stopped;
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
    followUpResearch,
    followUpAbout,
  );

  // A follow-up shows no summary box, so its answer starts with the body: the
  // status line stays until there is body text to replace it.
  const fuHasContent = followUpStream.markdownChunks.length > 0;
  const fuStreaming = followUpQuery !== null && fuHasContent && !followUpStream.finalData && !fuStopped;
  const fuShowOverlay = followUpQuery !== null && !fuHasContent && !followUpStream.finalData && !followUpStream.error && !fuStopped;
  const fuActive = followUpQuery !== null;
  // A failed or stopped follow-up must not lock the composer.
  const fuBusy = fuActive && !followUpStream.error && !fuStopped;

  const fuSources = useMemo<Source[]>(() => (followUpStream.sources as Source[] | null) ?? [], [followUpStream.sources]);
  const { displayNumberMap: fuDisplayNumberMap, citedItems: fuCitedItems } = useMemo(() => {
    if (followUpStream.markdownChunks.length > 0) return parseCitationsFromMarkdown(followUpStream.markdownChunks);
    return { displayNumberMap: new Map<string, number>(), citedItems: [] as CitationItem[] };
  }, [followUpStream.markdownChunks]);
  // Research ran for this follow-up: the one part of its progress worth
  // more than a line.
  const fuResearch = followUpStream.stages.research !== "pending";

  const [cameFromStream, setCameFromStream] = useState(false);

  // Each follow-up asked on this page is a turn with a key of its own, which
  // it keeps when its saved answer replaces the streamed one (doneTurnKeys):
  // the turn is updated in place rather than drawn again.
  const [fuTurn, setFuTurn] = useState(0);
  const [doneTurnKeys, setDoneTurnKeys] = useState<Record<string, string>>({});
  const liveTurnKey = `turn-${fuTurn}`;

  // A paper open beside the answer stays open: the reader may be reading it
  // as they ask. On a phone the paper covers the answer, so it closes there
  // to show the new question.
  const { retry: retryFollowUp, cancel: cancelFollowUp } = followUpStream;
  const askFollowUp = useCallback((q: string, research = false, about: AskAbout | null = null) => {
    if (isPhoneViewport) setActivePdf(null);
    setFuStopped(false);
    setFollowUpResearch(research);
    setFollowUpAbout(about);
    // The same question again (after Stop) is a retry; state alone would not
    // restart the stream.
    if (q === followUpQuery) retryFollowUp();
    else {
      setFollowUpQuery(q);
      setFuTurn((n) => n + 1);
    }
  }, [followUpQuery, retryFollowUp, isPhoneViewport]);
  const stopFollowUp = useCallback(() => {
    cancelFollowUp();
    setFuStopped(true);
  }, [cancelFollowUp]);
  const askFollowUpAgain = useCallback(() => {
    setFuStopped(false);
    retryFollowUp();
  }, [retryFollowUp]);
  // A typed follow-up never carries Research deeper's flag over.
  const askTypedFollowUp = useCallback((q: string) => askFollowUp(q), [askFollowUp]);
  const askFromComposer = useCallback((q: string) => {
    askFollowUp(q, false, composerAbout);
    setComposerAbout(null);
  }, [askFollowUp, composerAbout]);
  const askEditedFollowUp = useCallback((q: string) => askFollowUp(q, false, followUpAbout), [askFollowUp, followUpAbout]);
  const researchDeeper = useCallback(() => askFollowUp(RESEARCH_DEEPER_QUERY, true), [askFollowUp]);

  // A new follow-up is brought to the top of the column once, when it is
  // sent. The turn holds a screen's room below its question
  // (.followup-section--latest), so the answer is written into space already
  // in view: nothing scrolls while it streams, and a reader who scrolls back
  // up to the answer before it is left there.
  const activeFollowUpRef = useRef<HTMLElement | null>(null);
  useEffect(() => {
    if (fuTurn === 0) return;
    const smooth = !window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    const frame = requestAnimationFrame(() => {
      scrollToTopOfColumn(activeFollowUpRef.current, contentRef.current, smooth);
    });
    return () => cancelAnimationFrame(frame);
  }, [fuTurn]);

  // ── Finalization effects ──────────────────────────────────
  const navigatedRef = useRef(false);
  const streamKeyRef = useRef(location.key);
  // The saved answer takes over from the streamed one before the browser
  // paints. Set later (it once went through startTransition), it left a frame
  // or two with neither, which drew "Conversation not found." between them.
  useLayoutEffect(() => {
    if (!stream.finalData || navigatedRef.current) return;
    setCameFromStream(true);
    setData(stream.finalData as unknown as ConversationData);
  }, [stream.finalData]);
  useEffect(() => {
    if (!stream.finalData || navigatedRef.current) return;
    navigatedRef.current = true;
    const d = stream.finalData;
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
    const warning = followUpStream.warning;
    // A cached copy of the thread no longer holds all of it.
    if (id) forgetConversation(id);
    const turnKey = liveTurnKey;
    startTransition(() => {
      setCompletedFollowUps((prev) => [...prev, d as unknown as ConversationData]);
      if (d.id) setDoneTurnKeys((prev) => ({ ...prev, [d.id]: turnKey }));
      if (warning && d.id) setFuWarnings((prev) => ({ ...prev, [d.id]: warning }));
      setFollowUpQuery(null);
    });
    onNewConversationRef.current?.();
  }, [followUpStream.finalData, followUpStream.warning, id, liveTurnKey]);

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
          if (isTemporaryFailure(res.status)) throw new Error(`shared conversation: ${res.status}`);
          const body = await res.json().catch(() => ({}));
          if (body.code === "license_restricted" && typeof body.error === "string" && !cancelled) {
            setShareRefusal(body.error);
          }
          return null;
        })
      : getConversation(id!);
    let failed = false;
    request.catch(() => { failed = true; return null; }).then((d) => {
      if (cancelled) return;
      if (d) {
        setData(d);
        // The follow-ups saved under it come back with it: a reload shows
        // the whole thread, not only its first answer.
        if (d.follow_ups?.length) {
          const saved = d.follow_ups;
          setCompletedFollowUps((prev) => (prev.length ? prev : saved));
        }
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
      setLoadFailed(failed);
      setFetchError(true);
      setLoading(false);
    });
    return () => { cancelled = true; window.clearTimeout(retryTimer); };
  }, [id, fullStateData, isPending, shareToken, fetchAttempt]);

  // ── Tab title ─────────────────────────────────────────────
  // A reader who switches tabs while waiting can see from the tab when the
  // answer is ready. A system notification is shown only if the reader has
  // already allowed them; this page never asks.
  const answering = (isPending && !streamFinished && !stopped) || (fuBusy && !followUpStream.finalData);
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

  // The rail's list while no source is open: what every answer here cites.
  const railTurns = data && !readOnly
    ? [{ items: citedItems, sources: activeSources }, ...completedFollowUps.map((f) => ({ items: citedItemsOf(f.structured_answer), sources: f.sources ?? [] }))]
      .filter((t) => t.items.length > 0)
    : [];

  // Preload cited PDFs in the background (main answer + streaming follow-up)
  // so citation clicks open the viewer instantly.
  usePreloadCitedPdfs(readOnly ? [] : citedItems, readOnly ? [] : activeSources);
  usePreloadCitedPdfs(readOnly ? [] : fuCitedItems, readOnly ? [] : fuSources);
  const hasError = !!data?.error || !!stream.error;
  const errorCode = data?.error ?? stream.error?.error;
  const errorMessage = data?.message ?? stream.error?.message;
  const hasCitations = !hasError && usedCitations.size > 0;
  const shareSourceItems = useMemo<CitationItem[]>(
    () => readOnly ? sharedReferenceItems(citedItems, activeSources) : citedItems,
    [activeSources, citedItems, readOnly],
  );
  // A shared answer's uncited sources come withheld, with no doc_id.
  const sharedPaperCount = useMemo(
    () => new Set(activeSources.map((s) => s.doc_id).filter(Boolean)).size,
    [activeSources],
  );
  const hasPublicSources = readOnly && !hasError && activeSources.length > 0;
  const hasReferences = hasCitations || hasPublicSources;
  const hasAnswer = answerFormat !== null || !!data?.answer;
  const isFinalized = !!data;
  // The source rail is part of the conversation workspace rather than
  // something that appears when a citation is clicked: it shows the answer's
  // progress while it is written, the cited paper once a reference is opened,
  // and between the two the mark and a line saying what lands in it. The
  // answer keeps one measure throughout, and opening a reference fills the
  // rail in place instead of halving the column mid-sentence. An error has no
  // sources to open, so it keeps the single column.
  const showTwoColumn = !hasError && (isPending || hasAnswer || hasReferences || fuActive);

  // While an answer is written (the first one or a follow-up), the rail shows
  // its progress as a timeline: each search and the papers it found, then the
  // shortlist the answer is written from (the stream's "sources" event).
  const fuLive = fuBusy && !followUpStream.finalData;
  const mainLive = isPending && !isFinalized && !stopped && !stream.error;
  const liveStream = fuLive ? followUpStream : stream;
  const railPapers = useMemo(() => {
    const src = (liveStream.sources as Source[] | null) ?? [];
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
  }, [liveStream.sources]);
  const shortlist = useMemo<ShortlistPaper[]>(() => railPapers.map((p) => ({
    doc_id: p.doc_id,
    title: displayTitle(p.description || p.file_name),
    text: p.text,
    page: p.page,
    pages: p.pages,
    passages: p.passages,
    external: p.external,
    url: p.url,
  })), [railPapers]);

  // Remember where each external paper found so far can be read, so a click
  // on its citation goes where its "View" link does.
  useEffect(() => {
    for (const s of liveStream.agentSteps) {
      for (const p of s.papers ?? []) if (p.external && p.url) externalLinks.current.set(p.doc_id, p.url);
    }
    for (const p of railPapers) if (p.external && p.url) externalLinks.current.set(p.doc_id, p.url);
  }, [liveStream.agentSteps, railPapers]);

  // The rail shows the timeline while an answer is written (desktop); the
  // loading panel then leaves its own copy of the steps and papers out.
  // A follow-up keeps the rail as it was (the reader's paper, or the hint)
  // unless it researches, whose steps and papers are worth the room.
  const railShowsTimeline = showTwoColumn && !activePdf && (mainLive || (fuLive && fuResearch));

  // A paper from a research step, live in the rail or in a saved trail. An
  // outside paper is labelled as opening its page, and the step knows little
  // else about it.
  const openTimelineTarget = useCallback((t: OpenTarget) => {
    if (isExternalDocId(t.docId)) openExternalSource({ doc_id: t.docId, url: t.url ?? externalLinks.current.get(t.docId) });
    else openSource({ docId: t.docId, page: t.page, highlightText: "" });
  }, [openSource]);

  // Research deeper is for chats searched across papers: a paper chat reads
  // its one paper, and research does not run there.
  const canResearchDeeper = !readOnly && !conversationDocId && !fuBusy
    && (data?.stats?.pipeline === undefined || data.stats.pipeline === "multi_doc");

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
  // How the question was asked, kept for another try after the failure was
  // saved under its own address. Null for a chat reopened from the list: what
  // it searched is not stored with it.
  const [askedAs] = useState<PendingQuery | null>(() => (isPending ? (rawState as PendingQuery) : null));
  const handleRetryFailed = () => {
    if (stream.error && isPending && !data) { handleAskAgain(); return; }
    const query = data?.query ?? pendingQuery;
    if (query) navigate("/conversation/pending", { state: { ...askedAs, kind: "pending", query } satisfies PendingQuery });
  };
  // Neither spent AI credits nor a question in another language is a failure
  // another try would get past.
  const canRetry = hasError && !readOnly && errorCode !== AI_CREDITS_EXHAUSTED && errorCode !== "not_english";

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

  const handleCiteClick = (zeroBasedIndex: number, verbatimQuote?: string, page?: number) => {
    const sources = data?.sources ?? activeSources;
    if (!sources) return;
    const source = sources[zeroBasedIndex];
    if (source) openSource({ docId: source.doc_id, page: citationPage(source, page), highlightText: verbatimQuote ?? "" });
  };

  const handleOpenPdf = (docId: string, page: number, highlightText: string) => {
    openSource({ docId, page, highlightText });
  };

  // The sticky bar over the column: its rule once scrolled, and the question
  // of the answer being read once that question has scrolled away.
  const barRef = useRef<HTMLDivElement | null>(null);
  const bar = useQuestionInView(contentRef, barRef, !loading);

  // ── Early returns ─────────────────────────────────────────
  if (loading) return <ConversationSkeleton stillWriting={stillWriting} />;

  if (fetchError || (!data && !streamingAnswer && !showOverlay && !stream.finalData && !stream.error && !stopped)) {
    if (loadFailed) {
      return (
        <div className="conversation-page">
          <div className="conversation-error" role="alert">
            <p>Couldn't load this conversation. Check your connection and try again.</p>
            <div className="conversation-error__actions">
              <button
                className="conversation-error__btn"
                onClick={() => { setLoadFailed(false); setFetchError(false); setLoading(true); setFetchAttempt((n) => n + 1); }}
              >
                Try again
              </button>
              {!readOnly && <button className="conversation-error__btn conversation-error__btn--secondary" onClick={() => navigate("/library")}>Go to library</button>}
            </div>
          </div>
        </div>
      );
    }
    if (readOnly) return <PublicShareUnavailable message={shareRefusal} signedIn={signedIn} />;
    return (
      <div className="conversation-page">
        <div className="conversation-error">
          <p>{shareRefusal ?? "Conversation not found."}</p>
          <div className="conversation-error__actions">
            <button className="conversation-error__btn" onClick={() => navigate("/search")}>New chat</button>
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
    <FigureImageContext.Provider value={figureUrl}>
    <AskAboutContext.Provider value={canAskAbout ? setComposerAbout : null}>
    <div
      ref={sourcePane.containerRef}
      className={`conversation-page${cameFromStream ? "" : " page-enter"}${showTwoColumn ? " conversation-page--with-viewer" : ""}${showTwoColumn && sourcePane.width !== null ? " conversation-page--sized" : ""}${showTwoColumn && activePdf ? " conversation-page--reading" : ""}${readOnly ? " conversation-page--read-only" : ""}`}
      style={sourcePane.width !== null ? { ["--source-pane-w" as string]: `${sourcePane.width}px` } : undefined}
    >
      <div className="conversation-content" ref={contentRef}>
        {readOnly && <PublicShareBar signedIn={signedIn} createdAt={data?.created_at} />}
        {/* One slim bar that stays at the top of the column: the way back,
            what the answer was drawn from (the question, once it has
            scrolled away), the answer's tools, and a new chat. */}
        {!readOnly && (
          <div ref={barRef} className={`conv-bar${bar.stuck ? " is-stuck" : ""}`}>
            {canGoBack ? (
              <button
                type="button"
                className="conv-bar__icon"
                onClick={() => navigate(-1)}
                aria-label="Back"
                title={answerInProgress ? "Back. This answer keeps going and is saved to your chats." : "Back"}
              >
                <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <polyline points="15 18 9 12 15 6" />
                </svg>
              </button>
            ) : (
              <Link to="/library" className="conv-bar__icon" aria-label="Library" title="Library">
                <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <polyline points="15 18 9 12 15 6" />
                </svg>
              </Link>
            )}
            <div className="conv-bar__mid">
              {(conversationDocId || conversationScopeLabel) && (
                <span
                  className={`conv-bar__context${bar.question ? " is-hidden" : ""}`}
                  title={conversationDocId ? conversationDocTitle || "Paper" : `Answered from ${conversationScopeLabel}`}
                >
                  {conversationDocId ? (
                    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
                      <polyline points="14 2 14 8 20 8" />
                    </svg>
                  ) : (
                    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
                    </svg>
                  )}
                  <span>{conversationDocId ? conversationDocTitle || "Paper" : conversationScopeLabel}</span>
                </span>
              )}
              <span className={`conv-bar__question${bar.question ? "" : " is-hidden"}`} aria-hidden="true" title={bar.last ?? undefined}>
                {bar.last}
              </span>
            </div>
            {(streamingAnswer || (isFinalized && hasAnswer)) && (
              <div className="answer-toolbar">
                <ReadingControls />
                {isFinalized && hasAnswer && (
                  <>
                    <CopyAnswerButton getText={exportText} label="Copy conversation" iconOnly />
                    <button type="button" className="answer-tool-btn answer-tool-btn--icon" onClick={handleExportMarkdown} title="Download as Markdown" aria-label="Download as Markdown">
                      <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                        <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                        <polyline points="7 10 12 15 17 10" />
                        <line x1="12" y1="15" x2="12" y2="3" />
                      </svg>
                    </button>
                    {/* A single-user install publishes nothing. */}
                    {!isSingleUser() && (
                      <div className="share-anchor">
                        <button
                          type="button"
                          className={`answer-tool-btn${shareOpen ? " answer-tool-btn--on" : ""}`}
                          onClick={handleShare}
                          title="Create a read-only share link"
                          aria-label="Share"
                          aria-expanded={shareOpen}
                        >
                          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                            <path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8" />
                            <polyline points="16 6 12 2 8 6" />
                            <line x1="12" y1="2" x2="12" y2="15" />
                          </svg>
                          <span className="conv-bar__label">Share</span>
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
            {/* A new chat starts from the whole library, not from whatever
                this one was scoped to (App adopts a scope handed over). */}
            <Link to="/search" state={{ scope: EMPTY_SCOPE }} className="conv-bar__new" aria-label="New chat">
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <line x1="12" y1="5" x2="12" y2="19" />
                <line x1="5" y1="12" x2="19" y2="12" />
              </svg>
              <span className="conv-bar__label">New chat</span>
            </Link>
          </div>
        )}

        {/* A shared answer has no bar: what it was drawn from sits above it. */}
        {readOnly && conversationDocId && (
          <div className="conversation-meta">
            <span className="conversation-meta__paper">
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
                <polyline points="14 2 14 8 20 8" />
              </svg>
              <span>{conversationDocTitle || "Paper"}</span>
            </span>
          </div>
        )}

        {readOnly && !conversationDocId && conversationScopeLabel && (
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

        <AnswerOutline rootRef={contentRef} />

        <div className="conversation-query" data-question={displayQuery}>
          {/* The heading is plainly the question; the label is for screen readers. */}
          <span className="sr-only">Question: </span>
          <h1>{displayQuery}</h1>
        </div>

        {readOnly && !hasError && (
          <SharedPapers citedItems={shareSourceItems} sources={activeSources} onOpen={handleOpenPdf} />
        )}

        {/* The first answer's warning; a follow-up shows its own above it. */}
        {stream.warning && !warningDismissed && (
          <PipelineWarning message={stream.warning} onDismiss={() => setWarningDismissed(true)} />
        )}

        {hasError ? (
          <AnswerError
            code={errorCode}
            message={errorMessage}
            onRetry={canRetry ? handleRetryFailed : undefined}
            retryNote={askedAs ? undefined : "Trying again asks your whole library."}
          />
        ) : (
          <div className="conversation-answer">
            {/* A shared answer says this in one quiet line under it instead. */}
            {!readOnly && isFinalized && hasCitations && refsHintVisible && (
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
            <div className="answer-text" data-conversation={(!readOnly && data?.id) || undefined}>
              {showOverlay ? (
                <LivePipelineStatus
                  stages={stream.stages}
                  onAnswerNow={stream.answerNow}
                  answerNowSent={stream.answerNowSent}
                  sources={stream.sources}
                  startedAt={stream.startedAt}
                  critiqueIteration={stream.critiqueIteration}
                  selfCritique={conversationSelfCritique}
                  draft={stream.draft}
                  foundInRail={railShowsTimeline}
                  agentSteps={stream.agentSteps}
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
                  streamingAnswer ? stream.answerFade : null,
                )
              ) : data?.answer ? (
                <RichText text={data.answer} />
              ) : null}
            </div>

            {stopped && !isFinalized && (
              <StoppedPanel
                query={pendingQuery ?? ""}
                partial={hasAnswerContent}
                editing={editing}
                onEdit={() => setEditing(true)}
                onCancelEdit={() => setEditing(false)}
                onAskAgain={handleAskAgain}
                onSubmitEdit={handleSubmitEdit}
              />
            )}

            {readOnly && hasCitations && (
              <p className="share-refs-note">
                <span className="pointer-verb">Click</span><span className="touch-verb">Tap</span>
                {" "}a reference number to open the paper at the quoted passage.
              </p>
            )}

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
              <ResearchTrail stats={data?.stats} onOpen={openTimelineTarget} />
            )}

            {!readOnly && isFinalized && (
              <div className="answer-footer">
                {canResearchDeeper && completedFollowUps.length === 0 && !fuActive && (
                  <ResearchDeeperButton researched={!!data?.stats?.research_trigger} onClick={researchDeeper} />
                )}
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

            {/* Questions to ask next: on the latest turn only, and not
                while a follow-up is being answered. */}
            {!readOnly && isFinalized && completedFollowUps.length === 0 && !fuActive && (
              <SuggestionPills suggestions={replySuggestions(data)} onSelect={askTypedFollowUp} />
            )}
          </div>
        )}

        {/* The follow-ups, each with its own references and rating, and the
            one being answered last. One list, so a turn keeps its place and
            its element when its answer lands. */}
        {!readOnly && [
          ...completedFollowUps.map((fu, i) => {
            const last = i === completedFollowUps.length - 1;
            return (
              <FollowUpTurn
                key={doneTurnKeys[fu.id] ?? (fu.id || `saved-${i}`)}
                query={fu.query}
                followUp={fu}
                warning={fuWarnings[fu.id]}
                activePdf={activePdf}
                onCiteClick={handleOpenPdf}
                onOpenStepPaper={openTimelineTarget}
                onResearchDeeper={canResearchDeeper && last && !fuActive ? researchDeeper : undefined}
                onAskSuggestion={last && !fuActive ? askTypedFollowUp : undefined}
                latest={last && !fuActive && fu.id in doneTurnKeys}
              />
            );
          }),
          fuActive ? (
            <FollowUpTurn
              key={liveTurnKey}
              ref={activeFollowUpRef}
              query={followUpQuery!}
              about={followUpAbout}
              warning={followUpStream.warning}
              activePdf={activePdf}
              onCiteClick={handleOpenPdf}
              onOpenStepPaper={openTimelineTarget}
              latest
              live={{
                markdown: followUpStream.markdownChunks,
                fade: followUpStream.answerFade,
                sources: fuSources,
                displayNumberMap: fuDisplayNumberMap,
                streaming: fuStreaming,
                showStatus: fuShowOverlay,
                error: followUpStream.error,
                stages: followUpStream.stages,
                agentSteps: followUpStream.agentSteps,
                startedAt: followUpStream.startedAt,
                critiqueIteration: followUpStream.critiqueIteration,
                selfCritique: conversationSelfCritique,
                trailInRail: railShowsTimeline,
                stopped: fuStopped,
                onAnswerNow: followUpStream.answerNow,
                answerNowSent: followUpStream.answerNowSent,
                onRetry: followUpStream.error?.error !== AI_CREDITS_EXHAUSTED ? retryFollowUp : undefined,
                onAskAgain: askFollowUpAgain,
                onSubmitEdit: askEditedFollowUp,
              }}
            />
          ) : null,
        ]}

        {/* The composer closes the column and stays in reach while reading.
            It is one element throughout: while an answer is written the next
            question can be drafted in it, and its button stops the answer. */}
        {!readOnly && !hasError && (isFinalized || completedFollowUps.length > 0 || streamingAnswer || showOverlay) && (
          <FollowUpDock>
            <FollowUpBar
              onSubmit={askFromComposer}
              about={composerAbout}
              onClearAbout={clearComposerAbout}
              busy={fuBusy || !(isFinalized || completedFollowUps.length > 0)}
              onStop={fuBusy ? stopFollowUp : handleStopGenerating}
            />
          </FollowUpDock>
        )}
        {/* A signed-out reader can start a follow-up; sending it asks them
            to sign up, as the answer is someone else's. */}
        {readOnly && !signedIn && !hasError && (
          <FollowUpDock className="followup-dock--public">
            <PublicFollowUpBar />
          </FollowUpDock>
        )}
        <CitationHoverCard rootRef={contentRef} />
        <AskSelection rootRef={contentRef} />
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
            {activePdf && isExternalDocId(activePdf.docId) ? (
              <ExternalSourcePane
                key={`${activePdf.docId}-${activePdf.highlightText}`}
                docId={activePdf.docId}
                source={activeSourceInfo}
                quote={activePdf.highlightText}
                url={externalLinks.current.get(activePdf.docId)}
                readOnly={readOnly}
                onClose={() => setActivePdf(null)}
              />
            ) : activePdf ? (
              <Suspense fallback={<LazyPaneFallback />}>
              {readOnly && shareToken ? (
                <PublicPdfViewer
                  key={activePdf.docId}
                  token={shareToken}
                  docId={activePdf.docId}
                  page={activePdf.page}
                  highlightText={activePdf.highlightText}
                  request={activePdf.request}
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
            ) : railShowsTimeline ? (
              <ActivityTimeline
                plan={liveStream.plan}
                stages={liveStream.stages}
                agentSteps={liveStream.agentSteps}
                researchReason={liveStream.researchReason}
                shortlist={shortlist}
                critiqueIteration={liveStream.critiqueIteration}
                onOpen={openTimelineTarget}
              />
            ) : (
              railTurns.length > 0 ? (
                <CitedPapersRail turns={railTurns} onOpen={handleOpenPdf} />
              ) : <div className="pdf-placeholder">
                <BrandMark className="pdf-placeholder__mark" />
                <p className="pdf-placeholder__hint">Click a citation to open the relevant paper.</p>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
    </AskAboutContext.Provider>
    </FigureImageContext.Provider>
  );
}
