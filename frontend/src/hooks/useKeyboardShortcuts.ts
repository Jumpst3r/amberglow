import { useEffect, useRef, useState, useCallback } from "react";
import { useNavigate } from "react-router-dom";

export function isInputFocused(): boolean {
  const el = document.activeElement;
  if (!el) return false;
  const tag = el.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
  if ((el as HTMLElement).isContentEditable) return true;
  return false;
}

type HorizontalNavZone = "rail" | "collection-sidebar" | "paper-list" | "detail";

function horizontalNavZone(): HorizontalNavZone | null {
  const active = document.activeElement;
  if (!(active instanceof HTMLElement)) return null;
  const zone = active.closest<HTMLElement>("[data-nav-zone]")?.dataset.navZone;
  if (zone === "rail" || zone === "collection-sidebar" || zone === "paper-list" || zone === "detail") {
    return zone;
  }
  return null;
}

function focusElement(el: HTMLElement | null): boolean {
  if (!el) return false;
  el.focus({ preventScroll: true });
  return true;
}

function focusCollectionSidebar(): boolean {
  // The collection panel is a hover drawer. Ask its owner to reveal the
  // library section before moving focus, otherwise h/l could land on a row
  // that is technically mounted but visually outside the collapsed drawer.
  window.dispatchEvent(new CustomEvent("workspace:focus-library-sidebar"));
  const tree = document.querySelector<HTMLElement>('[data-nav-zone="collection-sidebar"]');
  if (!tree) return false;
  const selected = tree.querySelector<HTMLElement>('[role="treeitem"][aria-selected="true"]');
  const first = tree.querySelector<HTMLElement>('[role="treeitem"]');
  return focusElement(selected ?? first);
}

function focusPaperList(): boolean {
  const list = document.querySelector<HTMLElement>('[data-nav-zone="paper-list"]');
  if (!list) return false;
  const cursor = list.querySelector<HTMLElement>('[data-doc-id][tabindex="0"]');
  const first = list.querySelector<HTMLElement>('[data-doc-id]');
  return focusElement(cursor ?? first);
}

function focusRail(): boolean {
  const rail = document.querySelector<HTMLElement>('[data-nav-zone="rail"]');
  if (!rail) return false;
  const active = rail.querySelector<HTMLElement>('[aria-current="true"]');
  const first = rail.querySelector<HTMLElement>("a, button");
  return focusElement(active ?? first);
}

function focusAfterRender(focus: () => boolean): void {
  let attempts = 0;
  const tryFocus = () => {
    if (focus() || attempts++ >= 4) return;
    window.requestAnimationFrame(tryFocus);
  };
  window.requestAnimationFrame(tryFocus);
}

function openCurrentPaper(): boolean {
  const list = document.querySelector<HTMLElement>('[data-nav-zone="paper-list"]');
  const card = list?.querySelector<HTMLElement>('[data-doc-id][tabindex="0"]')
    ?? list?.querySelector<HTMLElement>('[data-doc-id]');
  if (!card) return false;
  card.click();
  return true;
}

function openNextDetailTab(): boolean {
  const detail = document.querySelector<HTMLElement>('[data-nav-zone="detail"]');
  if (!detail) return false;
  const tabs = Array.from(detail.querySelectorAll<HTMLElement>('[role="tab"]'));
  if (tabs.length === 0) return false;
  const index = Math.max(0, tabs.findIndex((tab) => tab.getAttribute("aria-selected") === "true"));
  const next = tabs[(index + 1) % tabs.length];
  next.click();
  next.focus({ preventScroll: true });
  return true;
}

