import { useState, useRef, useEffect, useCallback, startTransition, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Link, NavLink, useLocation, useNavigate } from "react-router-dom";
import BrandMark from "./BrandMark";
import { AdminConsole, ExtensionPage, McpServer, SettingsPage, preloadOnIntent } from "../lib/routeChunks";
import SidebarAdminPanel from "./admin/SidebarAdminPanel";
import { usePendingApprovals } from "../hooks/usePendingApprovals";
import { hosted } from "../ext";
import ThemeToggle from "./ThemeToggle";
import NotificationInbox from "./NotificationInbox";
import ModelIndicator from "./ModelIndicator";
import CollectionTree from "./library/CollectionTree";
import SidebarDiscoverPanel from "./library/SidebarDiscoverPanel";
import { useUserEvents } from "../lib/userEvents";
import SidebarWatchesPanel from "./watches/SidebarWatchesPanel";
import { WatchMark } from "./watches/watchParts";
import { WATCHES_PATH, watchesUrl } from "../lib/watchlist";
import { refreshWatchlistUnseen, useWatchlistState } from "../lib/watchlistStore";
import UsageMeter from "./UsageMeter";
import ReportBugLink from "./ReportBugLink";
import { useWhatsNew, type WhatsNewEntry } from "../lib/whatsNew";
import WorkspaceBootstrap from "./WorkspaceBootstrap";
import { useLibraryScope } from "../hooks/LibraryScopeContext";
import { useDocuments } from "../lib/documentsStore";
import { useStorageUsage } from "../hooks/useStorageUsage";
import { useAICredits } from "../hooks/useAICredits";
import { isOverlayPath, overlayLinkState } from "../lib/overlayRoutes";
import { prefetchConversation } from "../lib/conversationCache";
import { usePendingChats } from "../lib/pendingChats";
import { avatarSrc } from "../lib/avatar";
import { afterBoot } from "../lib/afterBoot";

interface ConversationSummary {
  id: string;
  query: string;
  error?: string;
  created_at: string;
}

interface User {
  name: string;
  email: string;
  avatar_url: string;
  role: string;
}

interface Props {
  conversations: ConversationSummary[];
  onDelete: (id: string) => void;
  onBulkDelete: (ids: string[]) => void;
  onRename: (id: string, newName: string) => void;
  /** The sidebar is only mounted for a signed-in user. */
  user: User;
  isAdmin: boolean;
  profileIncomplete?: boolean;
}

/** The row's timestamp, as short as it can be and still mean something. The
 *  group heading above already says which stretch of time this is, so the row
 *  only has to place itself within it — and every character spent on "ago" is
 *  one taken off the title, which is the part being scanned. The full date is
 *  on the element's tooltip. */
