import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState, type ReactElement } from "react";
import { Routes, Route, Navigate, Link, useLocation, useNavigate, useParams } from "react-router-dom";
import { JobsProvider } from "./hooks/JobsContext";
import { AICreditsProvider } from "./hooks/AICreditsContext";
import { LibraryScopeProvider } from "./hooks/LibraryScopeContext";
import { NotificationsProvider } from "./hooks/NotificationsContext";
import { resetWatchlist } from "./lib/watchlistStore";
import { resetDiscoveryOverview } from "./lib/discoveryOverview";
import GlobalImportingDock from "./components/library/GlobalImportingDock";
import { useDocuments, scheduleDocumentsRefresh, refreshDocuments, resetDocuments, hydrateDocuments } from "./lib/documentsStore";
import { resetTaxonomyVenues } from "./lib/taxonomyVenues";
import DetachedAnswerWatcher from "./components/DetachedAnswerWatcher";
import { clearListCache, readList, writeList } from "./lib/listCache";
import { SIGN_OUT_URL, signOut } from "./lib/signOut";
import ChatComposer from "./components/chat/ChatComposer";
import QuestionCandidates from "./components/QuestionCandidates";
import { lazyWithPreload } from "./lib/lazyWithPreload";
import { AdminConsole, McpServer, ExtensionPage, SettingsPage } from "./lib/routeChunks";
import { hosted, hasAdminPages, type AccountInfo } from "./ext";
import { ServerUnreachable } from "./components/AccountGate";
import { TitledScreen } from "./components/AccountScreens";
import { accountGateFor } from "./lib/accountGateFor";
import InstallBanner from "./components/InstallBanner";
import ModelStatusBanner from "./components/ModelStatusBanner";
import RouteFallback from "./components/RouteFallback";
import LazyPaneFallback from "./components/LazyPaneFallback";
import PageModal from "./components/PageModal";
import { settingsTabFromPath } from "./components/settings/tabs";
import ConversationSidebar from "./components/ConversationSidebar";
import MobileTabBar from "./components/MobileTabBar";
import KeyboardShortcutsHelp from "./components/KeyboardShortcutsHelp";
import SessionExpiredModal from "./components/SessionExpiredModal";
import { consumeSigningIn, safeRedirect } from "./lib/signIn";
import ArrivalVeil from "./components/ArrivalVeil";
import { useKeyboardShortcuts } from "./hooks/useKeyboardShortcuts";
import { useIsPhone } from "./hooks/useMediaQuery";
import { useKeyboardInset } from "./hooks/useKeyboardInset";
import { authFetch } from "./lib/authFetch";
import { setCachedUserEmail, setSingleUser } from "./lib/currentUser";
import { endUserEvents } from "./lib/userEvents";
import { fetchSharedCollections, flattenSharedCollections, sharedCollectionPath, type SharedCollection, type CollectionDetail, type CollectionFolder } from "./lib/sharing";
import { chatScopeLabel, type ChatScope, type ScopeSources } from "./lib/chatScope";
import { collectionSortOrders } from "./lib/collectionTree";
import { useUserProfile } from "./hooks/useUserProfile";
import { addOverlayPaths, overlayBackgroundOf, overlayLinkState, overlayRootOf } from "./lib/overlayRoutes";
import { pendingConversationState } from "./lib/askNavigation";
import { pullSyncedPrefs, stopSyncingPrefs } from "./lib/uiPrefs";
import { warmSearch } from "./lib/warmSearch";
import { settlePendingChats, usePendingChats } from "./lib/pendingChats";
import { forgetConversation, onConversationsDeleted } from "./lib/conversationCache";
import { conversationRouteKey } from "./lib/conversationRouteKey";
import { ProfileNudgeContext, type ProfileNudge } from "./hooks/ProfileNudgeContext";
import { readNudgeSnooze, shouldShowProfileNudge, writeNudgeSnooze } from "./lib/profileNudge";
import "./App.css";
import { afterBoot } from "./lib/afterBoot";
import SpinningMark from "./components/SpinningMark";
import HolidayScene from "./components/HolidayScene";
import PublicChrome from "./components/PublicChrome";

// Each page is its own chunk, fetched on first visit. The shell (sidebar,
// search bar, tab bar) stays in the entry bundle; everything a given visit
// may never touch (the admin console and its charts, the conversation view
// and its markdown/KaTeX stack, settings, the static pages) does not.
const UserLibrary = lazyWithPreload(() => import("./components/UserLibrary"));
const ConversationPage = lazyWithPreload(() => import("./components/ConversationPage"));
const OpenSourceLicenses = lazy(() => import("./components/OpenSourceLicenses"));
// The phone's own screens: a desktop never renders them, so it never fetches
// them either. A phone starts fetching them as soon as it knows it is one.
const AskScreen = lazyWithPreload(() => import("./components/mobile/AskScreen"));
const MobileMenu = lazyWithPreload(() => import("./components/mobile/MobileMenu"));
const ShareAcceptPage = lazy(() => import("./components/ShareAcceptPage"));
const LoginPage = lazy(() => import("./components/LoginPage"));
const OAuthConsent = lazy(() => import("./components/OAuthConsent"));

interface User {
  name: string;
  /** The account key (user_id), under its historical name. */
  email: string;
  /** The notification address, when the account has one. */
  account_email?: string;
  avatar_url: string;
  role: string;
  status?: string;
  /** Fields a deployment adds to /api/auth/me (see ext.tsx). */
  [field: string]: unknown;
}

