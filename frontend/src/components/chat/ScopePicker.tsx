import { forwardRef, useEffect, useId, useImperativeHandle, useMemo, useRef, useState, type ReactNode } from "react";
import {
  buildPickerItems,
  coveringCollection,
  docCoveredBy,
  isSelectable,
  type ChatScope,
  type ScopeSources,
  type SelectablePickerItem,
} from "../../lib/chatScope";
import { ancestorPaths, collectionLabel } from "../../lib/collectionTree";
import { getCollectionColor } from "../../lib/collectionColors";
import { fuzzyHighlight } from "../../lib/fuzzy";
import { IconDoc, IconFolder, IconPeople } from "./scopeIcons";

export interface ScopePickerHandle {
  /** Route a key from the field that owns focus (the composer, in @ mode).
   *  Returns true when the picker consumed it. */
  handleKey: (e: React.KeyboardEvent) => boolean;
}

interface Props {
  id: string;
  scope: ChatScope;
  sources: ScopeSources;
  /** "scope": driven by the scope row's own field, and stays open across
   *  picks so several can be added in a row. "mention": the question's
   *  `@text` is the query, and a pick closes it. */
  mode: "scope" | "mention";
  /** What the reader has typed into whichever field drives the picker. */
  query: string;
  onToggle: (item: SelectablePickerItem) => void;
  onClose: () => void;
  /** Lets the composer point aria-activedescendant at the highlighted row. */
  onActiveChange?: (optionId: string | undefined) => void;
}

/** What a screen reader hears for a row: its name, where it sits, and how
 *  many papers it holds. */
function optionLabel(item: SelectablePickerItem, implied: string | null): string {
  const parts = [item.label];
  if (item.kind === "collection") {
    if (item.context) parts.push(`in ${item.context}`);
    parts.push(`collection, ${item.count} ${item.count === 1 ? "paper" : "papers"}`);
  } else if (item.kind === "shared") {
    parts.push(`shared by ${item.owner}, ${item.count} papers`);
  } else if (item.meta) {
    parts.push(item.meta);
  }
  if (implied) parts.push(implied.toLowerCase());
  return parts.join(", ");
}

/** A title with the characters the query matched drawn in bold. */
function highlight(text: string, query: string): ReactNode {
  const ranges = query.trim() ? fuzzyHighlight(query, text) : [];
  if (ranges.length === 0) return text;
  const out: ReactNode[] = [];
  let at = 0;
  for (const [s, e] of ranges) {
    if (s > at) out.push(text.slice(at, s));
    out.push(<mark key={s}>{text.slice(s, e)}</mark>);
    at = e;
  }
  if (at < text.length) out.push(text.slice(at));
  return out;
}

/**
 * The one place a chat's scope is chosen: collections as a tree, collections
 * shared with the reader, and individual papers, behind a single search.
 *
 * It is a listbox with multiple selection. Focus stays in a text field — the
 * scope row's search, or the question while an @-mention is typed — and the
 * highlighted row is announced through aria-activedescendant, the combobox
 * pattern, so typing never has to stop to move focus.
 */
