import { useCallback, useEffect, useId, useMemo, useRef, useState, type CSSProperties } from "react";
import { getCollectionColor } from "../../lib/collectionColors";
import { buildCollectionTree, collectionLabel, parentCollectionPath } from "../../lib/collectionTree";

/**
 * "Add to" — where papers dropped into the upload dialog get filed.
 *
 * Closed, it is one row naming the destination, so the dropzone stays on the
 * first screen. Open, it expands in place (no floating popover for the
 * dialog's scrolling body to clip) into a filterable tree: one tab stop, arrow
 * keys to move, Left/Right to fold, Enter to pick, and typing a name that does
 * not exist offers to create it.
 */

export interface SharedTarget {
  id: string;
  name: string;
  owner_name: string;
  path?: string;
}

/** Destination value meaning "pick a collection for each paper" (autofile). */
export const AUTO_TARGET = "auto:";

/** True for values that name a destination in the reader's own tree. */
function isOwnPath(value: string): boolean {
  return !!value && value !== AUTO_TARGET && !value.startsWith("shared:");
}

interface Props {
  collections: string[];
  documents: { collection?: string | null }[];
  sharedCollections: SharedTarget[];
  /** "" = no collection, a path, "shared:<id>", or AUTO_TARGET. */
  value: string;
  onChange: (value: string) => void;
  /** Offer the "Auto" destination at the top of the list. */
  allowAuto?: boolean;
}

type OptionKind = "root" | "auto" | "node" | "shared" | "pending" | "create";

interface Option {
  key: string;
  kind: OptionKind;
  value: string;
  label: string;
  sub?: string;
  depth: number;
  color?: string;
  count?: number;
  hasChildren?: boolean;
  folded?: boolean;
  /** First shared row: draws the "Shared with you" heading above it. */
  sharedHeading?: boolean;
}

function IconChevron() {
  return (
    <svg className="upload-picker__chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="6 9 12 15 18 9" />
    </svg>
  );
}

function IconLibrary() {
  return (
    <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M8 3h9a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z" />
      <path d="M16 21H6a2 2 0 0 1-2-2V7" />
    </svg>
  );
}

function IconShared() {
  return (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" /><circle cx="9" cy="7" r="4" />
      <path d="M23 21v-2a4 4 0 0 0-3-3.87" /><path d="M16 3.13a4 4 0 0 1 0 7.75" />
    </svg>
  );
}

function IconAuto() {
  return (
    <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M12 3l1.9 4.6L18.5 9.5l-4.6 1.9L12 16l-1.9-4.6L5.5 9.5l4.6-1.9z" />
      <path d="M19 15l.8 1.9 1.9.8-1.9.8L19 20.4l-.8-1.9-1.9-.8 1.9-.8z" />
    </svg>
  );
}

function IconPlus() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <line x1="12" y1="5" x2="12" y2="19" /><line x1="5" y1="12" x2="19" y2="12" />
    </svg>
  );
}

function IconSearch() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="11" cy="11" r="7" /><line x1="21" y1="21" x2="16.65" y2="16.65" />
    </svg>
  );
}

function IconCheck() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="20 6 9 17 4 12" />
    </svg>
  );
}

function IconTwisty({ open }: { open: boolean }) {
  return (
    <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {open ? <polyline points="6 9 12 15 18 9" /> : <polyline points="9 18 15 12 9 6" />}
    </svg>
  );
}

/** Human name for a destination value, for the closed trigger and for the
 *  dropzone's "Will be added to …" line. */
// eslint-disable-next-line react-refresh/only-export-components
export function describeTarget(value: string, shared: SharedTarget[]): { label: string; context?: string } {
  if (!value) return { label: "No collection" };
  if (value === AUTO_TARGET) return { label: "Auto", context: "by topic" };
  if (value.startsWith("shared:")) {
    const sc = shared.find((s) => s.id === value.slice("shared:".length));
    return { label: sc?.name ?? "Shared collection", context: sc ? `shared by ${sc.owner_name}` : undefined };
  }
  const parent = parentCollectionPath(value);
  return { label: collectionLabel(value), context: parent ? parent.split("/").join(" / ") : undefined };
}

