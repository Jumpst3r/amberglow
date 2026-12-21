import { useEffect, useRef, useState } from "react";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { useNotificationsState } from "../hooks/NotificationsContext";
import { DISCOVER_PATH, discoverSegmentOf, discoverTabTarget } from "../lib/discoverSegment";
import { useDiscoveryOverview } from "../lib/discoveryOverview";
import { refreshWatchlistUnseen, useWatchlistState } from "../lib/watchlistStore";
import { afterBoot } from "../lib/afterBoot";
import { useWhatsNew } from "../lib/whatsNew";

/* Bottom tab bar — phones only (hidden at >= 768px by CSS).
 *
 * This is the app's navigation on a phone, not a shortcut to it: the sidebar
 * is not rendered at this width at all. Three destinations people move
 * between constantly, the inbox, and everything else (chats, collections,
 * settings, admin, MCP, extension) behind the fifth tab, which opens the
 * navigation screens in MobileMenu.
 *
 * Both panel tabs ask for their screen by event rather than lifting its open
 * state into App — the same pattern the profile nudge uses to open
 * Settings.
 *
 * Discover is one screen narrowed by chips (DiscoverPhoneShell) and leads
 * back to whichever chip was open last. Its dot counts both sources: papers
 * the reader's topics and authors turned up since they last looked at
 * Watching, and papers that arrived in a collection since its feed was last
 * open (known once the tab has been visited this session). */

const IconLibrary = () => (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20" />
    <path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z" />
  </svg>
);

const IconAsk = () => (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <circle cx="11" cy="11" r="7" />
    <line x1="21" y1="21" x2="16.65" y2="16.65" />
  </svg>
);

const IconInbox = () => (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M18 8a6 6 0 0 0-12 0c0 7-3 9-3 9h18s-3-2-3-9" />
    <path d="M13.73 21a2 2 0 0 1-3.46 0" />
  </svg>
);

const IconDiscover = () => (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <circle cx="12" cy="12" r="9" />
    <polygon points="15.5 8.5 10.5 10.5 8.5 15.5 13.5 13.5 15.5 8.5" />
  </svg>
);

const IconMore = () => (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <line x1="3" y1="6" x2="21" y2="6" />
    <line x1="3" y1="12" x2="21" y2="12" />
    <line x1="3" y1="18" x2="21" y2="18" />
  </svg>
);

const TABS = [
  { to: "/library", label: "Library", Icon: IconLibrary },
  { to: "/search", label: "Ask", Icon: IconAsk },
  { to: DISCOVER_PATH, label: "Discover", Icon: IconDiscover },
];

/** Where each tab was scrolled to when it was left, so coming back to it
 *  lands where you were rather than at the top (native tabs keep their own
 *  state; a web route forgets it). Module-level: it outlives the bar's own
 *  remounts and is meaningless across reloads anyway. */
const scrollByTab = new Map<string, number>();

/** Wait for the destination to render enough height, then scroll. The
 *  library renders in batches, so a deep offset may need a moment. */
function restoreScroll(y: number) {
  let tries = 0;
  const step = () => {
    const room = document.documentElement.scrollHeight - window.innerHeight;
    if (room >= y || tries++ > 20) { window.scrollTo(0, Math.min(y, Math.max(0, room))); return; }
    window.setTimeout(step, 50);
  };
  requestAnimationFrame(step);
}

