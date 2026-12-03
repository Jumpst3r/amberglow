import { useEffect, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useIsPhone } from "../../hooks/useMediaQuery";
import { useSwipeDismiss } from "../../hooks/useSwipeDismiss";

export type WatchMenuItem =
  | { label: string; icon?: ReactNode; onSelect: () => void; danger?: boolean; disabled?: boolean; hint?: string }
  | { label: string; icon?: ReactNode; href: string; external?: boolean }
  | "sep";

export interface WatchMenuState {
  title: string;
  items: WatchMenuItem[];
  x: number;
  y: number;
}

/**
 * The menu behind a watch, a follow or a paper (right-click, a long press, a
 * ⋯): the library's paper menu, shell and behaviour, so the Watching section
 * answers the gestures the rest of the app does. A box at the pointer on a
 * desktop, a sheet on a phone.
 */
export default function WatchMenu({ menu, onClose }: { menu: WatchMenuState; onClose: () => void }) {
  const ref = useRef<HTMLDivElement | null>(null);
  const isPhone = useIsPhone();
  const sheetRef = useSwipeDismiss<HTMLDivElement>({ onDismiss: onClose, enabled: isPhone });

  useEffect(() => {
    let live = false;
    const arm = requestAnimationFrame(() => { live = true; });
    const onDown = (e: MouseEvent) => {
      if (!live || ref.current?.contains(e.target as Node)) return;
      if (e.target instanceof Element && e.target.closest("[data-watch-menu-trigger]")) return;
      onClose();
    };
    const onScroll = (e: Event) => {
      if (ref.current && e.target instanceof Node && ref.current.contains(e.target)) return;
      onClose();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") { e.stopPropagation(); onClose(); return; }
      if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
      const items = [...(ref.current?.querySelectorAll<HTMLElement>("[role=menuitem]:not(:disabled)") ?? [])];
      if (items.length === 0) return;
      e.preventDefault();
      e.stopPropagation();
      const at = items.indexOf(document.activeElement as HTMLElement);
      const next = e.key === "ArrowDown" ? (at + 1) % items.length : (at - 1 + items.length) % items.length;
      items[next].focus();
    };
    const onBlur = () => onClose();
    document.addEventListener("mousedown", onDown);
    document.addEventListener("scroll", onScroll, true);
    document.addEventListener("keydown", onKey, true);
    window.addEventListener("blur", onBlur);
    return () => {
      cancelAnimationFrame(arm);
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("scroll", onScroll, true);
      document.removeEventListener("keydown", onKey, true);
      window.removeEventListener("blur", onBlur);
    };
  }, [onClose]);

  // Measure once up, and move to fit the window.
  useEffect(() => {
    if (isPhone || !ref.current) return;
    const el = ref.current;
    const rect = el.getBoundingClientRect();
    let { x, y } = menu;
    if (rect.right > window.innerWidth - 8) x = Math.max(8, window.innerWidth - rect.width - 8);
    if (rect.bottom > window.innerHeight - 8) y = Math.max(8, window.innerHeight - rect.height - 8);
    el.style.left = `${x}px`;
    el.style.top = `${y}px`;
    el.querySelector<HTMLElement>("[role=menuitem]:not(:disabled)")?.focus({ preventScroll: true });
  }, [menu, isPhone]);

  return createPortal(
    <>
      {isPhone && <div className="ctx-menu__backdrop" onClick={onClose} aria-hidden="true" />}
      <div
        ref={(node) => { ref.current = node; sheetRef.current = node; }}
        className={`lib-tab-menu lib-tab-menu--portal paper-context-menu ctree-menu wch-menu${isPhone ? " ctree-menu--sheet" : ""}`}
        role="menu"
        aria-label={`Actions for ${menu.title}`}
        style={isPhone ? undefined : { top: menu.y, left: menu.x }}
        onClick={(e) => e.stopPropagation()}
        onContextMenu={(e) => e.preventDefault()}
      >
        <div className="ctree-menu__title" title={menu.title}>{menu.title}</div>
        {menu.items.map((item, i) => {
          if (item === "sep") return <div key={`sep${i}`} className="paper-context-menu__sep" />;
          if ("href" in item) {
            return (
              <a
                key={item.label}
                role="menuitem"
                className="lib-tab-menu__item"
                href={item.href}
                {...(item.external ? { target: "_blank", rel: "noopener noreferrer" } : {})}
                onClick={() => onClose()}
              >
                {item.icon}
                {item.label}
                {item.external && <span className="wch-menu__ext" aria-hidden="true">↗</span>}
              </a>
            );
          }
          return (
            <button
              key={item.label}
              type="button"
              role="menuitem"
              className={`lib-tab-menu__item${item.danger ? " lib-tab-menu__item--danger" : ""}`}
              disabled={item.disabled}
              title={item.hint}
              onClick={() => { onClose(); item.onSelect(); }}
            >
              {item.icon}
              {item.label}
            </button>
          );
        })}
      </div>
    </>,
    document.body,
  );
}