const ScopePicker = forwardRef<ScopePickerHandle, Props>(function ScopePicker(
  { id, scope, sources, mode, query, onToggle, onClose, onActiveChange },
  ref,
) {
  // Open with the tree unfolded down to whatever is already selected, so a
  // nested pick is visible and can be unticked without hunting for it.
  const [expanded, setExpanded] = useState<Set<string>>(
    () => new Set(scope.collections.flatMap((c) => ancestorPaths(c))),
  );
  const items = useMemo(() => buildPickerItems(query, sources, expanded, scope), [query, sources, expanded, scope]);
  const selectable = useMemo(() => items.filter(isSelectable), [items]);
  const [activeKey, setActiveKey] = useState<string | null>(null);
  const listRef = useRef<HTMLUListElement>(null);
  const uid = useId();
  const optionId = (key: string) => `${uid}-opt-${key}`.replace(/[^a-zA-Z0-9_-]/g, "_");

  // Keep the highlight on a row that exists; a new query starts at the top.
  const active = selectable.find((i) => i.key === activeKey) ?? selectable[0];
  useEffect(() => { setActiveKey(null); }, [query]);
  useEffect(() => {
    onActiveChange?.(active ? optionId(active.key) : undefined);
    if (!active) return;
    const el = listRef.current?.querySelector<HTMLElement>(`[data-key="${CSS.escape(active.key)}"]`);
    el?.scrollIntoView({ block: "nearest" });
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active?.key]);

  const move = (delta: number) => {
    if (selectable.length === 0) return;
    const at = active ? selectable.indexOf(active) : -1;
    const next = selectable[(at + delta + selectable.length) % selectable.length];
    setActiveKey(next.key);
  };

  const setOpen = (path: string, open: boolean) => {
    setExpanded((cur) => {
      const next = new Set(cur);
      if (open) next.add(path); else next.delete(path);
      return next;
    });
  };

  const pick = (item: SelectablePickerItem) => {
    if (disabledReason(item)) return;
    setActiveKey(item.key);
    onToggle(item);
  };

  const handleKey = (e: React.KeyboardEvent): boolean => {
    switch (e.key) {
      case "ArrowDown": move(1); break;
      case "ArrowUp": move(-1); break;
      case "ArrowRight":
        if (active?.kind !== "collection" || !active.hasChildren || active.expanded) return false;
        setOpen(active.key, true);
        break;
      case "ArrowLeft":
        if (active?.kind !== "collection" || !active.expanded) return false;
        setOpen(active.key, false);
        break;
      case "Enter":
        if (!active) return false;
        pick(active);
        break;
      case "Home":
      case "End":
        if (!e.ctrlKey && !e.metaKey) return false;
        setActiveKey((e.key === "Home" ? selectable[0] : selectable[selectable.length - 1])?.key ?? null);
        break;
      case "PageDown": move(6); break;
      case "PageUp": move(-6); break;
      case "Escape": onClose(); break;
      default: return false;
    }
    e.preventDefault();
    return true;
  };
  useImperativeHandle(ref, () => ({ handleKey }));

  const isChecked = (item: SelectablePickerItem) =>
    item.kind === "doc" ? scope.docIds.includes(item.key) : scope.collections.includes(item.key);

  /** Why a row cannot be picked: it is already part of the scope through a
   *  collection that contains it. */
  const disabledReason = (item: SelectablePickerItem): string | null => {
    if (item.kind === "collection") {
      const via = coveringCollection(scope, item.key);
      return via ? `Included in ${collectionLabel(via)}` : null;
    }
    if (item.kind === "doc" && !scope.docIds.includes(item.key)) {
      const doc = sources.docs.find((d) => d.id === item.key);
      const via = doc ? docCoveredBy(scope, doc) : null;
      return via ? `In ${collectionLabel(via)}` : null;
    }
    return null;
  };

  const allNames = useMemo(() => [...sources.collections, ...sources.shared.map((s) => s.label)], [sources]);

  return (
    <div className={`scope-picker scope-picker--${mode}`} role="dialog" aria-label="Choose what to ask about">
      <ul ref={listRef} id={id} className="scope-picker__list" role="listbox" aria-multiselectable="true" aria-label="Collections and papers">
        {items.length === 0 && (
          <li className="scope-picker__empty" role="presentation">
            {query ? <>Nothing matches “{query}”.</> : "Your library is empty."}
          </li>
        )}
        {items.map((item) => {
          if (item.kind === "section") {
            return (
              <li key={item.key} className="scope-picker__section" role="presentation">
                <span>{item.label}</span>
                {item.note && <span className="scope-picker__section-note">{item.note}</span>}
              </li>
            );
          }
          const checked = isChecked(item);
          const disabled = disabledReason(item);
          const isActive = active?.key === item.key;
          const color = item.kind === "collection" ? getCollectionColor(item.key, allNames).solid : undefined;
          return (
            <li
              key={`${item.kind}:${item.key}`}
              id={optionId(item.key)}
              data-key={item.key}
              role="option"
              aria-selected={checked || !!disabled}
              aria-disabled={!!disabled || undefined}
              aria-label={optionLabel(item, disabled)}
              aria-expanded={item.kind === "collection" && item.hasChildren ? item.expanded : undefined}
              title={disabled ?? (item.kind === "doc" ? item.label : undefined)}
              className={`scope-picker__row${isActive ? " is-active" : ""}${checked ? " is-checked" : ""}${disabled ? " is-implied" : ""}`}
              style={item.kind === "collection" ? { paddingLeft: `calc(0.5rem + ${item.depth} * 1.125rem)` } : undefined}
              // Keep focus in the text field: a click must not blur it.
              onMouseDown={(e) => e.preventDefault()}
              onMouseMove={() => { if (!isActive) setActiveKey(item.key); }}
              onClick={() => pick(item)}
            >
              {item.kind === "collection" ? (
                item.hasChildren ? (
                  // Mouse-only: keyboard and screen-reader users open a row
                  // with → and ←, announced through aria-expanded on the row.
                  <button
                    type="button"
                    tabIndex={-1}
                    aria-hidden="true"
                    className={`scope-picker__caret${item.expanded ? " is-open" : ""}`}
                    title={item.expanded ? `Collapse ${item.label}` : `Expand ${item.label}`}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={(e) => { e.stopPropagation(); setOpen(item.key, !item.expanded); }}
                  >
                    <svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="9 18 15 12 9 6" /></svg>
                  </button>
                ) : (
                  <span className="scope-picker__caret-spacer" aria-hidden="true" />
                )
              ) : null}
              <span className={`scope-picker__check${checked ? " is-on" : ""}${disabled ? " is-implied" : ""}`} aria-hidden="true">
                {(checked || disabled) && (
                  <svg width="10" height="10" viewBox="0 0 10 10" fill="none"><polyline points="1.5,5 4,7.5 8.5,2.5" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" /></svg>
                )}
              </span>
              <span className="scope-picker__icon" aria-hidden="true" style={color ? { color } : undefined}>
                {item.kind === "collection" ? <IconFolder /> : item.kind === "shared" ? <IconPeople /> : <IconDoc />}
              </span>
              <span className="scope-picker__text">
                <span className="scope-picker__label">{highlight(item.label, query)}</span>
                {item.kind === "collection" && item.context && !disabled && <span className="scope-picker__meta">in {item.context}</span>}
                {item.kind === "shared" && <span className="scope-picker__meta">from {item.owner}</span>}
                {item.kind === "doc" && <span className="scope-picker__meta">{disabled ?? item.meta}</span>}
                {item.kind === "collection" && disabled && <span className="scope-picker__meta">{disabled}</span>}
              </span>
              {(item.kind === "collection" || item.kind === "shared") && (
                <span className="scope-picker__count">{item.count}</span>
              )}
            </li>
          );
        })}
      </ul>
      <div className="scope-picker__foot" aria-hidden="true">
        <span><kbd>↑</kbd><kbd>↓</kbd> move</span>
        <span><kbd>↵</kbd> {mode === "mention" ? "add" : "add / remove"}</span>
        {!query && <span><kbd>→</kbd> expand</span>}
        <span className="scope-picker__foot-end"><kbd>esc</kbd> {mode === "mention" ? "close" : "done"}</span>
      </div>
    </div>
  );
});

export default ScopePicker;
