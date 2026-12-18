import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useFocusTrap } from "../../hooks/useFocusTrap";
import { useSwipeDismiss } from "../../hooks/useSwipeDismiss";
import {
  buildPickerItems,
  coveringCollection,
  docCoveredBy,
  isScopeEmpty,
  scopeDocCount,
  type ChatScope,
  type ScopeSources,
  type SelectablePickerItem,
} from "../../lib/chatScope";
import { ancestorPaths, collectionLabel } from "../../lib/collectionTree";
import { getCollectionColor } from "../../lib/collectionColors";
import { fuzzyHighlight } from "../../lib/fuzzy";
import { IconDoc, IconFolder, IconLibrary, IconPeople } from "../chat/scopeIcons";

/**
 * Choosing what a question is asked about, on a phone: the desktop ScopePicker
 * in a phone's shape. The rows and the rules come from `buildPickerItems` and
 * the scope helpers, so the two cannot disagree about what is selectable; only
 * the presentation differs: one search field at the top, rows a finger can
 * hit, a separate target for opening a collection, and a footer that says
 * what Done will search.
 */

interface Props {
  scope: ChatScope;
  sources: ScopeSources;
  onToggle: (item: SelectablePickerItem) => void;
  onClear: () => void;
  onClose: () => void;
  /** Open with the search field focused — the keyboard is already up, as
   *  when the sheet was summoned by typing "@" in the question. */
  autoFocusSearch?: boolean;
  /** The search, when the caller holds it (letters typed after "@" before
   *  this field had the focus belong in it). Otherwise the sheet keeps its own. */
  search?: string;
  onSearchChange?: (search: string) => void;
  /** Enter chose this one (picked now, or already): summoned by "@", the
   *  question names it. */
  onChosen?: (item: SelectablePickerItem) => void;
}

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