/** A destination in the middle of a sentence: "to your main library". */
// eslint-disable-next-line react-refresh/only-export-components
export function targetPhrase(value: string, shared: SharedTarget[]): string {
  if (!value) return "your main library";
  if (value === AUTO_TARGET) return "the collection each paper fits best";
  return describeTarget(value, shared).label;
}

export default function UploadCollectionPicker({ collections, documents, sharedCollections, value, onChange, allowAuto = false }: Props) {
  const baseId = useId();
  const listId = `${baseId}-list`;
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [activeIdx, setActiveIdx] = useState(0);
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(() => new Set());
  const rootRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);

  const tree = useMemo(() => buildCollectionTree(collections, documents), [collections, documents]);
  const allNames = useMemo(() => [...collections, ...sharedCollections.map((s) => s.name)], [collections, sharedCollections]);

  const q = query.trim();
  const ql = q.toLowerCase();

  const options = useMemo<Option[]>(() => {
    const out: Option[] = [];
    const sharedOpts = (list: SharedTarget[]): Option[] => list.map((sc, i) => ({
      key: `shared:${sc.id}`,
      kind: "shared",
      value: `shared:${sc.id}`,
      label: sc.name,
      sub: `by ${sc.owner_name}`,
      depth: 0,
      color: getCollectionColor(sc.name, allNames).solid,
      sharedHeading: i === 0,
    }));

    if (!ql) {
      if (allowAuto) {
        out.push({ key: "__auto", kind: "auto", value: AUTO_TARGET, label: "Auto", sub: "Best-fit collection", depth: 0 });
      }
      out.push({ key: "__root", kind: "root", value: "", label: "No collection", sub: "Main library", depth: 0 });
      for (const node of tree) {
        const segments = node.path.split("/");
        let hidden = false;
        for (let i = 1; i < segments.length; i++) {
          if (collapsed.has(segments.slice(0, i).join("/"))) { hidden = true; break; }
        }
        if (hidden) continue;
        out.push({
          key: node.path,
          kind: "node",
          value: node.path,
          label: node.label,
          depth: node.depth,
          color: getCollectionColor(node.path, collections).solid,
          count: node.count,
          hasChildren: node.hasChildren,
          folded: collapsed.has(node.path),
        });
      }
      if (isOwnPath(value) && !collections.includes(value)) {
        out.push({ key: `__pending:${value}`, kind: "pending", value, label: value, depth: 0 });
      }
      out.push(...sharedOpts(sharedCollections));
      return out;
    }

    for (const node of tree) {
      if (!node.path.toLowerCase().includes(ql)) continue;
      const parent = parentCollectionPath(node.path);
      out.push({
        key: node.path,
        kind: "node",
        value: node.path,
        label: node.label,
        sub: parent ? parent.split("/").join(" / ") : undefined,
        depth: 0,
        color: getCollectionColor(node.path, collections).solid,
        count: node.count,
      });
    }
    out.push(...sharedOpts(sharedCollections.filter((s) => (s.path ?? s.name).toLowerCase().includes(ql))));
    const exists = collections.some((c) => c.toLowerCase() === ql);
    if (!exists) out.push({ key: "__create", kind: "create", value: q, label: q, depth: 0 });
    return out;
  }, [ql, q, tree, collapsed, collections, sharedCollections, allNames, value, allowAuto]);

  // Keep the highlighted option in range as the list changes under it.
  useEffect(() => {
    setActiveIdx((i) => Math.min(Math.max(0, i), Math.max(0, options.length - 1)));
  }, [options.length]);

  // Opening lands the highlight on the current destination — expanding any
  // folded ancestors so it is actually in the list — and scrolls it into view.
  const openPicker = useCallback(() => {
    setQuery("");
    setCollapsed((prev) => {
      if (!isOwnPath(value)) return prev;
      const next = new Set(prev);
      const segs = value.split("/");
      for (let i = 1; i < segs.length; i++) next.delete(segs.slice(0, i).join("/"));
      return next;
    });
    setOpen(true);
  }, [value]);

  useEffect(() => {
    if (!open || q) return;
    const idx = options.findIndex((o) => o.value === value && o.kind !== "create");
    setActiveIdx(idx >= 0 ? idx : 0);
    // Only on open: re-running on every options change would yank the
    // highlight back while the reader arrows around.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  useEffect(() => {
    if (open) inputRef.current?.focus();
  }, [open]);

  // Reset the highlight to the first match whenever the filter changes.
  useEffect(() => { if (q) setActiveIdx(0); }, [q]);

  useEffect(() => {
    if (!open) return;
    const el = listRef.current?.querySelector<HTMLElement>(`[data-idx="${activeIdx}"]`);
    el?.scrollIntoView({ block: "nearest" });
  }, [open, activeIdx]);

  // Clicking anywhere else folds the picker back up.
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [open]);

  const close = useCallback((refocus: boolean) => {
    setOpen(false);
    setQuery("");
    if (refocus) triggerRef.current?.focus();
  }, []);

  const choose = useCallback((opt: Option) => {
    onChange(opt.value);
    close(true);
  }, [onChange, close]);

  const toggleFold = useCallback((path: string, fold?: boolean) => {
    setCollapsed((prev) => {
      const next = new Set(prev);
      const shouldFold = fold ?? !next.has(path);
      if (shouldFold) next.add(path); else next.delete(path);
      return next;
    });
  }, []);

  const onInputKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    const opt = options[activeIdx];
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        setActiveIdx((i) => Math.min(options.length - 1, i + 1));
        break;
      case "ArrowUp":
        e.preventDefault();
        setActiveIdx((i) => Math.max(0, i - 1));
        break;
      case "Home":
        if (!query) { e.preventDefault(); setActiveIdx(0); }
        break;
      case "End":
        if (!query) { e.preventDefault(); setActiveIdx(options.length - 1); }
        break;
      case "ArrowRight":
        if (!query && opt?.hasChildren && opt.folded) { e.preventDefault(); toggleFold(opt.value, false); }
        break;
      case "ArrowLeft":
        if (!query && opt?.kind === "node") {
          e.preventDefault();
          if (opt.hasChildren && !opt.folded) toggleFold(opt.value, true);
          else {
            const parent = parentCollectionPath(opt.value);
            const pIdx = parent ? options.findIndex((o) => o.value === parent) : -1;
            if (pIdx >= 0) setActiveIdx(pIdx);
          }
        }
        break;
      case "Enter":
        e.preventDefault();
        if (opt) choose(opt);
        break;
      case "Escape":
        // Consumed here so the dialog's own Escape (close everything) skips it.
        e.preventDefault();
        close(true);
        break;
      case "Tab":
        setOpen(false);
        setQuery("");
        break;
    }
  };

  const current = describeTarget(value, sharedCollections);
  const currentColor = !value || value === AUTO_TARGET
    ? undefined
    : value.startsWith("shared:")
      ? getCollectionColor(current.label, allNames).solid
      : collections.includes(value) ? getCollectionColor(value, collections).solid : "var(--accent-text)";
  const isNew = isOwnPath(value) && !collections.includes(value);

  return (
    <div ref={rootRef} className={`upload-picker${open ? " upload-picker--open" : ""}`}>
      <button
        ref={triggerRef}
        type="button"
        className="upload-picker__trigger"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        onClick={() => (open ? close(false) : openPicker())}
      >
        <span className="upload-picker__kicker">Add to</span>
        <span className="upload-picker__value" style={{ "--crow-col": currentColor } as CSSProperties}>
          {value === AUTO_TARGET ? (
            <span className="upload-v2__crow-ico upload-picker__root-ico"><IconAuto /></span>
          ) : value ? (
            value.startsWith("shared:")
              ? <span className="upload-v2__crow-ico"><IconShared /></span>
              : <span className="upload-v2__crow-dot" aria-hidden="true" />
          ) : (
            <span className="upload-v2__crow-ico upload-picker__root-ico"><IconLibrary /></span>
          )}
          {current.context && value !== AUTO_TARGET && <span className="upload-picker__context">{current.context}{value.startsWith("shared:") ? "" : " /"}</span>}
          <span className="upload-picker__label">{current.label}</span>
          {value === AUTO_TARGET && <span className="upload-picker__context">by topic</span>}
          {isNew && <span className="upload-v2__new-badge">new</span>}
        </span>
        <IconChevron />
      </button>

      {open && (
        <div className="upload-picker__panel">
          <div className="upload-picker__search">
            <IconSearch />
            <input
              ref={inputRef}
              className="upload-picker__input"
              type="text"
              role="combobox"
              aria-expanded="true"
              aria-controls={listId}
              aria-autocomplete="list"
              aria-activedescendant={options[activeIdx] ? `${baseId}-opt-${activeIdx}` : undefined}
              aria-label="Find or create a collection"
              placeholder="Find or create a collection…"
              autoComplete="off"
              spellCheck={false}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={onInputKeyDown}
            />
          </div>
          <div ref={listRef} id={listId} className="upload-v2__tree upload-picker__list" role="listbox" aria-label="Collections">
            {options.length === 0 && <p className="upload-picker__empty">No collections match.</p>}
            {options.map((opt, idx) => {
              const selected = opt.kind !== "create" && opt.value === value;
              const focused = idx === activeIdx;
              return (
                <div key={opt.key} className="upload-v2__crow-wrap">
                  {opt.sharedHeading && <span className="upload-v2__shared-divider" aria-hidden="true">Shared with you</span>}
                  <div
                    id={`${baseId}-opt-${idx}`}
                    data-idx={idx}
                    role="option"
                    aria-selected={selected}
                    aria-expanded={opt.hasChildren ? !opt.folded : undefined}
                    aria-level={opt.kind === "node" && !q ? opt.depth + 1 : undefined}
                    className={[
                      "upload-v2__crow",
                      (opt.kind === "root" || opt.kind === "auto") && "upload-v2__crow--root",
                      opt.kind === "create" && "upload-v2__crow--create",
                      selected && "upload-v2__crow--active",
                      focused && "upload-v2__crow--focus",
                    ].filter(Boolean).join(" ")}
                    style={{ "--crow-depth": opt.depth, "--crow-col": opt.color } as CSSProperties}
                    title={opt.kind === "node" ? opt.value : undefined}
                    onMouseDown={(e) => e.preventDefault()}
                    onMouseMove={() => { if (!focused) setActiveIdx(idx); }}
                    onClick={() => choose(opt)}
                  >
                    {Array.from({ length: opt.depth }, (_, i) => (
                      <span key={i} className="upload-v2__cguide" aria-hidden="true" />
                    ))}
                    {opt.hasChildren ? (
                      <span
                        className="upload-v2__ctwisty"
                        aria-hidden="true"
                        onClick={(e) => { e.stopPropagation(); toggleFold(opt.value); }}
                      >
                        <IconTwisty open={!opt.folded} />
                      </span>
                    ) : (
                      <span className="upload-v2__ctwisty-spacer" aria-hidden="true" />
                    )}
                    {opt.kind === "root" && <span className="upload-v2__crow-ico" aria-hidden="true"><IconLibrary /></span>}
                    {opt.kind === "auto" && <span className="upload-v2__crow-ico" aria-hidden="true"><IconAuto /></span>}
                    {opt.kind === "shared" && <span className="upload-v2__crow-ico" aria-hidden="true"><IconShared /></span>}
                    {opt.kind === "create" && <span className="upload-v2__crow-ico" aria-hidden="true"><IconPlus /></span>}
                    {(opt.kind === "node" || opt.kind === "pending") && (
                      <span className="upload-v2__crow-dot" style={opt.kind === "pending" ? { "--crow-col": "var(--accent-text)" } as CSSProperties : undefined} aria-hidden="true" />
                    )}
                    <span className="upload-v2__crow-label">
                      <span className="upload-v2__crow-name">
                        {opt.kind === "create" ? <>Create <strong>“{opt.label}”</strong></> : opt.label}
                      </span>
                      {opt.sub && <span className="upload-v2__crow-sub">{opt.sub}</span>}
                    </span>
                    {opt.kind === "pending" && <span className="upload-v2__new-badge">new</span>}
                    {opt.count !== undefined && opt.count > 0 && <span className="upload-v2__crow-count">{opt.count}</span>}
                    {selected && <span className="upload-v2__crow-check"><IconCheck /></span>}
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}
