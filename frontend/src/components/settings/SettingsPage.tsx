import { useCallback, useEffect, useMemo, useRef, useState } from "react";
// Settings styles ride with the pages that use them (see styles/README.md).
import "../../styles/23-settings.css";
import { useLocation, useNavigate } from "react-router-dom";
import type { UserProfile } from "../../hooks/useUserProfile";
import {
  DEFAULT_SETTINGS_TAB,
  SETTINGS_GROUPS,
  SETTINGS_TABS,
  resolveSettingsTab,
  type SettingsTabId,
} from "./tabs";
import SettingsTabIcon from "./SettingsTabIcon";
import AccountTab from "./AccountTab";
import AppearanceTab from "./AppearanceTab";
import DataTab from "./DataTab";
import ExtensionTab from "./ExtensionTab";
import CitationsTab from "./CitationsTab";
import IntegrationsTab from "./IntegrationsTab";
import McpTab from "./McpTab";
import ProfileTab from "./ProfileTab";
import { useIsPhone } from "../../hooks/useMediaQuery";

export interface SettingsUser {
  name: string;
  /** The account key (user_id), under its historical name. */
  email: string;
  /** The notification address, when the account has one. */
  account_email?: string;
  avatar_url: string;
  role: string;
  status?: string;
}

interface Props {
  /** The tab named in the URL. Passed in rather than read from a route param
   *  because the overlay renders this outside the `<Routes>` tree. */
  tab?: string;
  user: SettingsUser;
  profile: UserProfile | null;
  onProfileSave: (p: UserProfile) => Promise<void>;
  /** Closes the surface. On the overlay this steps back in history. */
  onClose: () => void;
  /**
   * Registers a veto with whatever owns the close control.
   *
   * The overlay's own × and backdrop live in PageModal, which knows nothing
   * about a half-typed profile. The guard returns false to hold the surface
   * open, having put the question to the reader itself.
   */
  onRegisterCloseGuard?: (guard: (() => boolean) | null) => void;
}

/**
 * Settings: a navigation column and one section at a time beside it.
 *
 * The column is drawn like the app's own sidebar — the same plane, the same
 * rows, the same glyphs — so opening Settings reads as moving to another part
 * of the app rather than into a form that was attached to it. Each section is
 * in the URL, so a link can point at the one being talked about.
 */

