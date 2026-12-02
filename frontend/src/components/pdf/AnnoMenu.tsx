import { useEffect, useId, useRef, useState, type ReactNode } from "react";

export interface AnnoMenuItem {
  label: string;
  /** A second, quieter line: what the item gives you. */
  hint?: string;
  icon?: ReactNode;
  /** Render as a link (a plain download) rather than a button. */
  href?: string;
  onSelect?: () => void;
  disabled?: boolean;
  /** Draw a rule above this item, to separate groups. */
  separated?: boolean;
}

interface AnnoMenuProps {
  /** Accessible name of the trigger. */
  label: string;
  /** What the trigger shows. */
  children: ReactNode;
  items: AnnoMenuItem[];
  buttonClassName?: string;
  title?: string;
  /** Which edge of the trigger the menu lines up with. */
  align?: "start" | "end";
  /** Open above the trigger instead of below it. */
  placement?: "below" | "above";
}

/**
 * A small action menu: the trigger, and a popover of a few labelled actions.
 * Used where one button used to do one thing and now has a second (download
 * the original, or with annotations), and for the annotation list's exports.
 */
export default function AnnoMenu({ label, children, items, buttonClassName, title, align = "end", placement = "below" }: AnnoMenuProps) {
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLSpanElement | null>(null);
  const menuId = useId();

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!rootRef.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.stopPropagation();
      setOpen(false);
      rootRef.current?.querySelector<HTMLElement>("button")?.focus();
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey, true);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey, true);
    };
  }, [open]);

  function onMenuKeyDown(e: React.KeyboardEvent<HTMLDivElement>) {
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    const entries = Array.from(e.currentTarget.querySelectorAll<HTMLElement>("[role=menuitem]:not([aria-disabled=true])"));
    if (entries.length === 0) return;
    e.preventDefault();
    const at = entries.indexOf(document.activeElement as HTMLElement);
    const next = (at + (e.key === "ArrowDown" ? 1 : -1) + entries.length) % entries.length;
    entries[next].focus();
  }

  return (
    <span className="anno-menu" ref={rootRef}>
      <button
        type="button"
        className={buttonClassName}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        aria-label={label}
        title={title ?? label}
        onClick={() => setOpen((v) => !v)}
      >
        {children}
      </button>
      {open && (
        <div
          id={menuId}
          className={`anno-menu__list anno-menu__list--${align} anno-menu__list--${placement}`}
          role="menu"
          aria-label={label}
          onKeyDown={onMenuKeyDown}
        >
          {items.map((item) => {
            const content = (
              <>
                {item.icon && <span className="anno-menu__icon" aria-hidden="true">{item.icon}</span>}
                <span className="anno-menu__text">
                  <span className="anno-menu__label">{item.label}</span>
                  {item.hint && <span className="anno-menu__hint">{item.hint}</span>}
                </span>
              </>
            );
            const className = `anno-menu__item${item.separated ? " anno-menu__item--separated" : ""}`;
            return item.href && !item.disabled ? (
              <a key={item.label} className={className} role="menuitem" href={item.href} download onClick={() => setOpen(false)}>
                {content}
              </a>
            ) : (
              <button
                key={item.label}
                type="button"
                className={className}
                role="menuitem"
                disabled={item.disabled}
                aria-disabled={item.disabled || undefined}
                onClick={() => { setOpen(false); item.onSelect?.(); }}
              >
                {content}
              </button>
            );
          })}
        </div>
      )}
    </span>
  );
}