export default function AskScopeSheet({
  scope, sources, onToggle, onClear, onClose, autoFocusSearch = false, search, onSearchChange, onChosen,
}: Props) {
  const [ownQuery, setOwnQuery] = useState("");
  const query = search ?? ownQuery;
  const setQuery = useCallback(
    (next: string) => { if (onSearchChange) onSearchChange(next); else setOwnQuery(next); },
    [onSearchChange],
  );
  // Unfolded down to whatever is already picked, so a nested pick can be
  // seen and unticked without hunting for it.
  const [expanded, setExpanded] = useState<Set<string>>(
    () => new Set(scope.collections.flatMap((c) => ancestorPaths(c))),
  );
  const items = useMemo(() => buildPickerItems(query, sources, expanded, scope), [query, sources, expanded, scope]);
  const allNames = useMemo(() => [...sources.collections, ...sources.shared.map((s) => s.label)], [sources]);
  const empty = isScopeEmpty(scope);
  const docCount = scopeDocCount(scope, sources);
  const treeHasCarets = items.some((i) => i.kind === "collection" && i.hasChildren);
  const searchRef = useRef<HTMLInputElement>(null);
  const backdropRef = useRef<HTMLDivElement>(null);

  // Focus lands on Done unless the keyboard is already up: a focused search
  // field would raise the keyboard over the list the reader came to scan.
  const trapRef = useFocusTrap<HTMLDivElement>(true, autoFocusSearch ? ".ask-scope__search-input" : ".ask-scope__done");
  const sheetRef = useSwipeDismiss<HTMLDivElement>({ onDismiss: onClose, enabled: true, backdropRef });

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.stopPropagation();
      if (query) setQuery(""); else onClose();
    };
    document.addEventListener("keydown", onKey);
    document.documentElement.classList.add("scroll-locked");
    return () => {
      document.removeEventListener("keydown", onKey);
      document.documentElement.classList.remove("scroll-locked");
    };
  }, [query, setQuery, onClose]);

  const setOpen = (path: string, open: boolean) => {
    setExpanded((cur) => {
      const next = new Set(cur);
      if (open) next.add(path); else next.delete(path);
      return next;
    });
  };

  const isChecked = (item: SelectablePickerItem) =>
    item.kind === "doc" ? scope.docIds.includes(item.key) : scope.collections.includes(item.key);

  /** Already searched through a collection that contains it. */
  const impliedBy = (item: SelectablePickerItem): string | null => {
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

  /** Enter in the search adds the best match, as the desktop picker's does.
   *  It only ever adds: a second Enter must not take it off again. Summoned
   *  by "@", the sheet then closes and the question has the focus back;
   *  otherwise the keyboard goes down so the tick can be seen. */
  const pickTopMatch = () => {
    const top = query.trim()
      ? items.find((i): i is SelectablePickerItem => i.kind !== "section" && !impliedBy(i))
      : undefined;
    if (top && !isChecked(top)) onToggle(top);
    if (top) onChosen?.(top);
    if (top && autoFocusSearch) onClose();
    else searchRef.current?.blur();
  };

  const doneLabel = empty
    ? "Done"
    : `Done · ${docCount.toLocaleString()} ${docCount === 1 ? "paper" : "papers"}`;

  return (
    <div className="ask-scope-layer">
      <div ref={backdropRef} className="mscreen-backdrop" onClick={onClose} aria-hidden="true" />
      <div
        className="ask-scope"
        role="dialog"
        aria-modal="true"
        aria-label="Choose what to ask about"
        ref={(node) => {
          trapRef.current = node;
          sheetRef.current = node;
        }}
      >
        <div className="sheet-grab" data-sheet-handle aria-hidden="true" />
        <header className="ask-scope__head" data-sheet-handle>
          <div className="ask-scope__heading">
            <h2 className="ask-scope__title">Ask about</h2>
            <p className="ask-scope__sub">Nothing picked searches every paper.</p>
          </div>
        </header>

        <div className="ask-scope__search">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <circle cx="11" cy="11" r="7" /><line x1="21" y1="21" x2="16.65" y2="16.65" />
          </svg>
          <input
            ref={searchRef}
            className="ask-scope__search-input"
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search papers, authors, collections"
            aria-label="Search collections and papers"
            autoComplete="off"
            autoCorrect="off"
            spellCheck={false}
            enterKeyHint="search"
            onKeyDown={(e) => {
              if (e.key !== "Enter" || e.nativeEvent.isComposing) return;
              e.preventDefault();
              pickTopMatch();
            }}
          />
          {query && (
            <button
              type="button"
              className="ask-scope__search-clear"
              aria-label="Clear search"
              onClick={() => { setQuery(""); searchRef.current?.focus(); }}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
              </svg>
            </button>
          )}
        </div>

        <ul className="ask-scope__body" aria-label="Collections and papers">
          {!query && (
            <li>
              <button
                type="button"
                className={`ask-scope__row ask-scope__row--all${empty ? " is-on" : ""}`}
                onClick={onClear}
                aria-pressed={empty}
              >
                <span className="ask-scope__icon" aria-hidden="true"><IconLibrary /></span>
                <span className="ask-scope__text">
                  <span className="ask-scope__name">All papers</span>
                </span>
                <span className="ask-scope__count">{sources.docs.length}</span>
                <Tick on={empty} />
              </button>
            </li>
          )}

          {items.length === 0 && (
            <li className="ask-scope__empty">
              {query ? <>Nothing matches “{query}”.</> : "Your library is empty."}
            </li>
          )}

          {items.map((item) => {
            if (item.kind === "section") {
              return (
                <li key={item.key} className="ask-scope__section">
                  <span>{item.label}</span>
                  {item.note && <span className="ask-scope__section-note">{item.note}</span>}
                </li>
              );
            }
            const checked = isChecked(item);
            const implied = impliedBy(item);
            const color = item.kind === "collection" ? getCollectionColor(item.key, allNames).solid : undefined;
            const depth = item.kind === "collection" ? item.depth : 0;
            const meta = item.kind === "collection"
              ? implied ?? (item.context ? `in ${item.context.replace(/\//g, " › ")}` : null)
              : item.kind === "shared"
                ? `from ${item.owner}`
                : implied ?? (item.meta || null);
            return (
              <li
                key={`${item.kind}:${item.key}`}
                className={`ask-scope__item${item.kind === "collection" && treeHasCarets ? " ask-scope__item--indent" : ""}`}
                style={depth ? { paddingLeft: `${depth * 1.25}rem` } : undefined}
              >
                {item.kind === "collection" && item.hasChildren && (
                  <button
                    type="button"
                    className={`ask-scope__caret${item.expanded ? " is-open" : ""}`}
                    aria-expanded={item.expanded}
                    aria-label={`${item.expanded ? "Collapse" : "Expand"} ${item.label}`}
                    onClick={() => setOpen(item.key, !item.expanded)}
                  >
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="9 18 15 12 9 6" /></svg>
                  </button>
                )}
                <button
                  type="button"
                  className={`ask-scope__row${checked ? " is-on" : ""}${implied ? " is-implied" : ""}`}
                  onClick={() => { if (!implied) onToggle(item); }}
                  aria-pressed={checked || !!implied}
                  aria-disabled={implied ? true : undefined}
                >
                  <span className="ask-scope__icon" aria-hidden="true" style={color ? { color } : undefined}>
                    {item.kind === "collection" ? <IconFolder /> : item.kind === "shared" ? <IconPeople /> : <IconDoc />}
                  </span>
                  <span className="ask-scope__text">
                    <span className={`ask-scope__name${item.kind === "doc" ? " ask-scope__name--doc" : ""}`}>{highlight(item.label, query)}</span>
                    {meta && <span className="ask-scope__meta">{meta}</span>}
                  </span>
                  {(item.kind === "collection" || item.kind === "shared") && (
                    <span className="ask-scope__count">{item.count}</span>
                  )}
                  <Tick on={checked || !!implied} implied={!!implied} />
                </button>
              </li>
            );
          })}
        </ul>

        <footer className="ask-scope__foot">
          <button type="button" className="ask-scope__clear" onClick={onClear} disabled={empty}>
            Clear
          </button>
          <button type="button" className="ask-scope__done" onClick={onClose}>
            {doneLabel}
          </button>
        </footer>
      </div>
    </div>
  );
}

const Tick = ({ on, implied = false }: { on: boolean; implied?: boolean }) => (
  <span className={`ask-scope__tick${on ? " is-on" : ""}${implied ? " is-implied" : ""}`} aria-hidden="true">
    {on && (
      <svg viewBox="0 0 10 10" fill="none"><polyline points="1.5,5 4,7.5 8.5,2.5" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" /></svg>
    )}
  </span>
);