export default function MobileTabBar() {
  const location = useLocation();
  const navigate = useNavigate();
  const { unread } = useNotificationsState();
  const whatsNew = useWhatsNew();
  const whatsNewUnread = !!whatsNew?.unread;
  const { unseen: watchUnseen } = useWatchlistState();
  const overview = useDiscoveryOverview();
  const discoverNew = watchUnseen + (overview.data?.new_total ?? 0);
  useEffect(() => afterBoot(() => { void refreshWatchlistUnseen(); }), []);

  // NavLink's own matching would light Library up for every /library/* route,
  // so the deeper tabs win on their own prefix and Library takes the rest.
  const path = location.pathname;
  // A screen opened from the bar (MobileMenu) covers the page, so while one is
  // up its own tab is the lit one.
  const [menuScreen, setMenuScreen] = useState<string | null>(null);
  useEffect(() => {
    const onScreen = (e: Event) => setMenuScreen((e as CustomEvent<string | null>).detail ?? null);
    window.addEventListener("mobilemenu:screen", onScreen);
    return () => window.removeEventListener("mobilemenu:screen", onScreen);
  }, []);
  const routeTab =
    // Both halves of Discover light its tab.
    (discoverSegmentOf(path) ? DISCOVER_PATH : null) ??
    TABS.slice(1).find((t) => path.startsWith(t.to))?.to ??
    (path.startsWith("/library") ? "/library" : path === "/search" ? "/search" : path.startsWith("/settings") ? "more" : null);
  // The collections screen is the library's shelf switcher (its title opens
  // it), so it lights Library rather than More.
  const activeTab = menuScreen === "inbox" ? "inbox"
    : menuScreen === "collections" ? "/library"
    : menuScreen ? "more" : routeTab;

  // Restore a tab's scroll position when the route arrives back on it.
  const pendingRestore = useRef<string | null>(null);
  useEffect(() => {
    const tab = pendingRestore.current;
    if (!tab || routeTab !== tab) return;
    pendingRestore.current = null;
    const y = scrollByTab.get(tab);
    if (y) restoreScroll(y);
  }, [routeTab]);

  const onTabClick = (e: React.MouseEvent, to: string) => {
    if (menuScreen) {
      // A screen is over the page: the tap goes back to the page itself. The
      // route may not change (the screen sits over this very tab), so the
      // menu is told directly rather than left to notice a navigation.
      window.dispatchEvent(new Event("mobilemenu:close"));
      return;
    }
    if (activeTab === to) {
      // Re-tap: first to the top, then (already there) back to the tab's root.
      e.preventDefault();
      if (window.scrollY > 4) {
        const reduce = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
        window.scrollTo({ top: 0, behavior: reduce ? "auto" : "smooth" });
      } else if (to === "/library") {
        window.dispatchEvent(new Event("library:scope-root"));
        if (path !== "/library") navigate("/library");
      } else if (to === DISCOVER_PATH) {
        // Back to the tab's root: the front page of every source.
        if (path !== DISCOVER_PATH || location.search) navigate(DISCOVER_PATH, { replace: true });
      } else if (path !== to) {
        navigate(to);
      }
      return;
    }
    if (routeTab) scrollByTab.set(routeTab, window.scrollY);
    pendingRestore.current = to;
  };

  return (
    <nav className="mobile-tabbar" aria-label="Primary">
      {TABS.map(({ to, label, Icon }) => (
        <NavLink
          key={to}
          // Discover reopens whichever of its halves was open last.
          to={to === DISCOVER_PATH ? discoverTabTarget() : to}
          className={`mobile-tabbar__tab${activeTab === to ? " mobile-tabbar__tab--active" : ""}`}
          onClick={(e) => onTabClick(e, to)}
          aria-current={activeTab === to ? "page" : undefined}
          aria-label={to === DISCOVER_PATH && discoverNew > 0 ? `${label}, ${discoverNew} new` : undefined}
        >
          <span className="mobile-tabbar__icon">
            <Icon />
            {to === DISCOVER_PATH && discoverNew > 0 && <span className="mobile-tabbar__dot mobile-tabbar__dot--discover" aria-hidden="true" />}
          </span>
          <span className="mobile-tabbar__label">{label}</span>
        </NavLink>
      ))}
      {/* The inbox is a screen, not a route, so it is a button that asks for
          it — same as "More" below. */}
      <button
        type="button"
        className={`mobile-tabbar__tab${activeTab === "inbox" ? " mobile-tabbar__tab--active" : ""}`}
        onClick={() => window.dispatchEvent(new Event("notifications:open"))}
        aria-label={unread > 0 ? `Inbox, ${unread} unread` : "Inbox"}
      >
        <span className="mobile-tabbar__icon">
          <IconInbox />
          {unread > 0 && <span className="mobile-tabbar__dot" aria-hidden="true" />}
        </span>
        <span className="mobile-tabbar__label">Inbox</span>
      </button>
      <button
        type="button"
        className={`mobile-tabbar__tab${activeTab === "more" ? " mobile-tabbar__tab--active" : ""}`}
        onClick={() => window.dispatchEvent(new Event("mobilemenu:toggle"))}
        aria-label={whatsNewUnread ? `More, new in ${whatsNew!.label}` : "More"}
      >
        <span className="mobile-tabbar__icon">
          <IconMore />
          {whatsNewUnread && <span className="mobile-tabbar__dot" aria-hidden="true" />}
        </span>
        <span className="mobile-tabbar__label">More</span>
      </button>
    </nav>
  );
}
