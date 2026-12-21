import { useCallback, useEffect, useState, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { EMPTY_SCOPE } from "../../lib/chatScope";
import MobileScreen from "./MobileScreen";
import ErrorBoundary from "../ErrorBoundary";
import ThemeToggle from "../ThemeToggle";
import { useBackDismiss } from "../../hooks/useBackDismiss";
import UsageMeter from "../UsageMeter";
import { bugReportUrl } from "../../lib/bugReportTarget";
import CollectionTree from "../library/CollectionTree";
import { ClearNotificationsButton, NotificationFeed } from "../NotificationInbox";
import { useNotificationsState } from "../../hooks/NotificationsContext";
import { hosted } from "../../ext";
import { usePendingApprovals } from "../../hooks/usePendingApprovals";
import { useStorageUsage } from "../../hooks/useStorageUsage";
import { useAICredits } from "../../hooks/useAICredits";
import { timeAgo } from "../../lib/timeAgo";
import { avatarSrc } from "../../lib/avatar";
import { useWhatsNew } from "../../lib/whatsNew";

/**
 * Everything the phone's tab bar does not carry, as a stack of screens: a
 * list of destinations and a way back.
 *
 * "More" in the tab bar lands on the root screen, "Inbox" jumps straight to
 * the inbox screen. Both arrive by window event, so the tab bar stays a pure
 * list of destinations and this owns all of the state behind them.
 */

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
  user: User;
  isAdmin: boolean;
  conversations: ConversationSummary[];
  onDeleteConversation: (id: string) => void;
}

type Screen = "root" | "chats" | "inbox" | "collections";

const TITLES: Record<Screen, string> = {
  root: "Menu",
  chats: "Chats",
  inbox: "Inbox",
  collections: "Collections",
};

const IconChevron = () => (
  <svg className="mrow__chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <polyline points="9 18 15 12 9 6" />
  </svg>
);

/** One row of a settings-style list: icon, label, optional value, chevron. */
function Row({ icon, label, value, badge, dot, onClick, danger }: {
  icon: ReactNode;
  label: string;
  value?: string;
  badge?: number;
  /** Something unseen behind the row, without a count. */
  dot?: boolean;
  onClick: () => void;
  danger?: boolean;
}) {
  return (
    <button type="button" className={`mrow${danger ? " mrow--danger" : ""}`} onClick={onClick}>
      <span className="mrow__icon" aria-hidden="true">{icon}</span>
      <span className="mrow__label">{label}</span>
      {dot && <span className="mrow__dot" aria-hidden="true" />}
      {dot && <span className="sr-only">, new</span>}
      {badge !== undefined && badge > 0 && <span className="mrow__badge">{badge}</span>}
      {value && <span className="mrow__value">{value}</span>}
      <IconChevron />
    </button>
  );
}

const Stroke = ({ children }: { children: ReactNode }) => (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    {children}
  </svg>
);