interface ConversationSummary {
  id: string;
  query: string;
  error?: string;
  created_at: string;
}

/** Which part of the app a path is in, for the page fade (see App). */
function routeSection(path: string): string {
  const [first = "", second = ""] = path.split("/").filter(Boolean);
  if (first === "library") return second === "citations" || second === "author" || second === "watches" ? `library/${second}` : "library";
  return first;
}

/** The server's readable "signed in" cookie (see public/theme-init.js). */
function hasSignedInCookie(): boolean {
  return /(?:^|;\s*)signed_in=1(?:;|$)/.test(document.cookie);
}

/** Screens that need an account, as opposed to pages anyone can open. */
function isAppPath(path: string): boolean {
  return path === "/" || /^\/(library|search|conversation|settings|console|oauth)(\/|$)/.test(path);
}

function PublicConversationRoute({ signedIn }: { signedIn: boolean }) {
  const { token } = useParams<{ token: string }>();
  if (!token) return <Navigate to="/" replace />;
  // Signed out, inside the public site's bar and footer when there is one.
  return (
    <PublicChrome show={!signedIn}>
      <ConversationPage shareToken={token} signedIn={signedIn} />
    </PublicChrome>
  );
}

const OVERLAY_TITLES: Record<string, string> = {
  "/mcp": "MCP server",
  "/extension": "Browser extension",
  "/settings": "Settings",
  "/licenses": "Open-source licenses",
  ...Object.fromEntries((hosted.pages ?? []).filter((p) => p.overlay).map((p) => [p.path, p.title])),
};

// The deployment's own overlay pages (its legal documents) open like ours.
addOverlayPaths((hosted.pages ?? []).filter((p) => p.overlay).map((p) => p.path));

/** The deployment's extra page at this path, if any. */
function extraPage(path: string) {
  return hosted.pages?.find((p) => p.path === path);
}

/* The same glyphs the account menu uses for these two entries, so the overlay
 * reads as the thing that was clicked. */
const LEGAL_ICON = (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
    <polyline points="14 2 14 8 20 8" />
    <line x1="16" y1="13" x2="8" y2="13" />
    <line x1="16" y1="17" x2="8" y2="17" />
  </svg>
);

const OVERLAY_ICONS: Record<string, ReactElement> = {
  "/licenses": LEGAL_ICON,
  ...Object.fromEntries((hosted.pages ?? []).filter((p) => p.overlay).map((p) => [p.path, LEGAL_ICON])),
  "/mcp": (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2" />
    </svg>
  ),
  "/extension": (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
      <polyline points="14 2 14 8 20 8" />
      <line x1="12" y1="18" x2="12" y2="12" />
      <polyline points="9 15 12 12 15 15" />
    </svg>
  ),
  "/settings": (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="12" cy="12" r="3" />
      <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
    </svg>
  ),
};