function timeAgo(dateStr: string): string {
  const seconds = Math.floor((Date.now() - new Date(dateStr).getTime()) / 1000);
  if (seconds < 60) return "now";
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h`;
  const days = Math.floor(hours / 24);
  if (days < 30) return `${days}d`;
  return new Date(dateStr).toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

function fullDate(dateStr: string): string {
  const d = new Date(dateStr);
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleString();
}

/** Group conversations into time buckets (only when 5+ conversations) */
function groupByTime(conversations: ConversationSummary[]): { label: string; items: ConversationSummary[] }[] {
  if (conversations.length < 5) {
    return [{ label: "", items: conversations }];
  }

  const now = new Date();
  const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const yesterdayStart = todayStart - 86400000;
  const weekStart = todayStart - 7 * 86400000;
  const monthStart = todayStart - 30 * 86400000;

  const groups: Record<string, ConversationSummary[]> = {
    Today: [],
    Yesterday: [],
    "This week": [],
    "This month": [],
    Older: [],
  };

  for (const c of conversations) {
    const t = new Date(c.created_at).getTime();
    if (t >= todayStart) groups["Today"].push(c);
    else if (t >= yesterdayStart) groups["Yesterday"].push(c);
    else if (t >= weekStart) groups["This week"].push(c);
    else if (t >= monthStart) groups["This month"].push(c);
    else groups["Older"].push(c);
  }

  return Object.entries(groups)
    .filter(([, items]) => items.length > 0)
    .map(([label, items]) => ({ label, items }));
}

/** How many rows a time group shows before it offers the rest behind a click.
 *  A month of daily use puts a hundred rows under one heading, which buries
 *  every heading below it; this keeps each group scannable and the whole list
 *  navigable by its headings. */
const GROUP_PREVIEW = 8;

const COLLAPSED_KEY = "sidebar-collapsed-groups";

function readCollapsedGroups(): Set<string> {
  try {
    const raw = localStorage.getItem(COLLAPSED_KEY);
    if (!raw) return new Set();
    const parsed: unknown = JSON.parse(raw);
    return Array.isArray(parsed) ? new Set(parsed.filter((v): v is string => typeof v === "string")) : new Set();
  } catch { return new Set(); }
}

/** The sidebar's sections. The rail names them; the panel shows one of them at
 *  a time, full height, instead of stacking all of them into one column that
 *  scrolls three lists past each other. */
type Section = "library" | "discover" | "watching" | "chats" | "admin";


const SECTION_KEY = "sidebar-section";

/** Which section a route belongs to, or null for the routes that belong to
 *  none of them (settings, the static pages) — those leave the panel on
 *  whatever the reader last had open rather than resetting it. */
function sectionForPath(pathname: string): Section | null {
  if (pathname.startsWith("/console")) return "admin";
  if (pathname.startsWith("/library/citations") || pathname.startsWith("/library/author")) return "discover";
  if (pathname.startsWith(WATCHES_PATH)) return "watching";
  if (pathname.startsWith("/library")) return "library";
  if (pathname === "/" || pathname.startsWith("/search") || pathname.startsWith("/conversation")) return "chats";
  return null;
}

function readSection(pathname: string, isAdmin: boolean): Section {
  const fromPath = sectionForPath(pathname);
  if (fromPath) return fromPath;
  try {
    const stored = localStorage.getItem(SECTION_KEY);
    if (stored === "library" || stored === "discover" || stored === "watching" || stored === "chats") return stored;
    if (stored === "admin" && isAdmin) return stored;
  } catch { /* ignore */ }
  return "library";
}

/** Below this the rail would eat the working column, so it stays a hover
 *  drawer; at or above it a desktop window has room to hold it open. */
const WIDE_ENOUGH = 1280;

function isWideEnough(): boolean {
  return typeof window !== "undefined" && window.innerWidth >= WIDE_ENOUGH;
}

/** Pinned open by default on a wide display. The stored value is written only
 *  when the user pins or unpins the rail themselves, so an explicit choice
 *  always wins over the width default — and someone who has never touched it
 *  gets the rail already open instead of a sliver they have to hover. */
function getInitialPinned(): boolean {
  const stored = localStorage.getItem("sidebar-pinned");
  if (stored === "true") return true;
  if (stored === "false") return false;
  return isWideEnough();
}

/** An in-progress chat's row: its question and a quiet "answering" mark. */
function PendingRowText({ query }: { query: string }) {
  return (
    <div className="sidebar-item-text">
      <span className="sidebar-item-query">
        <span className="sidebar-pending__dot" aria-hidden="true" />
        <span className="sidebar-item-query__text">{query}</span>
      </span>
      <span className="sidebar-item-time">answering…</span>
    </div>
  );
}

/** The deployment's "What's new" in the account menu, with its dot. */
function WhatsNewMenuItem({ entry, onOpen }: { entry: WhatsNewEntry; onOpen: () => void }) {
  const location = useLocation();
  const open = () => { entry.markSeen(); onOpen(); };
  const content = (
    <>
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M12 3l1.8 4.9L19 9.7l-5.2 1.8L12 16.4l-1.8-4.9L5 9.7l5.2-1.8z" />
        <path d="M19 15l.7 1.8 1.8.7-1.8.7L19 20l-.7-1.8-1.8-.7 1.8-.7z" />
      </svg>
      {entry.label}
      {entry.unread && <span className="account-menu__dot" aria-hidden="true" />}
      {entry.unread && <span className="sr-only">, new</span>}
    </>
  );
  return entry.internal ? (
    <NavLink to={entry.href} state={overlayLinkState(location)} replace={isOverlayPath(location.pathname)} className="account-menu__item" role="menuitem" onClick={open}>
      {content}
    </NavLink>
  ) : (
    <a href={entry.href} target="_blank" rel="noopener noreferrer" className="account-menu__item" role="menuitem" onClick={open}>
      {content}
    </a>
  );
}

export default function ConversationSidebar({ conversations, onDelete, onBulkDelete, onRename, user, isAdmin, profileIncomplete = false }: Props) {
  const pendingChats = usePendingChats();
  // Accounts waiting for approval. Admin-only; the hook stays inert for
  // everyone else and polls nothing.
  const { count: pendingApprovals, attention } = usePendingApprovals(isAdmin);
  const { documents } = useLibraryScope();
  const { usage: storageUsage, refresh: refreshStorage } = useStorageUsage();
  const { credits: aiCredits } = useAICredits();

  // A paper arriving or leaving changes the footprint, and the reader is
  // looking straight at the meter when it happens — waiting out the poll
  // interval would leave it reading as stuck. The first document count is
  // skipped: the hook has already read the usage on mount.
  // Counting starts once the list has loaded: the empty list before boot data
  // arrives is not a change.
  const { loaded: documentsLoaded } = useDocuments();
  const knownDocCount = useRef<number | null>(null);
  useEffect(() => {
    if (!documentsLoaded) return;
    const previous = knownDocCount.current;
    knownDocCount.current = documents.length;
    if (previous !== null && previous !== documents.length) refreshStorage();
  }, [documents.length, documentsLoaded, refreshStorage]);
  const location = useLocation();
  const navigate = useNavigate();
  const [isExpanded, setIsExpanded] = useState(false);
  const [isPinned, setIsPinned] = useState(getInitialPinned);
  const [section, setSection] = useState<Section>(() => readSection(location.pathname, isAdmin));
  const [menuOpenId, setMenuOpenId] = useState<string | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameValue, setRenameValue] = useState("");
  const [selectMode, setSelectMode] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [confirmBulk, setConfirmBulk] = useState(false);
  const [menuPos, setMenuPos] = useState<{ top: number; left: number } | null>(null);
  const [searchQuery, setSearchQuery] = useState("");
  // Which time groups are folded away, and which have been asked to show
  // everything they hold. Collapsing is a preference and outlives the session;
  // "show all" is a scroll position and does not.
  const [collapsedGroups, setCollapsedGroups] = useState<Set<string>>(readCollapsedGroups);
  const [expandedGroups, setExpandedGroups] = useState<Set<string>>(() => new Set());
  const [pendingDeleteId, setPendingDeleteId] = useState<string | null>(null);
  const [accountMenuPos, setAccountMenuPos] = useState<{ bottom: number; left: number } | null>(null);
  const whatsNew = useWhatsNew();
  const [inboxOpen, setInboxOpen] = useState(false);
  const [modelPanelOpen, setModelPanelOpen] = useState(false);
  // The account menu and the inbox and model panels are portalled outside the aside, so
  // the pointer moving into either one reads as leaving the sidebar. Hold the
  // rail open while one is up, or it collapses out from under the thing the
  // user is reading.
  const overlayOpen = !!accountMenuPos || inboxOpen || modelPanelOpen;

  const pendingDeleteTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const sidebarRef = useRef<HTMLElement>(null);
  const pendingReturnHandler = useRef<((e: MouseEvent) => void) | null>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const triggerRefs = useRef<Map<string, HTMLButtonElement>>(new Map());
  const renameRef = useRef<HTMLInputElement>(null);
  const accountBtnRef = useRef<HTMLButtonElement>(null);
  const accountMenuRef = useRef<HTMLDivElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const isCancellingRename = useRef(false);
  const keepExpandedForKeyboard = useRef(false);

  const sidebarOpen = isExpanded || isPinned;

  // Pin/unpin, remembered. Writing here rather than in an effect on `isPinned`
  // keeps the width-derived default out of storage: only a deliberate toggle
  // becomes a stored preference.
  const togglePinned = useCallback(() => {
    setIsPinned((v) => {
      const next = !v;
      try { localStorage.setItem("sidebar-pinned", String(next)); } catch { /* ignore */ }
      return next;
    });
  }, []);

  /** Picked from the rail. Remembered, so a reader who works out of chats does
   *  not land in the library every time the app is opened on a route that
   *  belongs to neither. */
  // How many watched-for papers arrived since the reader last looked. Asked
  // once on load and again whenever the inbox gains an entry, which is when a
  // daily lookup has found something.
  const { unseen: watchUnseen } = useWatchlistState();
  useEffect(() => afterBoot(() => { void refreshWatchlistUnseen(); }), []);
  useUserEvents({ notifications: () => { void refreshWatchlistUnseen(); } });

  const chooseSection = useCallback((next: Section) => {
    setSection(next);
    try { localStorage.setItem(SECTION_KEY, next); } catch { /* ignore */ }
  }, []);

  // Navigating is choosing a section too: opening a collection is being in the
  // library, opening a chat is being in chats. The panel follows the page
  // rather than having to be pointed at it a second time.
  useEffect(() => {
    const next = sectionForPath(location.pathname);
    if (next) chooseSection(next);
  }, [location.pathname, chooseSection]);

  /** Closes the drawer behind a picked row, on a phone or an unpinned rail. */
  const closeDrawer = useCallback(() => {
    if (!isPinned) setIsExpanded(false);
  }, [isPinned]);

  const toggleGroup = useCallback((label: string) => {
    setCollapsedGroups((prev) => {
      const next = new Set(prev);
      if (next.has(label)) next.delete(label); else next.add(label);
      try { localStorage.setItem(COLLAPSED_KEY, JSON.stringify([...next])); } catch { /* ignore */ }
      return next;
    });
  }, []);

  const showWholeGroup = useCallback((label: string) => {
    setExpandedGroups((prev) => new Set(prev).add(label));
  }, []);

  // No stored preference yet: follow the window. Dragging a window wide enough
  // opens the rail; narrowing it hands the space back to the content.
  useEffect(() => {
    if (localStorage.getItem("sidebar-pinned") !== null) return;
    const onResize = () => setIsPinned(isWideEnough());
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  // Keyboard shortcut: Ctrl+B / Cmd+B to toggle pin
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key === "b") {
        e.preventDefault();
        togglePinned();
      }
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [togglePinned]);

  // Horizontal keyboard navigation can enter the collection panel while the
  // rail is collapsed, or while another rail section is selected. Reveal the
  // same panel a pointer would open and let the caller move focus into it.
  useEffect(() => {
    const revealLibrarySidebar = () => {
      keepExpandedForKeyboard.current = true;
      chooseSection("library");
      if (!isPinned) setIsExpanded(true);
    };
    window.addEventListener("workspace:focus-library-sidebar", revealLibrarySidebar);
    return () => window.removeEventListener("workspace:focus-library-sidebar", revealLibrarySidebar);
  }, [chooseSection, isPinned]);

  useEffect(() => {
    return () => { if (pendingDeleteTimer.current) clearTimeout(pendingDeleteTimer.current); };
  }, []);

  // Close dropdown on outside click or scroll
  useEffect(() => {
    if (!menuOpenId) return;
    const closeMenu = () => { setMenuOpenId(null); setMenuPos(null); setConfirmDeleteId(null); };
    const handleClick = (e: MouseEvent) => {
      const trigger = triggerRefs.current.get(menuOpenId);
      if (trigger && trigger.contains(e.target as Node)) return;
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) closeMenu();
    };
    const handleScroll = () => closeMenu();
    document.addEventListener("mousedown", handleClick);
    document.addEventListener("scroll", handleScroll, true);
    return () => {
      document.removeEventListener("mousedown", handleClick);
      document.removeEventListener("scroll", handleScroll, true);
    };
  }, [menuOpenId]);

  // ── Account menu ──────────────────────────────────────────
  // Its position is measured from the trigger at open time and stored, so the
  // stored position doubles as the open flag.
  const closeAccountMenu = useCallback(() => setAccountMenuPos(null), []);

  const toggleAccountMenu = useCallback(() => {
    if (accountMenuPos) {
      setAccountMenuPos(null);
      return;
    }
    const rect = accountBtnRef.current?.getBoundingClientRect();
    if (rect) {
      setAccountMenuPos({ bottom: window.innerHeight - rect.top + 8, left: rect.left });
    }
  }, [accountMenuPos]);

  useEffect(() => {
    if (!accountMenuPos) return;
    const onClick = (e: MouseEvent) => {
      const target = e.target as Node;
      if (accountMenuRef.current?.contains(target)) return;
      if (accountBtnRef.current?.contains(target)) return;
      closeAccountMenu();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        closeAccountMenu();
        accountBtnRef.current?.focus();
      }
    };
    document.addEventListener("mousedown", onClick);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onClick);
      document.removeEventListener("keydown", onKey);
    };
  }, [accountMenuPos, closeAccountMenu]);

  // Collapse sidebar when navigating (only if not pinned)
  useEffect(() => {
    setAccountMenuPos(null);
    const preserveForKeyboard = keepExpandedForKeyboard.current;
    keepExpandedForKeyboard.current = false;
    startTransition(() => {
      if (!isPinned && !preserveForKeyboard) setIsExpanded(false);
      setSearchQuery("");
    });
    if (!isPinned && !preserveForKeyboard && sidebarRef.current?.contains(document.activeElement)) {
      (document.activeElement as HTMLElement)?.blur();
    }
  }, [location.pathname, isPinned]);

  useEffect(() => {
    if (!sidebarOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !isPinned) setIsExpanded(false);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [sidebarOpen, isPinned]);

  // Handle mouse-leave: don't collapse when pinned or cursor exits via window edge
  const handleMouseLeave = useCallback((e: React.MouseEvent) => {
    if (isPinned || overlayOpen) return;
    // Leaving a portalled overlay is not leaving the rail — see onMouseEnter.
    if (!sidebarRef.current?.contains(e.target as Node)) return;
    if (!e.relatedTarget) {
      if (pendingReturnHandler.current) {
        document.removeEventListener("mousemove", pendingReturnHandler.current);
      }
      const onReturn = (ev: MouseEvent) => {
        pendingReturnHandler.current = null;
        if (sidebarRef.current && !sidebarRef.current.contains(ev.target as Node)) {
          setIsExpanded(false);
        }
      };
      pendingReturnHandler.current = onReturn;
      document.addEventListener("mousemove", onReturn, { once: true });
      return;
    }
    setIsExpanded(false);
  }, [isPinned, overlayOpen]);

  useEffect(() => {
    return () => {
      if (pendingReturnHandler.current) {
        document.removeEventListener("mousemove", pendingReturnHandler.current);
      }
    };
  }, []);

  useEffect(() => {
    if (renamingId && renameRef.current) {
      renameRef.current.focus();
      renameRef.current.select();
    }
  }, [renamingId]);

  const startRename = useCallback((id: string, currentQuery: string) => {
    setMenuOpenId(null);
    setRenamingId(id);
    setRenameValue(currentQuery);
  }, []);

  const submitRename = useCallback(() => {
    if (renamingId && renameValue.trim()) {
      onRename(renamingId, renameValue.trim());
    }
    setRenamingId(null);
    setRenameValue("");
  }, [renamingId, renameValue, onRename]);

  const handleDeleteClick = (id: string) => {
    if (confirmDeleteId === id) {
      setMenuOpenId(null);
      setConfirmDeleteId(null);
      setPendingDeleteId(id);
      if (pendingDeleteTimer.current) clearTimeout(pendingDeleteTimer.current);
      pendingDeleteTimer.current = setTimeout(() => {
        onDelete(id);
        setPendingDeleteId(null);
        pendingDeleteTimer.current = null;
      }, 4000);
    } else {
      setConfirmDeleteId(id);
    }
  };

  const undoDelete = useCallback(() => {
    if (pendingDeleteTimer.current) {
      clearTimeout(pendingDeleteTimer.current);
      pendingDeleteTimer.current = null;
    }
    setPendingDeleteId(null);
  }, []);

  const toggleSelect = (id: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const filteredConversations = searchQuery.trim()
    ? conversations.filter((c) =>
        c.query.toLowerCase().includes(searchQuery.trim().toLowerCase())
      )
    : conversations;

  const toggleSelectAll = () => {
    const allFilteredSelected = filteredConversations.every((c) => selected.has(c.id));
    if (allFilteredSelected) {
      setSelected((prev) => {
        const next = new Set(prev);
        filteredConversations.forEach((c) => next.delete(c.id));
        return next;
      });
    } else {
      setSelected((prev) => new Set([...prev, ...filteredConversations.map((c) => c.id)]));
    }
  };

  const exitSelectMode = () => {
    setSelectMode(false);
    setSelected(new Set());
    setConfirmBulk(false);
  };

  const handleBulkDelete = () => {
    if (!confirmBulk) {
      setConfirmBulk(true);
      return;
    }
    onBulkDelete(Array.from(selected));
    exitSelectMode();
  };

  const displayedConversations = pendingDeleteId
    ? filteredConversations.filter((c) => c.id !== pendingDeleteId)
    : filteredConversations;
  const allSelected = displayedConversations.length > 0 && displayedConversations.every((c) => selected.has(c.id));
  // A query is its own ordering. Bucketing four results under "Today" and
  // "Older" is more chrome than rows, so search answers with a flat list.
  const isSearching = searchQuery.trim().length > 0;
  const grouped = isSearching
    ? [{ label: "", items: displayedConversations }]
    : groupByTime(displayedConversations);

  const renderConversationItem = (c: ConversationSummary) => (
    <li
      key={c.id}
      className={`sidebar-item-wrapper${selectMode && selected.has(c.id) ? " selected" : ""}`}
    >
      {selectMode ? (
        <div
          className="sidebar-conversation-item sidebar-conversation-selectable"
          onClick={() => toggleSelect(c.id)}
        >
          <span className={`sidebar-custom-check${selected.has(c.id) ? " checked" : ""}`}>
            {selected.has(c.id) && (
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round">
                <polyline points="20 6 9 17 4 12" />
              </svg>
            )}
          </span>
          <div className="sidebar-item-text">
            <span className="sidebar-item-query">
              {c.error && <span className="sidebar-error-dot" role="img" aria-label="Failed" title="This answer failed" />}
              <span className="sidebar-item-query__text">{c.query}</span>
            </span>
            <span className="sidebar-item-time" title={fullDate(c.created_at)}>{timeAgo(c.created_at)}</span>
          </div>
        </div>
      ) : renamingId === c.id ? (
        <div className="sidebar-conversation-item sidebar-rename-row">
          <input
            ref={renameRef}
            className="sidebar-rename-input"
            value={renameValue}
            onChange={(e) => setRenameValue(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") submitRename();
              if (e.key === "Escape") {
                isCancellingRename.current = true;
                setRenamingId(null);
                setRenameValue("");
              }
            }}
            onBlur={() => {
              if (!isCancellingRename.current) submitRename();
              isCancellingRename.current = false;
            }}
          />
        </div>
      ) : (
        <>
          <NavLink
            to={`/conversation/${c.id}`}
            className={({ isActive }) =>
              `sidebar-conversation-item${isActive ? " active" : ""}`
            }
            onMouseEnter={() => prefetchConversation(c.id)}
            onFocus={() => prefetchConversation(c.id)}
          >
            <div className="sidebar-item-text">
              <span className="sidebar-item-query">
                {c.error && <span className="sidebar-error-dot" role="img" aria-label="Failed" title="This answer failed" />}
                <span className="sidebar-item-query__text">{c.query}</span>
              </span>
              <span className="sidebar-item-time" title={fullDate(c.created_at)}>{timeAgo(c.created_at)}</span>
            </div>
          </NavLink>

          {/* Three-dot menu — visible on active, hover, focus, and touch */}
          <div className="sidebar-menu-anchor">
            <button
              className={`sidebar-menu-trigger${menuOpenId === c.id ? " visible" : ""}`}
              ref={(el) => { if (el) triggerRefs.current.set(c.id, el); else triggerRefs.current.delete(c.id); }}
              onClick={(e) => {
                e.stopPropagation();
                if (menuOpenId === c.id) {
                  setMenuOpenId(null);
                  setMenuPos(null);
                } else {
                  const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
                  setMenuPos({ top: rect.bottom + 4, left: rect.right - 160 });
                  setMenuOpenId(c.id);
                }
                setConfirmDeleteId(null);
              }}
              title="More options"
              aria-label={`Options for "${c.query}"`}
            >
              <svg viewBox="0 0 24 24" fill="currentColor">
                <circle cx="12" cy="6" r="1.5" />
                <circle cx="12" cy="12" r="1.5" />
                <circle cx="12" cy="18" r="1.5" />
              </svg>
            </button>
          </div>
        </>
      )}
    </li>
  );

  const panelTitle =
    section === "library" ? "Library" : section === "discover" ? "Discovery" : section === "watching" ? "Watching" : section === "admin" ? "Admin" : "Chats";
  const panelCount =
    section === "library" ? documents.length : section === "chats" ? conversations.length : null;

  /** One section on the rail. The name is the tooltip and the accessible
   *  label — a 36px square has no room for it, and an icon nobody can name is
   *  not navigation. */
  const railButton = (key: Section, label: string, icon: ReactNode, onClick: () => void) => (
    <button
      type="button"
      key={key}
      className={`sidebar-rail__btn sidebar-rail__btn--${key}${section === key ? " active" : ""}`}
      onClick={onClick}
      title={label}
      aria-label={label}
      aria-current={section === key ? "true" : undefined}
    >
      {icon}
    </button>
  );

  return (
    <>
    <aside
      ref={sidebarRef}
      id="conversation-sidebar"
      className={`conversation-sidebar${sidebarOpen ? " expanded" : ""}${isPinned ? " pinned" : ""}`}
      onMouseEnter={(e) => {
        // The inbox panel and the account menu are portalled to <body> but are
        // still React descendants of this aside, and React fires enter/leave
        // along the React tree — so a pointer over one of them arrives here as
        // if it had entered the rail. Only a pointer actually inside the aside
        // should expand it.
        if (!sidebarRef.current?.contains(e.target as Node)) return;
        if (!isPinned) setIsExpanded(true);
      }}
      onMouseLeave={handleMouseLeave}
    >
      {/* ── The rail ──────────────────────────────────────────────
          App-level sections, and nothing else. It is the one column that is
          always on screen, so what sits on it is what you can always reach:
          the way home, a new question, the four sections, and the account.
          Everything a section contains is in the panel beside it. */}
      <nav className="sidebar-rail" aria-label="Sections" data-nav-zone="rail">
        {/* The way home, and the brand's one place in the app's chrome: the
            mark, in the corner where every app keeps its own. It is the only
            thing up here drawn in the brand amber, so it reads as the logo
            rather than as one more button. */}
        <Link
          to="/library"
          className="sidebar-rail__brand"
          onClick={() => chooseSection("library")}
          title="Amberglow"
          aria-label="Amberglow, your library"
        >
          <BrandMark className="sidebar-rail__brand-mark" />
        </Link>

        {/* Asking something is the app's first verb, so it is the first
            control under the mark: set apart with a frame and the amber of
            the glow on its icon, without a fill competing with the mark. */}
        <button
          type="button"
          className="sidebar-rail__new"
          onClick={() => {
            // Asking also brings the past-chats list up beside the page.
            chooseSection("chats");
            if (!isPinned) setIsExpanded(true);
            if (location.pathname !== "/search") navigate("/search");
          }}
          title="Ask"
          aria-label="Ask"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
          </svg>
        </button>

        <div className="sidebar-rail__group">
          {railButton(
            "library",
            "Library",
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20" />
              <path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z" />
            </svg>,
            () => { chooseSection("library"); navigate("/library"); },
          )}
          {railButton(
            "discover",
            "Discovery",
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <circle cx="12" cy="12" r="10" />
              <polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" />
            </svg>,
            () => { chooseSection("discover"); navigate("/library/citations"); },
          )}
          {/* Standing requests (topics watched, authors followed) and what
              they found. The dot says something arrived since the reader was
              last there; the inbox says what. */}
          <button
            type="button"
            className={`sidebar-rail__btn sidebar-rail__btn--watching${section === "watching" ? " active" : ""}`}
            onClick={() => { chooseSection("watching"); navigate(watchesUrl()); }}
            title={watchUnseen > 0 ? `Watching · ${watchUnseen} new ${watchUnseen === 1 ? "paper" : "papers"}` : "Watching"}
            aria-label={watchUnseen > 0 ? `Watching, ${watchUnseen} new ${watchUnseen === 1 ? "paper" : "papers"}` : "Watching"}
            aria-current={section === "watching" ? "true" : undefined}
          >
            <WatchMark />
            {watchUnseen > 0 && <span className="sidebar-rail__dot" aria-hidden="true" />}
          </button>
        </div>

        <div className="sidebar-rail__foot">
          {/* The admin console is a section of the app for an admin, with
              its pages in the panel like any other section. It sits with the
              account controls rather than the reading sections above: it is
              operator work, not part of using the library. */}
          {isAdmin && (
            <button
              type="button"
              className={`sidebar-rail__btn${section === "admin" ? " active" : ""}`}
              onClick={() => {
                chooseSection("admin");
                if (!isPinned) setIsExpanded(true);
                if (!location.pathname.startsWith("/console")) {
                  navigate(pendingApprovals > 0 ? "/console/users" : "/console");
                }
              }}
              {...preloadOnIntent(AdminConsole)}
              title={pendingApprovals > 0 ? `Admin · ${pendingApprovals} waiting for approval` : "Admin"}
              aria-label="Admin"
              aria-current={section === "admin" ? "true" : undefined}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
              </svg>
              {pendingApprovals > 0 && (
                <span className="sidebar-account__badge" aria-hidden="true" />
              )}
            </button>
          )}
          {/* The inbox keeps its own panel: it is a stack of events to clear,
              not a place you navigate to and stay in. Anchored at the bottom,
              directly above Settings. */}
          {/* The local model (Ollama only, admins only): whether the answer
              model is loaded and on the GPU, and how fast it has been. */}
          <ModelIndicator enabled={isAdmin} onOpenChange={setModelPanelOpen} />
          <NotificationInbox onOpenChange={setInboxOpen} />
          <NavLink
            to="/settings"
            {...preloadOnIntent(SettingsPage)}
            state={overlayLinkState(location)}
            replace={isOverlayPath(location.pathname)}
            className="sidebar-rail__btn"
            title="Settings"
            aria-label="Settings"
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <circle cx="12" cy="12" r="3" />
              <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
            </svg>
          </NavLink>

          {/* The account, and everything secondary hanging off it — the theme,
              the integrations, signing out. */}
          <button
            ref={accountBtnRef}
            type="button"
            className={`sidebar-rail__account${accountMenuPos ? " active" : ""}`}
            onClick={toggleAccountMenu}
            title={user.email || user.name}
            aria-label={whatsNew?.unread ? `Account: ${user.name}, new in ${whatsNew.label}` : `Account: ${user.name}`}
            aria-haspopup="menu"
            aria-expanded={!!accountMenuPos}
          >
            {user.avatar_url ? (
              <img
                src={avatarSrc(user.avatar_url)}
                alt=""
                className="sidebar-avatar"
                referrerPolicy="no-referrer"
              />
            ) : (
              /* Not every provider returns a picture, and a bare <img> with an
                 empty src renders the browser's broken-image glyph. */
              <span className="sidebar-avatar sidebar-avatar--initials" aria-hidden="true">
                {user.name.trim().charAt(0).toUpperCase() || "?"}
              </span>
            )}
            {whatsNew?.unread && <span className="sidebar-account__badge" aria-hidden="true" />}
          </button>
          {/* The dot is decorative; this is what a screen reader gets. */}
          {pendingApprovals > 0 && (
            <span className="sidebar-account__badge-label" role="status">
              {pendingApprovals === 1
                ? "1 account is waiting for approval"
                : `${pendingApprovals} accounts are waiting for approval`}
            </span>
          )}
        </div>
      </nav>

      {/* ── The panel ─────────────────────────────────────────────
          One section at a time, full height. */}
      <div className="sidebar-panel">
        {/* The wordmark beside the rail's mark, so the open sidebar reads as
            the lockup. Live text, set as brand/README.md specifies. */}
        <div className="sidebar-panel__brand-row">
          <span className="sidebar-panel__wordmark">amberglow</span>
          <button
            className={`sidebar-pin-btn${isPinned ? " active" : ""}`}
            onClick={togglePinned}
            title={isPinned ? "Unpin sidebar (Ctrl+B)" : "Pin sidebar (Ctrl+B)"}
            aria-label={isPinned ? "Unpin sidebar" : "Pin sidebar"}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              {isPinned ? (
                /* Filled pin */
                <path d="M12 17v5M9 3h6l1 7h1a2 2 0 010 4H7a2 2 0 010-4h1l1-7z" fill="currentColor" />
              ) : (
                /* Outline pin */
                <path d="M12 17v5M9 3h6l1 7h1a2 2 0 010 4H7a2 2 0 010-4h1l1-7z" />
              )}
            </svg>
          </button>
        </div>
        <div className="sidebar-panel__title-row">
          <h2 className="sidebar-panel__title">{panelTitle}</h2>
          {section !== "library" && panelCount !== null && panelCount > 0 && (
            <span className="sidebar-panel__count">{panelCount}</span>
          )}
          <div className="sidebar-panel__title-actions">
            {section === "chats" && conversations.length > 0 && (
              <button
                className={`sidebar-select-toggle${selectMode ? " active" : ""}`}
                onClick={selectMode ? exitSelectMode : () => setSelectMode(true)}
              >
                {selectMode ? "Done" : "Edit"}
              </button>
            )}
          </div>
        </div>

        {section === "library" && (
          <>
            <div className="sidebar-panel__body">
              <CollectionTree onPick={closeDrawer} />
            </div>
            <WorkspaceBootstrap conversationCount={conversations.length} profileIncomplete={profileIncomplete} />
          </>
        )}

        {section === "discover" && <SidebarDiscoverPanel onPick={closeDrawer} />}

        {section === "watching" && <SidebarWatchesPanel onPick={closeDrawer} />}

        {section === "admin" && isAdmin && (
          <SidebarAdminPanel attention={attention} onPick={closeDrawer} />
        )}

        {section === "chats" && pendingChats.length > 0 && (
          <ul className="sidebar-pending" aria-label="Answers in progress">
            {pendingChats.map((p) => (
              <li key={p.key} className="sidebar-item-wrapper">
                {p.id && p.detached ? (
                  <NavLink
                    to={`/conversation/${p.id}`}
                    className={({ isActive }) => `sidebar-conversation-item sidebar-pending__item${isActive ? " active" : ""}`}
                  >
                    <PendingRowText query={p.query} />
                  </NavLink>
                ) : (
                  <div className="sidebar-conversation-item sidebar-pending__item">
                    <PendingRowText query={p.query} />
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}

        {section === "chats" && (
          conversations.length > 0 || pendingChats.length > 0 ? (
            <>
              {/* Search input — only when the list is long enough to warrant it */}
              {conversations.length >= 8 && (
                <div className="sidebar-search-row">
                  <div className="sidebar-search-input-wrap">
                    <svg className="sidebar-search-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <circle cx="11" cy="11" r="8" />
                      <line x1="21" y1="21" x2="16.65" y2="16.65" />
                    </svg>
                    <input
                      ref={searchRef}
                      className="sidebar-search-input"
                      type="text"
                      placeholder="Search chats…"
                      value={searchQuery}
                      onChange={(e) => setSearchQuery(e.target.value)}
                      onKeyDown={(e) => { if (e.key === "Escape") setSearchQuery(""); }}
                    />
                    {searchQuery && (
                      <button className="sidebar-search-clear" onClick={() => setSearchQuery("")} title="Clear search">
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
                          <line x1="18" y1="6" x2="6" y2="18" />
                          <line x1="6" y1="6" x2="18" y2="18" />
                        </svg>
                      </button>
                    )}
                  </div>
                  {isSearching && filteredConversations.length > 0 && (
                    <span className="sidebar-search-count">
                      {filteredConversations.length} of {conversations.length}
                    </span>
                  )}
                </div>
              )}

              {/* Select-all bar */}
              {selectMode && (
                <div className="sidebar-select-bar">
                  <label className="sidebar-select-all" onClick={toggleSelectAll}>
                    <span className={`sidebar-custom-check${allSelected ? " checked" : ""}`}>
                      {allSelected && (
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round">
                          <polyline points="20 6 9 17 4 12" />
                        </svg>
                      )}
                    </span>
                    <span>Select all</span>
                  </label>
                </div>
              )}

              {/* Conversation list. Time groups are headings you can fold, and
                  each one shows a readable slice before offering the rest —
                  a year of history is otherwise one unbroken column of rows. */}
              <ul className="sidebar-list">
                {filteredConversations.length === 0 && isSearching ? (
                  <li className="sidebar-search-empty">No results for &ldquo;{searchQuery.trim()}&rdquo;</li>
                ) : (
                  grouped.map((group) => {
                    const collapsed = !!group.label && collapsedGroups.has(group.label);
                    const showAll = !group.label || expandedGroups.has(group.label);
                    const shown = showAll ? group.items : group.items.slice(0, GROUP_PREVIEW);
                    const rest = group.items.length - shown.length;
                    return (
                      <li key={group.label || "all"} className="sidebar-group">
                        {group.label && (
                          <button
                            type="button"
                            className={`sidebar-group-label${collapsed ? " collapsed" : ""}`}
                            onClick={() => toggleGroup(group.label)}
                            aria-expanded={!collapsed}
                          >
                            <svg className="sidebar-group-chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                              <polyline points="6 9 12 15 18 9" />
                            </svg>
                            <span className="sidebar-group-name">{group.label}</span>
                            {/* A count the open group already shows row by
                                row is noise when it is "1". Folded, it is
                                the only sign of what is inside. */}
                            {(collapsed || group.items.length > 1) && (
                              <span className="sidebar-group-count">{group.items.length}</span>
                            )}
                          </button>
                        )}
                        {!collapsed && (
                          <>
                            <ul className="sidebar-group-list">
                              {shown.map(renderConversationItem)}
                            </ul>
                            {rest > 0 && (
                              <button
                                type="button"
                                className="sidebar-group-more"
                                onClick={() => showWholeGroup(group.label)}
                              >
                                Show {rest} more
                              </button>
                            )}
                          </>
                        )}
                      </li>
                    );
                  })
                )}
              </ul>

              {/* Bulk action bar */}
              {selectMode && selected.size > 0 && (
                <div className="sidebar-bulk-bar">
                  <button
                    className={`sidebar-bulk-delete-btn${confirmBulk ? " confirm" : ""}`}
                    onClick={handleBulkDelete}
                  >
                    {confirmBulk
                      ? `Confirm delete ${selected.size} item${selected.size > 1 ? "s" : ""}`
                      : `Delete ${selected.size} item${selected.size > 1 ? "s" : ""}`}
                  </button>
                </div>
              )}
            </>
          ) : (
            <div className="sidebar-empty-state">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
                <path d="M21 15a2 2 0 01-2 2H7l-4 4V5a2 2 0 012-2h14a2 2 0 012 2z" />
              </svg>
              <span>No questions asked yet.</span>
            </div>
          )
        )}

        {/* Below every section, because the limit is on the account rather
            than on the shelf being looked at. */}
        <UsageMeter usage={storageUsage} credits={aiCredits} />
        <ReportBugLink />
      </div>

      {/* Undo-delete toast */}
      {pendingDeleteId && (
        <div className="sidebar-undo-toast" role="status">
          <span>Conversation deleted</span>
          <button className="sidebar-undo-toast__btn" onClick={undoDelete}>Undo</button>
        </div>
      )}

      {/* Dropdown rendered via portal so it's not clipped by overflow */}
      {menuOpenId && menuPos && createPortal(
        <div
          className="sidebar-dropdown"
          ref={menuRef}
          style={{ top: menuPos.top, left: menuPos.left }}
        >
          <button
            className="sidebar-dropdown-item"
            onClick={() => {
              const conv = conversations.find((c) => c.id === menuOpenId);
              if (conv) startRename(menuOpenId, conv.query);
            }}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <path d="M17 3a2.83 2.83 0 114 4L7.5 20.5 2 22l1.5-5.5L17 3z" />
            </svg>
            Rename
          </button>
          <div className="sidebar-dropdown-sep" />
          <button
            className={`sidebar-dropdown-item sidebar-dropdown-item--danger${confirmDeleteId === menuOpenId ? " confirm" : ""}`}
            onClick={() => handleDeleteClick(menuOpenId)}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <polyline points="3 6 5 6 21 6" />
              <path d="M19 6l-1 14H6L5 6" />
              <path d="M10 11v6" />
              <path d="M14 11v6" />
              <path d="M9 6V4h6v2" />
            </svg>
            {confirmDeleteId === menuOpenId ? "Confirm delete" : "Delete"}
          </button>
        </div>,
        document.body
      )}
    </aside>

    {/* Account menu — portalled so the sidebar's overflow can't clip it, and
        anchored above its trigger because it opens from the bottom row. */}
    {accountMenuPos && createPortal(
      <div
        className="account-menu"
        ref={accountMenuRef}
        role="menu"
        aria-label="Account"
        style={{ bottom: accountMenuPos.bottom, left: accountMenuPos.left }}
      >
        <div className="account-menu__identity">
          <span className="account-menu__name">{user.name}</span>
          {user.email && <span className="account-menu__email">{user.email}</span>}
        </div>

        <div className="account-menu__sep" />

        <NavLink
          to="/settings"
          {...preloadOnIntent(SettingsPage)}
          state={overlayLinkState(location)}
          replace={isOverlayPath(location.pathname)}
          className="account-menu__item"
          role="menuitem"
          onClick={closeAccountMenu}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <circle cx="12" cy="12" r="3" />
            <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
          </svg>
          Settings
        </NavLink>

        {/* The toggle cycles system → light → dark, so it stays a control in
            the row rather than becoming three menu items. */}
        <div className="account-menu__row">
          <span className="account-menu__row-label">Theme</span>
          <ThemeToggle />
        </div>

        <div className="account-menu__sep" />

        <NavLink to="/mcp" {...preloadOnIntent(McpServer)} state={overlayLinkState(location)} replace={isOverlayPath(location.pathname)} className="account-menu__item" role="menuitem" onClick={closeAccountMenu}>
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2" />
          </svg>
          MCP server
        </NavLink>
        <NavLink to="/extension" {...preloadOnIntent(ExtensionPage)} state={overlayLinkState(location)} replace={isOverlayPath(location.pathname)} className="account-menu__item" role="menuitem" onClick={closeAccountMenu}>
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
            <polyline points="14 2 14 8 20 8" />
            <line x1="12" y1="18" x2="12" y2="12" />
            <polyline points="9 15 12 12 15 15" />
          </svg>
          Browser extension
        </NavLink>
        {(hosted.pages ?? []).filter((p) => p.menuLabel).map((p) => (
          <NavLink key={p.path} to={p.path} state={overlayLinkState(location)} replace={isOverlayPath(location.pathname)} className="account-menu__item" role="menuitem" onClick={closeAccountMenu}>
            {p.icon}
            {p.menuLabel}
          </NavLink>
        ))}
        {whatsNew && <WhatsNewMenuItem entry={whatsNew} onOpen={closeAccountMenu} />}
        <NavLink to="/licenses" state={overlayLinkState(location)} replace={isOverlayPath(location.pathname)} className="account-menu__item" role="menuitem" onClick={closeAccountMenu}>
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <polyline points="16 18 22 12 16 6" />
            <polyline points="8 6 2 12 8 18" />
          </svg>
          Open-source licenses
        </NavLink>

        <div className="account-menu__sep" />

        <a href="/api/auth/logout" className="account-menu__item account-menu__item--danger" role="menuitem">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
            <polyline points="16 17 21 12 16 7" />
            <line x1="21" y1="12" x2="9" y2="12" />
          </svg>
          Log out
        </a>
      </div>,
      document.body
    )}

    </>
  );
}