export default function MobileMenu({ user, isAdmin, conversations, onDeleteConversation }: Props) {
  const [stack, setStack] = useState<Screen[]>([]);
  const navigate = useNavigate();
  const location = useLocation();
  const { refresh, markAllSeen } = useNotificationsState();
  const { usage } = useStorageUsage();
  const { credits } = useAICredits();
  const { count: pendingApprovals } = usePendingApprovals(isAdmin);
  const whatsNew = useWhatsNew();

  const screen = stack.length > 0 ? stack[stack.length - 1] : null;

  const close = useCallback(() => setStack([]), []);
  const push = useCallback((next: Screen) => setStack((s) => [...s, next]), []);
  const pop = useCallback(() => setStack((s) => s.slice(0, -1)), []);
  // One history entry per screen: back pops the top screen, the way the
  // chevron in the bar does.
  useBackDismiss(stack.length, pop);
  // The tab bar lights the tab this screen belongs to (Inbox, or More for the
  // rest) rather than the route still showing underneath.
  useEffect(() => {
    window.dispatchEvent(new CustomEvent("mobilemenu:screen", { detail: screen }));
  }, [screen]);

  // The tab bar asks for these by event rather than lifting the state up into
  // App — the same pattern the profile nudge uses to open Settings.
  useEffect(() => {
    const openMore = () => setStack((s) => (s.length > 0 ? [] : ["root"]));
    const openInbox = () => {
      setStack((s) => (s[s.length - 1] === "inbox" ? [] : ["inbox"]));
      refresh();
      markAllSeen();
    };
    // The ask screen's "See all" lands on the chat list, with the menu
    // underneath so Back reads the same as arriving there through More.
    const openChats = () => setStack(["root", "chats"]);
    // The library's title asks for this: switching shelves is the library's
    // own navigation, one tap from the list rather than three through More.
    const openCollections = () => setStack(["collections"]);
    window.addEventListener("mobilemenu:collections", openCollections);
    window.addEventListener("mobilemenu:close", close);
    window.addEventListener("mobilemenu:toggle", openMore);
    window.addEventListener("notifications:open", openInbox);
    window.addEventListener("mobilemenu:chats", openChats);
    return () => {
      window.removeEventListener("mobilemenu:toggle", openMore);
      window.removeEventListener("notifications:open", openInbox);
      window.removeEventListener("mobilemenu:chats", openChats);
      window.removeEventListener("mobilemenu:collections", openCollections);
      window.removeEventListener("mobilemenu:close", close);
    };
  }, [refresh, markAllSeen, close]);

  // Navigating anywhere closes the stack: the destination is the point, and a
  // menu still standing over it is one more thing to dismiss.
  useEffect(() => { close(); }, [location.pathname, close]);

  const go = useCallback((to: string) => { close(); navigate(to); }, [close, navigate]);

  if (!screen) return null;

  const root = (
    <>
      <button type="button" className="maccount" onClick={() => go("/settings/profile")}>
        {user.avatar_url ? (
          <img className="maccount__avatar" src={avatarSrc(user.avatar_url)} alt="" referrerPolicy="no-referrer" />
        ) : (
          <span className="maccount__avatar maccount__avatar--initials" aria-hidden="true">
            {user.name.trim().charAt(0).toUpperCase() || "?"}
          </span>
        )}
        <span className="maccount__text">
          <span className="maccount__name">{user.name}</span>
          <span className="maccount__email">{user.email}</span>
        </span>
        <IconChevron />
      </button>

      {/* The one thing people start rather than navigate to, as a big target
          above the list. Upload (the library header's "+") and the inbox (a
          tab of its own) are deliberately not repeated here. */}
      <div className="mquick">
        {/* A new chat starts from the whole library, not from the last
            chat's scope (App adopts a scope handed over). */}
        <button type="button" className="mquick__btn mquick__btn--primary" onClick={() => { close(); navigate("/search", { state: { scope: EMPTY_SCOPE } }); }}>
          <Stroke><line x1="12" y1="5" x2="12" y2="19" /><line x1="5" y1="12" x2="19" y2="12" /></Stroke>
          New chat
        </button>
      </div>

      <section className="mgroup">
        <h3 className="mgroup__title">Library</h3>
        <Row
          label="Collections"
          onClick={() => push("collections")}
          icon={<Stroke><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" /></Stroke>}
        />
        <Row
          label="Chats"
          value={conversations.length > 0 ? String(conversations.length) : undefined}
          onClick={() => push("chats")}
          icon={<Stroke><circle cx="12" cy="12" r="9" /><polyline points="12 7 12 12 15.5 14" /></Stroke>}
        />
      </section>

      <section className="mgroup">
        <h3 className="mgroup__title">App</h3>
        <Row
          label="Settings"
          onClick={() => go("/settings")}
          icon={<Stroke><circle cx="12" cy="12" r="3" /><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" /></Stroke>}
        />
        <Row
          label="Browser extension"
          onClick={() => go("/extension")}
          icon={<Stroke><path d="M4 7h5V5.5a2.5 2.5 0 0 1 5 0V7h5v5h1.5a2.5 2.5 0 0 1 0 5H19v3H4z" /></Stroke>}
        />
        <Row
          label="MCP server"
          onClick={() => go("/mcp")}
          icon={<Stroke><rect x="3" y="4" width="18" height="12" rx="2" /><line x1="8" y1="20" x2="16" y2="20" /><line x1="12" y1="16" x2="12" y2="20" /></Stroke>}
        />
        {(hosted.pages ?? []).filter((p) => p.menuLabel).map((p) => (
          <Row key={p.path} label={p.menuLabel!} onClick={() => go(p.path)} icon={p.icon} />
        ))}
        {whatsNew && (
          <Row
            label={whatsNew.label}
            dot={whatsNew.unread}
            onClick={() => {
              whatsNew.markSeen();
              if (whatsNew.internal) go(whatsNew.href);
              else window.open(whatsNew.href, "_blank", "noopener,noreferrer");
            }}
            icon={<Stroke><path d="M12 3l1.8 4.9L19 9.7l-5.2 1.8L12 16.4l-1.8-4.9L5 9.7l5.2-1.8z" /><path d="M19 15l.7 1.8 1.8.7-1.8.7L19 20l-.7-1.8-1.8-.7 1.8-.7z" /></Stroke>}
          />
        )}
        {bugReportUrl() && (
          <Row
            label="Report a bug"
            onClick={() => window.open(bugReportUrl()!, "_blank", "noopener,noreferrer")}
            icon={<Stroke><path d="M9 7.13v-1a3 3 0 1 1 6 0v1" /><path d="M12 20c-3.3 0-6-2.7-6-6v-3a4 4 0 0 1 4-4h4a4 4 0 0 1 4 4v3c0 3.3-2.7 6-6 6M12 20v-9" /><path d="M6 13H2M22 13h-4" /></Stroke>}
          />
        )}
        <Row
          label="Open-source licenses"
          onClick={() => go("/licenses")}
          icon={<Stroke><polyline points="16 18 22 12 16 6" /><polyline points="8 6 2 12 8 18" /></Stroke>}
        />
        {isAdmin && (
          <Row
            label="Admin console"
            badge={pendingApprovals}
            onClick={() => go("/console")}
            icon={<Stroke><path d="M12 3l8 4v5c0 4.4-3.4 8.3-8 9-4.6-.7-8-4.6-8-9V7z" /></Stroke>}
          />
        )}
        <div className="mrow mrow--static">
          <span className="mrow__icon" aria-hidden="true">
            <Stroke><circle cx="12" cy="12" r="4" /><line x1="12" y1="2" x2="12" y2="4" /><line x1="12" y1="20" x2="12" y2="22" /><line x1="2" y1="12" x2="4" y2="12" /><line x1="20" y1="12" x2="22" y2="12" /></Stroke>
          </span>
          <span className="mrow__label">Appearance</span>
          <ThemeToggle />
        </div>
      </section>

      {/* Storage closes the list rather than being pinned over it, where it
          would hide the groups on a short phone. */}
      <section className="mgroup mstorage" aria-label="Storage and AI credits">
        <UsageMeter usage={usage} credits={credits} />
      </section>

      <a className="msignout" href="/api/auth/logout">
        <Stroke><path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" /><polyline points="16 17 21 12 16 7" /><line x1="21" y1="12" x2="9" y2="12" /></Stroke>
        Sign out
      </a>
    </>
  );

  const chats = conversations.length === 0 ? (
    <div className="mempty">
      <p className="mempty__title">No chats yet</p>
      <p className="mempty__hint">Ask a question and it will be waiting here.</p>
      <button type="button" className="mquick__btn mquick__btn--primary" onClick={() => go("/search")}>
        Ask something
      </button>
    </div>
  ) : (
    <ul className="mchats">
      {conversations.map((c) => (
        <li key={c.id} className="mchats__item">
          <button type="button" className="mchats__open" onClick={() => go(`/conversation/${c.id}`)}>
            <span className="mchats__query">{c.query || "Untitled"}</span>
            <span className="mchats__time">{timeAgo(c.created_at)}</span>
          </button>
          <button
            type="button"
            className="mchats__delete"
            onClick={() => onDeleteConversation(c.id)}
            aria-label={`Delete chat: ${c.query || "Untitled"}`}
          >
            <Stroke><polyline points="3 6 5 6 21 6" /><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" /><path d="M10 11v6M14 11v6" /></Stroke>
          </button>
        </li>
      ))}
    </ul>
  );

  return (
    <MobileScreen
      open
      title={TITLES[screen]}
      onBack={stack.length > 1 ? pop : undefined}
      onClose={close}
      className={`mscreen--${screen}`}
      actions={screen === "inbox" ? <ClearNotificationsButton className="mscreen__action" /> : undefined}
    >
      {screen === "root" && root}
      {screen === "chats" && chats}
      {screen === "inbox" && <div className="minbox"><ErrorBoundary label="Inbox" variant="inline"><NotificationFeed onNavigate={close} /></ErrorBoundary></div>}
      {screen === "collections" && (
        <div className="mcollections">
          <CollectionTree variant="sheet" onPick={close} />
        </div>
      )}
    </MobileScreen>
  );
}