function App() {
  const [user, setUser] = useState<User | null>(null);
  const [loading, setLoading] = useState(true);
  // The account request got no answer, and this browser was signed in.
  const [accountUnknown, setAccountUnknown] = useState(false);
  const [sessionExpired, setSessionExpired] = useState(false);
  // Set while the sign-in screens are handing over to the app: on the page
  // load that returns from the provider, and when a waiting account is let
  // through. See components/ArrivalVeil.
  const [arrival, setArrival] = useState<null | "signin" | "approved">(null);
  // The shared document list. `docsLoaded` says whether the count is known
  // yet: `0` is both a brand-new account and one whose fetch has not landed,
  // and the onboarding gates must not fire on a guess.
  const { documents: userDocs, loaded: docsLoaded } = useDocuments();
  const userDocCount = userDocs.length;
  const [sampleQuestions, setSampleQuestions] = useState<string[]>([]);
  const [collections, setCollections] = useState<string[]>([]);
  const [activeCollectionPaths, setActiveCollectionPaths] = useState<string[]>([]);
  const [collectionDetails, setCollectionDetails] = useState<CollectionDetail[]>([]);
  const [collectionFolders, setCollectionFolders] = useState<CollectionFolder[]>([]);
  const [sharedCollections, setSharedCollections] = useState<SharedCollection[]>([]);
  const [activeCollections, setActiveCollections] = useState<string[]>([]);
  // Papers picked by hand for the next chat, from the composer or from the
  // library's "Ask about these". Searched alongside activeCollections.
  const [activeDocIds, setActiveDocIds] = useState<string[]>([]);
  const [conversations, setConversations] = useState<ConversationSummary[]>([]);
  // Whether the chat list has been heard from (network or this browser's
  // copy). Until it has, "no conversations" is unknown, not zero, and the
  // library must not invite a returning reader to ask their first question.
  const [conversationsKnown, setConversationsKnown] = useState(false);
  const location = useLocation();
  const navigate = useNavigate();
  const { showHelp, closeHelp } = useKeyboardShortcuts();
  const isApproved = !!user && user.status !== "pending";
  // Let an account the deployment was holding back into the app, playing the
  // arrival animation.
  const admit = useCallback((me: AccountInfo) => {
    setArrival("approved");
    setUser(me as User);
    setCachedUserEmail(me.email ?? "");
    setSingleUser(me.single_user === true);
  }, []);
  const patchUser = useCallback((update: (prev: AccountInfo) => AccountInfo) => {
    setUser((prev) => (prev ? (update(prev) as User) : prev));
  }, []);
  // A screen the deployment holds this account at instead of the app (a
  // consent screen, an approval wait; see ext.tsx), or null.
  const gate = user
    ? accountGateFor({ user, pathname: location.pathname, setUser: patchUser, admit })
    : null;
  const gated = gate !== null;
  const { profile, save: saveProfile } = useUserProfile(isApproved);
  // Appearance preferences belong to the account, not to one browser. Pull them
  // once the session is known: until this resolves the app runs on whatever
  // this browser had stored, which is the right thing to show while waiting.
  useEffect(() => {
    if (!isApproved) {
      stopSyncingPrefs();
      return;
    }
    void pullSyncedPrefs();
    // Start the search backend waking: most sessions ask something soon, but
    // not in the first second, and typing in the composer warms it too.
    return afterBoot(warmSearch);
  }, [isApproved]);
  // Library size the profile nudge was last dismissed at. Dismissing snoozes
  // the ask rather than silencing it for good (see lib/profileNudge).
  const [nudgeSnoozedAt, setNudgeSnoozedAt] = useState<number | null>(readNudgeSnooze);
  // Keep a ref so the event listener always has access to the latest user value
  const userRef = useRef<User | null>(null);
  useEffect(() => { userRef.current = user; }, [user]);
  // Guards the one-time default-collection selection (see fetchCollections).
  const defaultCollectionApplied = useRef(false);
  const isPhone = useIsPhone();
  useEffect(() => {
    if (!isPhone) return;
    void AskScreen.preload();
    void MobileMenu.preload();
  }, [isPhone]);
  // The on-screen keyboard, for everything docked to the bottom of a phone.
  useKeyboardInset();

  // The overlay routes render as a dialog over the page the reader came from.
  // That page is carried in history state by the link that opened it; a direct
  // visit (bookmark, pasted URL) has none, so the app's home stands in behind.
  const overlayPath = !isPhone && user ? overlayRootOf(location.pathname) : null;
  // Settings carries its tab in the path; the overlay renders outside <Routes>,
  // so the tab is read from the location rather than from a route param.
  const settingsTab = settingsTabFromPath(location.pathname);
  const isLegalOverlay = overlayPath === "/licenses" || (!!overlayPath && !!extraPage(overlayPath));
  const overlayBackground = overlayBackgroundOf(location);

  // Moving between the app's sections (library, discovery, a conversation,
  // the console) fades the new page in rather than swapping it in one frame.
  // Opacity only, through the Web Animations API on the existing container:
  // no wrapper element to upset the layout's selectors, and no transform, which
  // would make the container the frame of every fixed-position pane inside it.
  // Within a section (one paper to the next, one chat to the next) nothing
  // fades. An overlay keeps the page beneath, so it does not count as a move.
  const contentRef = useRef<HTMLDivElement>(null);
  const routedPath = overlayPath ? (overlayBackground?.pathname ?? (user ? "/library" : "/")) : location.pathname;
  const section = routeSection(routedPath);
  const lastSection = useRef(section);
  useEffect(() => {
    if (lastSection.current === section) return;
    lastSection.current = section;
    const el = contentRef.current;
    if (!el || typeof el.animate !== "function") return;
    if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    el.animate([{ opacity: 0.4 }, { opacity: 1 }], { duration: 180, easing: "cubic-bezier(0.22, 1, 0.36, 1)" });
  }, [section]);
  // Settings can veto its own dismissal when the profile form holds unsaved
  // edits. The × and the backdrop belong to PageModal, so the veto is
  // registered here rather than wrapped around the panel.
  const settingsCloseGuard = useRef<(() => boolean) | null>(null);
  const closeOverlay = useCallback(() => {
    if (overlayBackground) {
      // Opened from a link: step back so the reader lands exactly where they
      // were, with that page's own scroll position restored.
      navigate(-1);
    } else {
      navigate(userRef.current ? "/library" : "/", { replace: true });
    }
  }, [overlayBackground, navigate]);

  const closeSettings = useCallback(() => {
    if (settingsCloseGuard.current && !settingsCloseGuard.current()) return;
    closeOverlay();
  }, [closeOverlay]);

  const registerSettingsCloseGuard = useCallback((guard: (() => boolean) | null) => {
    settingsCloseGuard.current = guard;
  }, []);

  // Show the session-expired modal when any authFetch call receives a 401
  // and the user was previously authenticated.
  useEffect(() => {
    const handler = () => {
      if (userRef.current) {
        setSessionExpired(true);
        // Stop the event stream and every background poll behind the modal.
        endUserEvents();
      }
    };
    window.addEventListener("session-expired", handler);
    return () => window.removeEventListener("session-expired", handler);
  }, []);

  // Set once the network has answered for the chat list, so the copy kept
  // from the last visit (lib/listCache) never lands on top of a fresher one.
  const conversationsFetched = useRef(false);
  const fetchConversations = useCallback(() => {
    authFetch("/api/conversations", { credentials: "include" })
      .then((res) => (res.ok ? res.json() : null))
      .then((data) => {
        if (!Array.isArray(data)) return;
        conversationsFetched.current = true;
        setConversations(data);
        setConversationsKnown(true);
        const owner = userRef.current?.email;
        if (owner) writeList("conversations", owner, data);
      })
      .catch(() => {});
  }, []);
  useEffect(() => onConversationsDeleted(fetchConversations), [fetchConversations]);

  // An answer whose page was left mid-stream is still written and saved by
  // the server. Refresh the chat list until it shows up, then drop the
  // in-progress row the sidebar shows for it.
  // The wait is DetachedAnswerWatcher, mounted only while there is one.
  const pendingChats = usePendingChats();
  const awaitingDetached = pendingChats.some((c) => c.id && c.detached);
  useEffect(() => {
    settlePendingChats(conversations.map((c) => c.id));
  }, [conversations]);

  const handleDeleteConversation = useCallback((id: string) => {
    forgetConversation(id);
    authFetch(`/api/conversation/${id}`, { method: "DELETE", credentials: "include" })
      .then((res) => {
        if (res.ok) {
          setConversations((prev) => prev.filter((c) => c.id !== id));
          if (location.pathname === `/conversation/${id}`) {
            navigate("/");
          }
        }
      })
      .catch(() => {});
  }, [location.pathname, navigate]);

  const handleRenameConversation = useCallback((id: string, newName: string) => {
    forgetConversation(id);
    authFetch(`/api/conversation/${id}`, {
      method: "PATCH",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ query: newName }),
    })
      .then((res) => {
        if (res.ok) {
          setConversations((prev) =>
            prev.map((c) => (c.id === id ? { ...c, query: newName } : c))
          );
        }
      })
      .catch(() => {});
  }, []);

  const handleBulkDeleteConversations = useCallback((ids: string[]) => {
    authFetch("/api/conversations", {
      method: "DELETE",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ids }),
    })
      .then((res) => {
        if (res.ok) {
          const deletedSet = new Set(ids);
          setConversations((prev) => prev.filter((c) => !deletedSet.has(c.id)));
          if (location.pathname.startsWith("/conversation/")) {
            const currentId = location.pathname.split("/conversation/")[1];
            if (deletedSet.has(currentId)) {
              navigate("/");
            }
          }
        }
      })
      .catch(() => {});
  }, [location.pathname, navigate]);

  // Everything that mutates the library re-reads it through this. Debounced,
  // because job events arrive in bursts during an import and each would
  // otherwise re-download the whole library.
  // A document change can also create a collection (the example import, a
  // collection named at upload), so the collection list is re-read with it,
  // debounced the same way.
  const collectionsRefreshTimer = useRef<number | undefined>(undefined);
  const fetchUserDocCount = useCallback(() => {
    scheduleDocumentsRefresh();
    window.clearTimeout(collectionsRefreshTimer.current);
    collectionsRefreshTimer.current = window.setTimeout(() => fetchCollectionsRef.current(), 250);
  }, []);

  const fetchSampleQuestions = useCallback((collections?: string[]) => {
    const params = collections && collections.length > 0
      ? `?collections=${encodeURIComponent(collections.join(","))}`
      : "";
    authFetch(`/api/user/documents/questions${params}`, { credentials: "include" })
      .then((res) => (res.ok ? res.json() : { questions: [] }))
      .then((data) => setSampleQuestions(data.questions ?? []))
      .catch(() => {});
  }, []);

  const fetchCollectionsRef = useRef<() => void>(() => {});
  const fetchCollections = useCallback(() => {
    const ownReq = authFetch("/api/user/collections", { credentials: "include" })
      .then((res) => (res.ok ? res.json() : { collections: [], collection_details: [] }))
      .then((data) => {
        setCollections(data.collections ?? []);
        setActiveCollectionPaths(data.active_collections ?? data.collections ?? []);
        setCollectionDetails(data.collection_details ?? []);
        setCollectionFolders(data.folders ?? []);
        return (data.active_collections ?? data.collections ?? []) as string[];
      })
      .catch(() => [] as string[]);
    const sharedReq = fetchSharedCollections()
      .then((shared) => { setSharedCollections(shared); return shared; })
      .catch(() => [] as SharedCollection[]);

    // When the user has exactly one collection (own or shared), default-select
    // it on first load so the search starts scoped to it instead of an
    // ambiguous "All". Applied once: later refetches (e.g. a second collection
    // appears) must not override the user's current selection.
    Promise.all([ownReq, sharedReq]).then(([own, shared]) => {
      if (defaultCollectionApplied.current) return;
      defaultCollectionApplied.current = true;
      const all = [...own, ...shared.map((sc) => `shared:${sc.id}`)];
      if (all.length === 1) {
        setActiveCollections((cur) => (cur.length === 0 ? all : cur));
      }
    });
  }, []);
  fetchCollectionsRef.current = fetchCollections;

  useEffect(() => {
    let refused = false;
    fetch("/api/auth/me", { credentials: "include" })
      .then((res) => {
        if (res.ok) return res.json();
        if (res.status >= 500 || res.status === 429) throw new Error(`auth: ${res.status}`);
        refused = true;
        return null;
      })
      .then((data) => {
        if (data) {
          // A signed-in visit almost always lands in the library and soon
          // asks a question: fetch both pages' code now, alongside the data.
          UserLibrary.preload();
          ConversationPage.preload();
          // Back from the provider in this tab: carry the sign-in page's
          // frame over the app's first moments instead of cutting to it.
          const fromSignIn = consumeSigningIn();
          if (fromSignIn && (data.status ?? "approved") === "approved") setArrival("signin");
          setUser(data);
          setCachedUserEmail(data.email ?? "");
          setSingleUser(data.single_user === true);
        } else {
          // Nobody is signed in: whatever this browser kept from a past
          // session is not for whoever is here now.
          void clearListCache();
        }
      })
      // No answer is not "signed out": someone who was signed in a moment ago
      // must not land on the public site, or lose what this browser keeps.
      .catch(() => { if (!refused && hasSignedInCookie()) setAccountUnknown(true); })
      .finally(() => setLoading(false));

  }, []);

  // Sign-out links point at the server's sign-out page (a GET there only
  // offers a button). A plain click on one signs out here instead: signOut()
  // clears the lists this browser keeps between visits, so they do not
  // outlive the session on a shared machine, and POSTs the sign-out.
  useEffect(() => {
    const onClick = (e: MouseEvent) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      const a = (e.target as Element | null)?.closest?.("a[href]") as HTMLAnchorElement | null;
      if (!a || new URL(a.href, window.location.href).pathname !== SIGN_OUT_URL) return;
      e.preventDefault();
      void signOut();
    };
    document.addEventListener("click", onClick, true);
    return () => document.removeEventListener("click", onClick, true);
  }, []);

  // Hand over from the boot shell (index.html) once there is something real
  // to show. Whether the next visit paints the app's outline is the server's
  // "signed_in" cookie (public/theme-init.js); a session the server no longer
  // honours drops it here, so a stale one cannot paint the library again.
  useEffect(() => {
    if (loading) return;
    // Pending, refused and suspended accounts get a full-screen notice, not
    // the library, so their visits keep the plain canvas too.
    if (!accountUnknown && (!user || (user.status ?? "approved") !== "approved")) document.cookie = "signed_in=; Max-Age=0; path=/";
    try { localStorage.removeItem("signed-in"); } catch { /* the old flag; unused now */ }
    // Under the arrival veil, the backdrop painted for it goes at once: the
    // veil is the same picture. Anything else fades, then is removed; the
    // timer covers a reduced-motion transition that never fires transitionend.
    const timers: number[] = [];
    const retire = (id: string, instant: boolean) => {
      const el = document.getElementById(id);
      if (!el) return;
      const remove = () => {
        el.remove();
        if (id === "boot-shell") document.documentElement.classList.remove("boot-app", "boot-pinned");
        else if (id === "boot-splash") document.documentElement.classList.remove("boot-splash-on");
        else document.documentElement.classList.remove("boot-arriving");
      };
      if (instant) return remove();
      el.classList.add("boot-shell--out");
      el.addEventListener("transitionend", remove, { once: true });
      timers.push(window.setTimeout(remove, 400));
    };
    retire("boot-shell", false);
    retire("boot-splash", false);
    // The veil is drawn only past any account gate (see the render below).
    retire("boot-arrival", arrival !== null && isApproved && !gated);
    return () => timers.forEach((t) => window.clearTimeout(t));
  }, [loading, user, accountUnknown, arrival, isApproved, gated]);

  // After login, check if there's a pending share token and redirect to accept it.
  // Do NOT remove the token if the account is still pending approval: preserve it
  // so it can be consumed once the user gets approved and refreshes their session.
  useEffect(() => {
    if (user && user.status !== "pending") {
      const pendingToken = localStorage.getItem("pendingShareToken");
      if (pendingToken) {
        localStorage.removeItem("pendingShareToken");
        navigate(`/share/${pendingToken}`, { replace: true });
      }
    }
  }, [user, navigate]);

  useEffect(() => {
    if (user) {
      // Paint last visit's lists at once, then replace them with the network's.
      void hydrateDocuments(user.email);
      void readList<ConversationSummary[]>("conversations", user.email).then((cached) => {
        if (cached && Array.isArray(cached) && !conversationsFetched.current) {
          setConversations(cached);
          setConversationsKnown(true);
        }
      });
      fetchConversations();
      void refreshDocuments();
      // Sample questions are fetched by the active-collections effect below,
      // which also runs on sign-in; asking here too would send it twice.
      fetchCollections();
    } else {
      resetDocuments();
      resetWatchlist();
      resetDiscoveryOverview();
      resetTaxonomyVenues();
    }
  }, [user, fetchConversations, fetchCollections]);

  // Re-fetch when arriving from a page that can change the library, rather
  // than on every navigation. The document list is the whole library in one
  // response, so re-requesting it on every route change would cost several
  // megabytes per click on a large library. Everything that mutates the
  // library already calls fetchUserDocCount through onDocumentsChange.
  const previousPathRef = useRef(location.pathname);
  useEffect(() => {
    const from = previousPathRef.current;
    previousPathRef.current = location.pathname;
    if (!user || from === location.pathname) return;

    // Upload and the admin console are the two places that add or remove
    // documents outside the library's own mutation handlers.
    const cameFromMutatingPage = from === "/library/upload" || from.startsWith("/console");
    if (cameFromMutatingPage) {
      void refreshDocuments();
      fetchSampleQuestions();
      fetchCollections();
    }
  }, [location.pathname, user, fetchSampleQuestions, fetchCollections]);

  // "Ask about these" in the library hands its selection over as navigation
  // state. Adopt it as the scope, then drop it from history so a reload or a
  // back-and-forth does not re-apply a selection the reader has since edited.
  useEffect(() => {
    if (location.pathname !== "/search") return;
    const handed = (location.state as { scope?: ChatScope } | null)?.scope;
    if (!handed) return;
    setActiveCollections(handed.collections ?? []);
    setActiveDocIds(handed.docIds ?? []);
    navigate(location.pathname + location.search, { replace: true, state: null });
  }, [location.pathname, location.search, location.state, navigate]);

  // Re-fetch sample questions when active collections change
  // Filter out shared collections: the sample questions endpoint only knows about own documents.
  useEffect(() => {
    if (user) {
      const ownCollections = activeCollections.filter((c) => !c.startsWith("shared:"));
      fetchSampleQuestions(ownCollections);
    }
  }, [activeCollections, user, fetchSampleQuestions]);

  // Everything a chat can be scoped to, in the composer's terms.
  const scopeSources = useMemo<ScopeSources>(() => ({
    collections: activeCollectionPaths,
    shared: flattenSharedCollections(sharedCollections).map(({ shared }) => ({
      key: `shared:${shared.id}`,
      label: sharedCollectionPath(sharedCollections, shared.id) ?? shared.name,
      owner: shared.owner_name,
      count: shared.document_count,
    })),
    docs: userDocs,
    collectionOrder: collectionSortOrders(collectionDetails),
  }), [activeCollectionPaths, sharedCollections, userDocs, collectionDetails]);
  const chatScope = useMemo<ChatScope>(
    () => ({ collections: activeCollections, docIds: activeDocIds }),
    [activeCollections, activeDocIds],
  );
  const setChatScope = useCallback((next: ChatScope) => {
    setActiveCollections(next.collections);
    setActiveDocIds(next.docIds);
  }, []);

  // A new page starts at its top. A paper opens over the library, on an
  // address of its own: the list behind it stays where it was.
  const pageKey = location.pathname.replace(/^\/library\/doc\/.*/, "/library");
  useEffect(() => { window.scrollTo(0, 0); }, [pageKey, gated]);

  // Dynamic page title
  useEffect(() => {
    // A gate screen names its own tab.
    if (gated) return;
    const path = location.pathname;
    if (path === "/" || path === "/search") {
      document.title = "Amberglow";
    } else if (path.startsWith("/conversation/")) {
      document.title = "Conversation · Amberglow";
    } else if (path.startsWith("/console")) {
      document.title = "Admin · Amberglow";
    } else if (path === "/library/citations") {
      document.title = "Discover · Amberglow";
    } else if (path === "/library/watches") {
      document.title = "Watching · Amberglow";
    } else if (path === "/library/upload") {
      document.title = "Upload · Amberglow";
    } else if (path.startsWith("/library")) {
      document.title = "Library · Amberglow";
    } else if (path === "/licenses") {
      document.title = "Open-source licenses · Amberglow";
    } else if (path === "/mcp") {
      document.title = "MCP server · Amberglow";
    } else if (path === "/extension") {
      document.title = "Browser extension · Amberglow";
    } else if (extraPage(path)) {
      document.title = `${extraPage(path)!.title} · Amberglow`;
    } else {
      document.title = "Amberglow";
    }
  }, [location.pathname, gated]);

  if (loading) return null;

  const isAdmin = hasAdminPages(user?.role);
  // What sits behind an overlay opened by direct URL, and where closing one
  // lands when there is no history entry to step back to.
  const homePath = user ? "/library" : "/";

  // Field preferences are useful after a reader has exercised retrieval, not
  // as a gate in front of a newly joined collection. The nudge still uses the
  // owned-library count because venue ranking applies to that corpus.
  const showProfileNudge = shouldShowProfileNudge({
    docsLoaded,
    docCount: userDocCount,
    snoozedAt: nudgeSnoozedAt,
  });
  // Shown by Discover, whose ranking it improves (ProfileNudgeCard).
  const profileNudge: ProfileNudge | null =
    isApproved && profile && !profile.onboarding_completed && showProfileNudge && conversations.length > 0
      ? {
        onAdd: () => navigate("/settings/profile", { state: overlayLinkState(location) }),
        onDismiss: () => { writeNudgeSnooze(userDocCount); setNudgeSnoozedAt(userDocCount); },
      }
      : null;
  // An unknown document count must not disable the search bar. Assume the user
  // has papers until told otherwise: a brand-new account sees an enabled box
  // for one beat, rather than a full library being locked out of search.
  const hasDocuments = !user || !docsLoaded || userDocCount > 0 || sharedCollections.length > 0;

  // Candidate questions should be as decisive as the mobile one-tap starts:
  // they open a cited conversation directly, honoring the collection scope.
  const askCandidateQuestion = (question: string) => {
    navigate("/conversation/pending", {
      state: pendingConversationState(
        question,
        activeCollections,
        true,
        activeDocIds,
        chatScopeLabel(chatScope, scopeSources),
      ),
    });
  };

  // The server did not say who this is. The app's own screens would send a
  // signed-in reader to the public site; pages anyone can open still open.
  if (accountUnknown && !user && isAppPath(location.pathname)) {
    return <TitledScreen title="Can't connect"><ServerUnreachable /></TitledScreen>;
  }

  // Sign-in failures land on /login, which explains them; an old link or
  // bookmark to /?error=… is sent there too.
  const authError = new URLSearchParams(location.search).get("error");
  if (!user && authError && location.pathname === "/") {
    return <Navigate to={`/login?error=${encodeURIComponent(authError)}`} replace />;
  }

  // The deployment holds this account at a screen of its own (see ext.tsx).
  if (gate) return gate;

  // Where an MCP client sends the browser to ask for access: a screen of its
  // own, like sign-in, so the decision is all there is on it. It sends a
  // signed-out visitor through sign-in and back.
  if (location.pathname === "/oauth/consent") {
    return (
      <div className="app">
        <Suspense fallback={<RouteFallback />}>
          <OAuthConsent signedIn={!!user} />
        </Suspense>
      </div>
    );
  }

  const appBody = (
    <>
      {/* The sidebar is a desktop object: an icon rail, a hover-expanded
          panel, a pin. On a phone it was an overlay drawer standing in for
          navigation the tab bar and its screens now carry outright, so at
          this width it is not rendered at all rather than hidden by CSS:
          nothing to find with a screen reader, nothing to fetch, no second
          copy of the collection tree in the document. */}
      {user && !isPhone && (
        <ConversationSidebar
          conversations={conversations}
          onDelete={handleDeleteConversation}
          onBulkDelete={handleBulkDeleteConversations}
          onRename={handleRenameConversation}
          user={user}
          isAdmin={isAdmin}
          profileIncomplete={!!profile && !profile.onboarding_completed}
        />
      )}
      <div className="app-content" ref={contentRef}>
        <Suspense fallback={<RouteFallback />}>
        <Routes location={overlayPath ? (overlayBackground ?? homePath) : location}>
          <Route
            path="/"
            element={
              user ? (
                <Navigate to="/library" replace />
              ) : hosted.Landing ? (
                <hosted.Landing isLoggedIn={false} />
              ) : (
                <Navigate to="/login" replace />
              )
            }
          />
          <Route
            path="/search"
            element={
              user ? (
                /* The phone gets a composer docked to the bottom of the
                   screen rather than a hero in the middle of it (see
                   AskScreen). Two controls, not one resized: the hero's
                   centred layout, autofocus and pill row are all wrong under
                   a keyboard, and rendering both would leave two fields for a
                   screen reader to find. */
                isPhone ? (
                  <AskScreen
                    hasDocuments={hasDocuments}
                    sources={scopeSources}
                    scope={chatScope}
                    onScopeChange={setChatScope}
                    suggestions={sampleQuestions}
                    recent={conversations}
                    profileIncomplete={!!profile && !profile.onboarding_completed}
                  />
                ) : (
                <main className="main new-conversation-page">
                  <HolidayScene />
                  <Link to="/library" className="back-to-library">
                    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <polyline points="15 18 9 12 15 6" />
                    </svg>
                    Back to library
                  </Link>
                  <div className="new-conversation">
                    <SpinningMark className="new-conversation__mark" />
                    <h1 className="new-conversation__title">Ask your library</h1>
                    <p className="new-conversation__sub">Every answer cites the paper and page it came from.</p>
                    <ChatComposer
                      sources={scopeSources}
                      scope={chatScope}
                      onScopeChange={setChatScope}
                      hasDocuments={hasDocuments}
                    />
                    {hasDocuments && (
                      <QuestionCandidates
                        questions={sampleQuestions}
                        onSelect={askCandidateQuestion}
                        placement="desktop"
                        activeCollections={activeCollections}
                        docIds={activeDocIds}
                      />
                    )}
                  </div>
                </main>
                )
              ) : (
                <Navigate to="/" replace />
              )
            }
          />
        <Route
          path="/conversation/:id"
          element={
            user ? (
              <ConversationRoute onNewConversation={fetchConversations} />
            ) : (
              <Navigate to="/" replace />
            )
          }
        />
          {/* The deployment's own public pages (its legal documents). */}
          {(hosted.pages ?? []).map((page) => (
            <Route key={page.path} path={page.path} element={<>{page.render({ isLoggedIn: !!user })}</>} />
          ))}
          <Route
            path="/licenses"
            // The open-source notices the shipped code carries; public where
            // the deployment has a public site, otherwise behind sign-in.
            element={user || hosted.SiteBar ? <OpenSourceLicenses isLoggedIn={!!user} /> : <SignInFirst />}
          />
          <Route
            path="/login"
            element={
              user ? (
                <Navigate to={safeRedirect(new URLSearchParams(location.search).get("redirect")) ?? "/library"} replace />
              ) : (
                <LoginPage />
              )
            }
          />
          <Route
            path="/mcp"
            element={user || hosted.SiteBar
              ? <PublicChrome show={!user}><McpServer isLoggedIn={!!user} /></PublicChrome>
              : <SignInFirst />}
          />
          <Route
            path="/extension"
            element={user ? <ExtensionPage isLoggedIn /> : <Navigate to="/" replace />}
          />
          {/* A routed page on a phone, where a full-screen sheet and a page are
              the same thing and the page comes with a real back button. On a
              desktop viewport the overlay below renders instead. */}
          <Route
            path="/settings"
            element={user ? <main className="settings-page"><SettingsPage tab={settingsTab} user={user} profile={profile} onProfileSave={saveProfile} onClose={closeOverlay} /></main> : <Navigate to="/" replace />}
          />
          <Route
            path="/settings/:tab"
            element={user ? <main className="settings-page"><SettingsPage tab={settingsTab} user={user} profile={profile} onProfileSave={saveProfile} onClose={closeOverlay} /></main> : <Navigate to="/" replace />}
          />
          <Route
            path="/console/*"
            element={isAdmin ? <AdminConsole /> : <Navigate to="/" />}
          />
          <Route path="/share/conversation/:token" element={<PublicConversationRoute signedIn={!!user} />} />
          <Route
            path="/share/:token"
            element={user ? <ShareAcceptPage onJoined={fetchCollections} /> : hosted.ShareLanding ? <hosted.ShareLanding /> : <SignInFirst />}
          />
          <Route
            path="/library/*"
            element={user ? <UserLibrary onCollectionsChange={fetchCollections} collectionDetails={collectionDetails} collectionFolders={collectionFolders} sharedCollections={sharedCollections} collections={collections} conversationCount={conversationsKnown ? conversations.length : null} /> : <Navigate to="/" />}
          />
          {/* Anything else: home, which is the library or the sign-in page,
              rather than a blank page. */}
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
        </Suspense>
      </div>
      {user && awaitingDetached && <DetachedAnswerWatcher onChange={fetchConversations} />}
      {user && <MobileTabBar />}
      {user && isPhone && (
        <Suspense fallback={null}>
          <MobileMenu
            user={user}
            isAdmin={isAdmin}
            conversations={conversations}
            onDeleteConversation={handleDeleteConversation}
          />
        </Suspense>
      )}
      {user && hosted.Chrome && <hosted.Chrome />}
      <InstallBanner enabled={isApproved} />
      <ModelStatusBanner enabled={!!user && isApproved && isAdmin} />
      {overlayPath && (
        <PageModal
          title={OVERLAY_TITLES[overlayPath]}
          icon={OVERLAY_ICONS[overlayPath]}
          onClose={overlayPath === "/settings" ? closeSettings : closeOverlay}
          // Settings sizes itself: one fixed box whose panel scrolls, so the
          // dialog does not resize itself around whichever tab is open.
          className={overlayPath === "/settings" ? "page-modal--settings" : isLegalOverlay ? "page-modal--legal" : undefined}
          bodyClassName={overlayPath === "/settings" ? "page-modal__body--fill" : undefined}
          // …and brings its own title and close control, beside its navigation.
          bare={overlayPath === "/settings"}
        >
          <Suspense fallback={<LazyPaneFallback />}>
          {extraPage(overlayPath) ? (
            extraPage(overlayPath)!.render({ isLoggedIn: true, embedded: true })
          ) : overlayPath === "/licenses" ? (
            <OpenSourceLicenses isLoggedIn embedded />
          ) : overlayPath === "/mcp" ? (
            <McpServer isLoggedIn={!!user} embedded />
          ) : overlayPath === "/extension" ? (
            <ExtensionPage isLoggedIn={!!user} embedded />
          ) : user ? (
            <SettingsPage
              tab={settingsTab}
              user={user}
              profile={profile}
              onProfileSave={saveProfile}
              onClose={closeOverlay}
              onRegisterCloseGuard={registerSettingsCloseGuard}
            />
          ) : null}
          </Suspense>
        </PageModal>
      )}
      <KeyboardShortcutsHelp open={showHelp} onClose={closeHelp} />
      <SessionExpiredModal open={sessionExpired} />
    </>
  );

  // The collection tree lives in the sidebar and the library list is a route, so
  // the scope they share (which collection is open) sits above both of them.
  const scoped = (
    <LibraryScopeProvider
      enabled={isApproved}
      collections={collections}
      collectionDetails={collectionDetails}
      collectionFolders={collectionFolders}
      sharedCollections={sharedCollections}
      documents={userDocs}
      onCollectionsChange={fetchCollections}
    >
      <ProfileNudgeContext.Provider value={profileNudge}>{appBody}</ProfileNudgeContext.Provider>
    </LibraryScopeProvider>
  );

  return (
    <div className="app">
      {isApproved ? (
        <JobsProvider documents={userDocs} onDocumentsChange={fetchUserDocCount}>
          <NotificationsProvider>
            <AICreditsProvider>
              {scoped}
              <GlobalImportingDock />
            </AICreditsProvider>
          </NotificationsProvider>
        </JobsProvider>
      ) : (
        scoped
      )}
      {arrival && isApproved && (
        <ArrivalVeil kind={arrival} ready={docsLoaded} onDone={() => setArrival(null)} />
      )}
    </div>
  );
}

export default App;

/** A page a signed-out visitor may not see on this install: sign in first,
 *  then come back here. A public site (ext.tsx: SiteBar, ShareLanding) shows
 *  such pages to visitors instead. */
function SignInFirst() {
  const location = useLocation();
  return <Navigate to={`/login?redirect=${encodeURIComponent(location.pathname + location.search)}`} replace />;
}

/** The conversation page, keyed so each question or chat mounts fresh. */
function ConversationRoute({ onNewConversation }: { onNewConversation: () => void }) {
  const location = useLocation();
  const { id } = useParams<{ id: string }>();
  return (
    <ConversationPage
      key={conversationRouteKey(id, location.key, location.state)}
      onNewConversation={onNewConversation}
    />
  );
}