function moveHorizontally(direction: "left" | "right"): boolean {
  // Reading mode owns single-letter annotation shortcuts. The library chrome
  // remains navigable around the normal detail pane, but not over the full PDF
  // overlay where `h` has a different meaning.
  if (document.querySelector(".pdf-reading-overlay")) return false;

  const zone = horizontalNavZone();
  const detail = document.querySelector<HTMLElement>('[data-nav-zone="detail"]');
  const effectiveZone = zone ?? (detail && window.location.pathname.startsWith("/library/doc/") ? "detail" : null);
  if (!effectiveZone) return false;

  if (direction === "left") {
    if (effectiveZone === "detail") {
      const close = detail?.querySelector<HTMLElement>('[data-nav-action="close-detail"]');
      if (!close) return false;
      close.click();
      focusAfterRender(focusCollectionSidebar);
      return true;
    }
    if (effectiveZone === "paper-list") return focusCollectionSidebar();
    if (effectiveZone === "collection-sidebar") return focusRail();
    return false;
  }

  if (effectiveZone === "rail") {
    if (window.location.pathname.startsWith("/library")) {
      if (focusCollectionSidebar()) return true;
      focusAfterRender(focusCollectionSidebar);
      return true;
    }
    return false;
  }
  if (effectiveZone === "collection-sidebar") {
    // Clicking the focused row makes a newly highlighted collection the list's
    // scope before the next horizontal step enters the papers themselves.
    const row = document.activeElement instanceof HTMLElement
      ? document.activeElement.closest<HTMLElement>('[role="treeitem"]')
      : null;
    row?.click();
    focusAfterRender(focusPaperList);
    return !!row;
  }
  if (effectiveZone === "paper-list") return openCurrentPaper();
  if (effectiveZone === "detail") return openNextDetailTab();
  return false;
}

/** Opens the shortcuts dialog from anywhere (a menu row, say). */
export const OPEN_SHORTCUTS_EVENT = "shortcuts:open";

export function useKeyboardShortcuts() {
  const navigate = useNavigate();
  const [showHelp, setShowHelp] = useState(false);
  const pendingKey = useRef<string | null>(null);
  const pendingTimer = useRef<number>(0);

  const openHelp = useCallback(() => setShowHelp(true), []);
  const closeHelp = useCallback(() => setShowHelp(false), []);

  useEffect(() => {
    window.addEventListener(OPEN_SHORTCUTS_EVENT, openHelp);
    return () => window.removeEventListener(OPEN_SHORTCUTS_EVENT, openHelp);
  }, [openHelp]);

  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (isInputFocused()) return;

      // h/l move across the workspace's horizontal reading path. The focused
      // element is the source of truth, so the shortcuts stay out of forms,
      // editors, and unrelated pages.
      if ((e.key === "h" || e.key === "l") && !e.ctrlKey && !e.metaKey && !e.altKey) {
        if (moveHorizontally(e.key === "h" ? "left" : "right")) {
          e.preventDefault();
          return;
        }
      }

      // ? shows shortcuts help
      if (e.key === "?") {
        e.preventDefault();
        setShowHelp((v) => !v);
        return;
      }

      // Escape closes panels/overlays
      if (e.key === "Escape") {
        setShowHelp(false);
        return;
      }

      // "g" prefix shortcuts
      if (pendingKey.current === "g") {
        pendingKey.current = null;
        clearTimeout(pendingTimer.current);
        if (e.key === "l") { e.preventDefault(); navigate("/library"); return; }
        if (e.key === "u") { e.preventDefault(); navigate("/library/upload"); return; }
        if (e.key === "h") { e.preventDefault(); navigate("/search"); return; }
        if (e.key === "c") { e.preventDefault(); navigate("/library/citations"); return; }
        if (e.key === "w") { e.preventDefault(); navigate("/library/watches"); return; }
        return;
      }

      if (e.key === "g" && !e.ctrlKey && !e.metaKey) {
        pendingKey.current = "g";
        pendingTimer.current = window.setTimeout(() => { pendingKey.current = null; }, 500);
        return;
      }
    };

    document.addEventListener("keydown", handler);
    return () => {
      document.removeEventListener("keydown", handler);
      clearTimeout(pendingTimer.current);
    };
  }, [navigate]);

  return { showHelp, openHelp, closeHelp };
}