export default function SettingsPage({ tab, user, profile, onProfileSave, onClose, onRegisterCloseGuard }: Props) {
  const navigate = useNavigate();
  const location = useLocation();
  const active: SettingsTabId = resolveSettingsTab(tab) ?? DEFAULT_SETTINGS_TAB;
  // On a phone /settings is an index of sections and each section is a page of
  // its own with a way back, the way a phone's own settings work. The desktop
  // dialog keeps its rail.
  const isPhone = useIsPhone();
  const phoneIndex = isPhone && !resolveSettingsTab(tab);
  const tabRefs = useRef<Partial<Record<SettingsTabId, HTMLButtonElement | null>>>({});
  const panelRef = useRef<HTMLDivElement>(null);

  // A profile edit in flight blocks navigation away from it — losing typing to
  // a mis-click was the old dialog's quietest failure.
  const [profileDirty, setProfileDirty] = useState(false);
  const [pendingTab, setPendingTab] = useState<SettingsTabId | null>(null);
  const [pendingClose, setPendingClose] = useState(false);

  const go = useCallback((next: SettingsTabId) => {
    // `replace` so the browser's back button leaves Settings rather than
    // walking back through every tab that was opened, and the state is carried
    // over so the page behind the overlay keeps rendering.
    navigate(`/settings/${next}`, { replace: true, state: location.state });
  }, [navigate, location.state]);

  /* Phone navigation. A section opened from the index is pushed, so the
     phone's back gesture returns to the index; the bar's back does the same.
     A section reached directly (a link, the profile nudge) has no index
     behind it, so its back replaces itself with the index instead. */
  const openSection = useCallback((next: SettingsTabId) => {
    navigate(`/settings/${next}`, { state: { ...(location.state as object | null), fromSettingsIndex: true } });
  }, [navigate, location.state]);
  const backToIndex = useCallback(() => {
    if ((location.state as { fromSettingsIndex?: boolean } | null)?.fromSettingsIndex) navigate(-1);
    else navigate("/settings", { replace: true });
  }, [navigate, location.state]);
  const leaveSettings = useCallback(() => {
    const idx = (window.history.state as { idx?: number } | null)?.idx ?? 0;
    if (idx > 0) navigate(-1);
    else navigate("/library", { replace: true });
  }, [navigate]);
  const [pendingBack, setPendingBack] = useState(false);
  const requestBack = useCallback(() => {
    if (profileDirty && active === "profile") { setPendingBack(true); return; }
    backToIndex();
  }, [profileDirty, active, backToIndex]);

  // The close control sits inside this surface now, so it asks the same
  // question the host's Escape and backdrop do.
  const requestClose = useCallback(() => {
    if (profileDirty && active === "profile") { setPendingClose(true); return; }
    onClose();
  }, [profileDirty, active, onClose]);

  const requestTab = useCallback((next: SettingsTabId) => {
    if (next === active) return;
    if (profileDirty && active === "profile") {
      setPendingTab(next);
      return;
    }
    go(next);
  }, [active, profileDirty, go]);

  // The panel scrolls, not the dialog — so a tab switch has to put the new
  // panel at its top itself. Without this, arriving at a short panel from a
  // scrolled-down one leaves it parked below its own content.
  useEffect(() => {
    panelRef.current?.scrollTo({ top: 0 });
  }, [active]);

  // The veto the host consults before closing. Registered rather than wrapped,
  // because the control that closes this surface belongs to the dialog around
  // it, not to the panel that knows whether there is anything to lose.
  useEffect(() => {
    if (!onRegisterCloseGuard) return;
    onRegisterCloseGuard(() => {
      if (!profileDirty || active !== "profile") return true;
      setPendingClose(true);
      return false;
    });
    return () => onRegisterCloseGuard(null);
  }, [onRegisterCloseGuard, profileDirty, active]);

  // Escape is the host's to handle — PageModal closes the overlay with it, and
  // on the routed page there is nothing to close. This intercepts it only when
  // there are unsaved edits to ask about, in the capture phase so the host
  // never sees the keystroke that would have thrown them away.
  const guarded = pendingTab !== null || pendingClose;
  useEffect(() => {
    if (guarded || !profileDirty || active !== "profile") return;
    const handler = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.stopPropagation();
      setPendingClose(true);
    };
    window.addEventListener("keydown", handler, true);
    return () => window.removeEventListener("keydown", handler, true);
  }, [guarded, profileDirty, active]);

  /** Left/Right (or Up/Down) move between tabs, as a tablist should. */
  const onRailKeyDown = (e: React.KeyboardEvent) => {
    const order = SETTINGS_TABS.map((t) => t.id);
    const i = order.indexOf(active);
    let next: SettingsTabId | null = null;
    if (e.key === "ArrowDown" || e.key === "ArrowRight") next = order[(i + 1) % order.length];
    if (e.key === "ArrowUp" || e.key === "ArrowLeft") next = order[(i - 1 + order.length) % order.length];
    if (e.key === "Home") next = order[0];
    if (e.key === "End") next = order[order.length - 1];
    if (!next) return;
    e.preventDefault();
    // The library behind the dialog listens for the same keys to move through
    // its rows; without this an arrow here also walked the list underneath
    // and took focus out of the dialog with it.
    e.stopPropagation();
    requestTab(next);
    tabRefs.current[next]?.focus();
  };

  const panel = useMemo(() => {
    switch (active) {
      case "account":
        return <AccountTab user={user} />;
      case "profile":
        return (
          <ProfileTab
            profile={profile}
            fallbackDisplayName={user.name}
            onProfileSave={onProfileSave}
            onDirtyChange={setProfileDirty}
          />
        );
      case "appearance":
        return <AppearanceTab />;
      case "mcp":
        return <McpTab />;
      case "extension":
        return <ExtensionTab />;
      case "citations":
        return <CitationsTab />;
      case "integrations":
        return <IntegrationsTab />;
      case "data":
        return <DataTab userEmail={user.email} isAdmin={user.role === "admin"} />;
    }
  }, [active, user, profile, onProfileSave]);

  const activeDef = SETTINGS_TABS.find((t) => t.id === active) ?? SETTINGS_TABS[0];
  const groups = SETTINGS_GROUPS
    .map((g) => ({ ...g, tabs: SETTINGS_TABS.filter((t) => t.group === g.id) }))
    .filter((g) => g.tabs.length > 0);

  if (phoneIndex) {
    return (
      <div className="settings-phone">
        <header className="settings-phone__bar">
          <button type="button" className="settings-phone__back" onClick={leaveSettings} aria-label="Back">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="15 18 9 12 15 6" /></svg>
          </button>
          <h1 className="settings-phone__title">Settings</h1>
          <span className="settings-phone__spacer" aria-hidden="true" />
        </header>
        <nav className="settings-phone__index" aria-label="Settings sections">
          {groups.map((g) => (
            <section key={g.id} className="settings-phone__group" aria-labelledby={`settings-group-${g.id}`}>
              <h2 className="settings-phone__group-label" id={`settings-group-${g.id}`}>{g.label}</h2>
              <div className="settings-phone__list">
                {g.tabs.map((t) => (
                  <button key={t.id} type="button" className="settings-phone__row" onClick={() => openSection(t.id)}>
                    <span className="settings-phone__row-icon"><SettingsTabIcon id={t.id} /></span>
                    <span className="settings-phone__row-text">
                      <span className="settings-phone__row-label">{t.label}</span>
                      <span className="settings-phone__row-hint">{t.hint}</span>
                    </span>
                    <svg className="settings-phone__chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="9 18 15 12 9 6" /></svg>
                  </button>
                ))}
              </div>
            </section>
          ))}
        </nav>
      </div>
    );
  }

  if (isPhone) {
    return (
      <div className="settings-phone">
        <header className="settings-phone__bar">
          <button type="button" className="settings-phone__back" onClick={requestBack} aria-label="Back to settings">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="15 18 9 12 15 6" /></svg>
          </button>
          <h1 className="settings-phone__title">{activeDef.label}</h1>
          <span className="settings-phone__spacer" aria-hidden="true" />
        </header>
        <div ref={panelRef} className="settings-panel settings-phone__panel" id={`settings-panel-${active}`} tabIndex={-1}>
          <p className="settings-phone__lead">{activeDef.description}</p>
          {panel}
        </div>
        {pendingBack && (
          <UnsavedChangesPrompt
            onDiscard={() => { setProfileDirty(false); setPendingBack(false); backToIndex(); }}
            onStay={() => setPendingBack(false)}
          />
        )}
      </div>
    );
  }

  return (
    <div className="settings-layout">
      <nav className="settings-nav" aria-label="Settings">
        <h2 className="settings-nav__title" id="settings-title">Settings</h2>
        <div
          className="settings-nav__list"
          role="tablist"
          aria-orientation="vertical"
          aria-labelledby="settings-title"
          onKeyDown={onRailKeyDown}
        >
          {groups.map((g) => (
            <div key={g.id} className="settings-nav__group" role="presentation">
              <span className="settings-nav__group-label" aria-hidden="true">{g.label}</span>
              {g.tabs.map((t) => (
                <button
                  key={t.id}
                  ref={(el) => { tabRefs.current[t.id] = el; }}
                  type="button"
                  role="tab"
                  id={`settings-tab-${t.id}`}
                  aria-selected={t.id === active}
                  aria-controls={`settings-panel-${t.id}`}
                  tabIndex={t.id === active ? 0 : -1}
                  className={`settings-nav__item${t.id === active ? " settings-nav__item--on" : ""}`}
                  onClick={() => requestTab(t.id)}
                >
                  <SettingsTabIcon id={t.id} />
                  <span className="settings-nav__label">{t.label}</span>
                </button>
              ))}
            </div>
          ))}
        </div>
      </nav>

      <div className="settings-main">
        <header className="settings-main__head">
          <div className="settings-main__heading">
            <h1 className="settings-main__title">{activeDef.label}</h1>
            <p className="settings-main__desc">{activeDef.description}</p>
          </div>
          <button type="button" className="settings-main__close" onClick={requestClose} aria-label="Close settings">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <line x1="18" y1="6" x2="6" y2="18" />
              <line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        </header>

        <div
          ref={panelRef}
          className="settings-panel"
          role="tabpanel"
          id={`settings-panel-${active}`}
          aria-labelledby={`settings-tab-${active}`}
          tabIndex={-1}
        >
          {/* Keyed so each section arrives rather than swapping in place. */}
          <div className="settings-panel__inner" key={active}>
            {panel}
          </div>
        </div>

        {(pendingTab !== null || pendingClose) && (
          <UnsavedChangesPrompt
            onDiscard={() => {
              setProfileDirty(false);
              const next = pendingTab;
              const closing = pendingClose;
              setPendingTab(null);
              setPendingClose(false);
              if (closing) onClose();
              else if (next) go(next);
            }}
            onStay={() => { setPendingTab(null); setPendingClose(false); }}
          />
        )}
      </div>
    </div>
  );
}

/**
 * Asks before throwing away profile edits.
 *
 * In the flow rather than as a second dialog: a modal over a modal is what the
 * integration info panel used to be, and it fought the surface underneath it
 * for both Escape and the focus trap.
 */
function UnsavedChangesPrompt({ onDiscard, onStay }: { onDiscard: () => void; onStay: () => void }) {
  const stayRef = useRef<HTMLButtonElement>(null);
  useEffect(() => { stayRef.current?.focus(); }, []);
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key === "Escape") { e.stopPropagation(); onStay(); }
    };
    window.addEventListener("keydown", handler, true);
    return () => window.removeEventListener("keydown", handler, true);
  }, [onStay]);

  return (
    <div className="settings-unsaved" role="alertdialog" aria-label="Unsaved profile changes">
      <p className="settings-unsaved__text">
        Your profile has changes you haven’t saved.
      </p>
      <div className="settings-unsaved__actions">
        <button type="button" className="settings-btn" onClick={onDiscard}>
          Discard them
        </button>
        <button type="button" className="settings-btn settings-btn--primary" ref={stayRef} onClick={onStay}>
          Keep editing
        </button>
      </div>
    </div>
  );
}
