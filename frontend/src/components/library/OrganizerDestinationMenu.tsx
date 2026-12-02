import { useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { IconCheck, IconFolder, IconPlus, IconSearch, IconX } from "./icons";

export interface DestinationOption {
  /** A destination already on the board. */
  id: string;
  path: string;
  color: string;
  existing: boolean;
  count: number;
}

export type DestinationPick =
  | { kind: "group"; id: string }
  /** A collection the reader has that the plan did not use. */
  | { kind: "existing"; path: string }
  /** A collection to create, named by what was typed. */
  | { kind: "create"; name: string }
  | { kind: "stay" };

interface Props {
  /** The control the menu hangs from, and the dialog it is positioned in. */
  anchor: HTMLElement;
  container: HTMLElement;
  title: string;
  destinations: DestinationOption[];
  /** The reader's collections that are not on the board yet. */
  others: { path: string; color: string }[];
  /** The destination the papers are in now, marked rather than hidden. */
  currentID?: string | null;
  /** What "nowhere" is called here; omitted when that is not on offer. */
  stayLabel?: string;
  /** The parent every new name is created under, when subdividing. */
  parent?: string;
  createNoun: string;
  autoFocus?: boolean;
  onPick: (pick: DestinationPick) => void;
  onClose: () => void;
}

interface Row {
  key: string;
  pick: DestinationPick;
  label: string;
  hint?: string;
  color?: string;
  tone?: "create" | "stay";
  current?: boolean;
}

function leafOf(path: string, parent: string): string {
  return parent && path.startsWith(`${parent}/`) ? path.slice(parent.length + 1) : path;
}

const MENU_WIDTH = 304;
const MENU_MAX_HEIGHT = 440;

/**
 * Where a paper goes, as one searchable list: the destinations on the board
 * first, then the rest of the reader's collections, then a new one by name.
 * The same menu answers "move this paper", "move these papers" and "add a
 * destination", so there is one way to name a place in the organizer.
 */
export default function OrganizerDestinationMenu({
  anchor, container, title, destinations, others, currentID, stayLabel, parent = "", createNoun, autoFocus = true, onPick, onClose,
}: Props) {
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  // Placed off-screen-invisible with opacity rather than visibility, so the
  // search field can take focus before the first position is measured.
  const [style, setStyle] = useState<CSSProperties>({ opacity: 0 });
  const menuRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);

  const sections = useMemo(() => {
    const leaf = (path: string) => leafOf(path, parent).replaceAll("/", " / ");
    const q = query.trim().toLocaleLowerCase();
    const match = (path: string) => !q || path.toLocaleLowerCase().includes(q);
    const planned: Row[] = destinations.filter((d) => match(d.path)).map((d) => ({
      key: `g:${d.id}`, pick: { kind: "group", id: d.id }, label: leaf(d.path) || "Unnamed",
      hint: d.existing ? undefined : "New", color: d.color, current: d.id === currentID,
    }));
    const rest: Row[] = others.filter((o) => match(o.path)).map((o) => ({
      key: `e:${o.path}`, pick: { kind: "existing", path: o.path }, label: leaf(o.path), color: o.color,
    }));
    const typed = query.trim();
    const known = [...destinations.map((d) => leaf(d.path)), ...others.map((o) => leaf(o.path))]
      .some((name) => name.toLocaleLowerCase() === typed.toLocaleLowerCase())
      || [...destinations, ...others].some((d) => d.path.toLocaleLowerCase() === typed.toLocaleLowerCase());
    const extra: Row[] = [];
    if (typed && !known && !(parent && typed.includes("/"))) {
      extra.push({ key: "create", pick: { kind: "create", name: typed }, label: `Create “${typed}”`, hint: createNoun, tone: "create" });
    }
    if (stayLabel && (!q || stayLabel.toLocaleLowerCase().includes(q))) {
      extra.push({ key: "stay", pick: { kind: "stay" }, label: stayLabel, tone: "stay", current: currentID === null });
    }
    return [
      { label: "In this plan", rows: planned },
      { label: parent ? "Other sub-collections" : "Your other collections", rows: rest },
      // Pinned under the list rather than at the end of it: "nowhere" and
      // "somewhere new" are always one glance away, however long the list.
      { label: "", rows: extra, pinned: true },
    ].filter((section) => section.rows.length > 0);
  }, [query, destinations, others, currentID, stayLabel, parent, createNoun]);

  const rows = useMemo(() => sections.flatMap((section) => section.rows), [sections]);
  const activeIndex = Math.min(active, Math.max(0, rows.length - 1));

  // Below the anchor when there is room, above it when there is not, and
  // always inside the dialog it belongs to.
  useLayoutEffect(() => {
    const box = container.getBoundingClientRect();
    const at = anchor.getBoundingClientRect();
    const width = Math.min(MENU_WIDTH, box.width - 16);
    const left = Math.max(8, Math.min(at.right - box.left - width, box.width - width - 8));
    const below = at.bottom - box.top + 4;
    const roomBelow = box.height - below - 8;
    const roomAbove = at.top - box.top - 12;
    // Its natural height, measured without the cap a previous pass put on it.
    const menu = menuRef.current;
    const natural = Math.min(menu ? menu.scrollHeight + (menu.offsetHeight - menu.clientHeight) : MENU_MAX_HEIGHT, MENU_MAX_HEIGHT);
    if (natural <= roomBelow || roomBelow >= roomAbove) {
      setStyle({ left, top: below, width, maxHeight: Math.min(MENU_MAX_HEIGHT, roomBelow) });
    } else {
      const maxHeight = Math.min(MENU_MAX_HEIGHT, roomAbove);
      setStyle({ left, top: at.top - box.top - 4 - Math.min(natural, maxHeight), width, maxHeight });
    }
  }, [anchor, container, rows.length]);

  // Not on a phone: focusing the field there raises the keyboard over the
  // list the reader opened the menu to see.
  useEffect(() => { if (autoFocus) inputRef.current?.focus({ preventScroll: true }); }, [autoFocus]);

  useEffect(() => {
    const outside = (event: MouseEvent) => {
      const target = event.target as Node;
      if (menuRef.current?.contains(target) || anchor.contains(target)) return;
      onClose();
    };
    document.addEventListener("mousedown", outside, true);
    return () => document.removeEventListener("mousedown", outside, true);
  }, [anchor, onClose]);

  useEffect(() => {
    menuRef.current?.querySelector<HTMLElement>("[data-active='true']")?.scrollIntoView({ block: "nearest" });
  }, [activeIndex]);

  const onKeyDown = (event: React.KeyboardEvent) => {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (rows.length === 0) return;
      const step = event.key === "ArrowDown" ? 1 : -1;
      setActive((activeIndex + step + rows.length) % rows.length);
    } else if (event.key === "Enter") {
      event.preventDefault();
      const row = rows[activeIndex];
      if (row) onPick(row.pick);
    } else if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      onClose();
    }
  };

  const indexOf = new Map(rows.map((row, position) => [row.key, position]));
  const renderRow = (row: Row) => {
    const rowIndex = indexOf.get(row.key) ?? 0;
    return (
      <button
        type="button"
        key={row.key}
        id={`organizer-menu-${row.key}`}
        role="option"
        aria-selected={rowIndex === activeIndex}
        data-active={rowIndex === activeIndex}
        className={`organizer-menu__row${row.tone ? ` organizer-menu__row--${row.tone}` : ""}`}
        style={row.color ? { "--col": row.color } as CSSProperties : undefined}
        onMouseEnter={() => setActive(rowIndex)}
        onClick={() => onPick(row.pick)}
      >
        <span className="organizer-menu__mark" aria-hidden="true">
          {row.tone === "create" ? <IconPlus /> : row.tone === "stay" ? <IconX /> : <IconFolder />}
        </span>
        <span className="organizer-menu__name">{row.label}</span>
        {row.hint && <span className="organizer-menu__hint">{row.hint}</span>}
        {row.current && <span className="organizer-menu__current" aria-label="Current"><IconCheck /></span>}
      </button>
    );
  };
  const listed = sections.filter((section) => !("pinned" in section));
  const pinned = sections.filter((section) => "pinned" in section).flatMap((section) => section.rows);

  return (
    <>
      <div className="organizer-menu__scrim" onMouseDown={onClose} aria-hidden="true" />
      <div
        ref={menuRef}
        className="organizer-menu"
        style={style}
        role="dialog"
        aria-label={title}
        onKeyDown={onKeyDown}
        data-sheet-nodrag=""
      >
        <p className="organizer-menu__title">{title}</p>
        <label className="organizer-menu__search">
          <IconSearch />
          <span className="sr-only">Find or name a collection</span>
          <input
            ref={inputRef}
            value={query}
            onChange={(event) => { setQuery(event.target.value); setActive(0); }}
            placeholder={parent ? "Find or name a sub-collection" : "Find or name a collection"}
            maxLength={120}
            role="combobox"
            aria-expanded="true"
            aria-controls="organizer-menu-list"
            aria-activedescendant={rows[activeIndex] ? `organizer-menu-${rows[activeIndex].key}` : undefined}
          />
        </label>
        <div className="organizer-menu__body" id="organizer-menu-list" role="listbox">
          <div className="organizer-menu__list">
            {listed.map((section) => (
              <div className="organizer-menu__section" key={section.label} role="group" aria-label={section.label}>
                <p className="organizer-menu__label">{section.label}</p>
                {section.rows.map(renderRow)}
              </div>
            ))}
            {listed.length === 0 && (
              <p className="organizer-menu__none">
                {query.trim() ? (pinned.some((row) => row.tone === "create") ? "No collection by that name yet." : "Nothing matches.") : "No other collections to choose from. Type a name to create one."}
              </p>
            )}
          </div>
          {pinned.length > 0 && <div className="organizer-menu__pinned">{pinned.map(renderRow)}</div>}
        </div>
      </div>
    </>
  );
}
