import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { createPortal } from "react-dom";
import { AssistantError, applyOrganizationPlan, createOrganizationPlan } from "../../lib/libraryAssistant";
import { getCollectionColor, getCollectionColorByHash } from "../../lib/collectionColors";
import { collectionLabel, compareCollectionPaths } from "../../lib/collectionTree";
import {
  EMPTY_BOARD, addGroup, buildBoard, groupPath, moveDocuments, movesFor, nameErrors,
  removeGroup, renameGroup, replayBoard, tallyBoard, type Board, type BoardGroup,
} from "../../lib/organizerBoard";
import type {
  OrganizationApplyResult, OrganizationPlan, OrganizationPlanDocument, OrganizationScope,
} from "../../types/libraryAssistant";
import { useMobileSheet } from "../../hooks/useMobileSheet";
import OrganizerDestinationMenu, { type DestinationPick } from "./OrganizerDestinationMenu";
import { IconCheck, IconFolder, IconOrganize, IconPlus, IconSearch, IconSliders, IconX } from "./icons";

interface Props {
  /** The collection being organized. Empty means the unfiled papers, unless
   *  documentIDs names a selection. */
  collection?: string;
  /** An explicit selection to organize, from the bulk bar. */
  documentIDs?: string[];
  /** Every collection the reader owns — the places a paper can be filed, and
   *  the colour each one wears. */
  collections?: string[];
  /** How many papers each existing collection already holds, so a proposal
   *  that files into one can say what it is joining. */
  collectionCounts?: Record<string, number>;
  /** How many papers the organizer is about to read, for the wait. */
  paperCount?: number;
  onClose: () => void;
  /** The moves that landed, so the library can offer to undo them. */
  onApplied: (result: OrganizationApplyResult) => void;
  /** Puts the papers that just moved back where they were. */
  onUndo?: () => void;
}

type Stage = "planning" | "failed" | "review" | "applying" | "complete";

/** What the open destination menu is deciding. */
type MenuState =
  | { kind: "paper"; anchor: HTMLElement; documentID: string; groupID: string | null }
  | { kind: "selection"; anchor: HTMLElement }
  | { kind: "add"; anchor: HTMLElement };

/** The last stretch of a plan's life, where it is worth saying that the clock
 *  is running even though running out is survivable. */
const EXPIRY_WARNING_MS = 3 * 60 * 1000;
const KEEP = "__stay";

function plural(count: number, one: string, many = `${one}s`): string {
  return `${count} ${count === 1 ? one : many}`;
}

function Chevron({ open }: { open: boolean }) {
  return (
    <svg className={`organizer-chevron${open ? " organizer-chevron--open" : ""}`} width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="9 6 15 12 9 18" />
    </svg>
  );
}

export default function LibraryAssistantModal({
  collection = "", documentIDs, collections = [], collectionCounts = {}, paperCount, onClose, onApplied, onUndo,
}: Props) {
  const [stage, setStage] = useState<Stage>("planning");
  const [plan, setPlan] = useState<OrganizationPlan | null>(null);
  const [board, setBoard] = useState<Board>(EMPTY_BOARD);
  const [dirty, setDirty] = useState(false);
  const [error, setError] = useState("");
  /** Something the organizer did on the reader's behalf — re-planned a plan
   *  that had expired, or left papers alone that moved elsewhere. */
  const [notice, setNotice] = useState("");
  const [result, setResult] = useState<OrganizationApplyResult | null>(null);
  const [hint, setHint] = useState("");
  const [existingOnly, setExistingOnly] = useState(false);
  const [refineOpen, setRefineOpen] = useState(false);
  const [confirmClose, setConfirmClose] = useState(false);
  const [draggedID, setDraggedID] = useState<string | null>(null);
  const [dropTarget, setDropTarget] = useState<string | null>(null);
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set());
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [lastClicked, setLastClicked] = useState<string | null>(null);
  const [menu, setMenu] = useState<MenuState | null>(null);
  const [flash, setFlash] = useState<string | null>(null);
  const [planningStep, setPlanningStep] = useState(0);
  const [clock, setClock] = useState(() => Date.now());
  const [modalEl, setModalEl] = useState<HTMLElement | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const autoScroll = useRef<number | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const planRef = useRef<OrganizationPlan | null>(null);
  const startedRef = useRef(false);

  const selectionScope = documentIDs && documentIDs.length > 0 ? documentIDs : undefined;
  const parent = plan?.parent_collection || collection;
  const isScoped = Boolean(parent);
  const parentLabel = parent ? collectionLabel(parent) : "";

  // ── The reader's collections ──────────────────────────────────
  const existingByKey = useMemo(() => {
    const map = new Map<string, string>();
    for (const path of collections) map.set(path.toLocaleLowerCase(), path);
    return map;
  }, [collections]);
  const existingPathOf = useCallback((group: Pick<BoardGroup, "name">) => (
    existingByKey.get(groupPath(group, parent).toLocaleLowerCase()) ?? null
  ), [existingByKey, parent]);
  const isExisting = useCallback((group: BoardGroup) => existingPathOf(group) !== null, [existingPathOf]);
  const colorOf = useCallback((path: string) => {
    const known = existingByKey.get(path.toLocaleLowerCase());
    return (known ? getCollectionColor(known, collections) : getCollectionColorByHash(path)).solid;
  }, [collections, existingByKey]);

  // ── Planning ──────────────────────────────────────────────────
  const scopeRequest = useCallback((overrides: Partial<OrganizationScope> = {}): OrganizationScope => ({
    collection: collection || undefined,
    documentIDs: selectionScope,
    ...overrides,
  }), [collection, selectionScope]);

  const makePlan = useCallback(async (options: { hint?: string; existingOnly?: boolean } = {}) => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setError("");
    setNotice("");
    setRefineOpen(false);
    setConfirmClose(false);
    setMenu(null);
    setPlanningStep(0);
    setStage("planning");
    try {
      const next = await createOrganizationPlan(scopeRequest(options), controller.signal);
      if (controller.signal.aborted) return;
      planRef.current = next;
      setPlan(next);
      setBoard(buildBoard(next, next.parent_collection || collection));
      setDirty(false);
      setCollapsed(new Set());
      setQuery("");
      setSelected(new Set());
      setResult(null);
      setStage("review");
    } catch (e) {
      if (controller.signal.aborted) return;
      setError(e instanceof Error ? e.message : "The assistant couldn't create a plan.");
      setStage(planRef.current ? "review" : "failed");
    }
  }, [collection, scopeRequest]);

  // Asking to organize is the instruction: the plan starts without a second
  // button to press. It changes nothing until it is reviewed and applied.
  useEffect(() => {
    if (startedRef.current) return;
    startedRef.current = true;
    void makePlan();
  }, [makePlan]);

  useEffect(() => {
    if (stage !== "planning") return;
    const id = window.setInterval(() => setPlanningStep((step) => Math.min(step + 1, 2)), 2600);
    return () => window.clearInterval(id);
  }, [stage]);

  const cancelPlanning = useCallback(() => {
    abortRef.current?.abort();
    if (planRef.current) setStage("review");
    else onClose();
  }, [onClose]);

  // ── Closing ───────────────────────────────────────────────────
  const dismiss = useCallback(() => {
    if (stage === "applying") return;
    if (stage === "planning") { cancelPlanning(); return; }
    // A reviewed board is work. It is not thrown away by a stray click.
    if (stage === "review" && dirty && !confirmClose) { setConfirmClose(true); return; }
    onClose();
  }, [cancelPlanning, confirmClose, dirty, onClose, stage]);
  const sheet = useMobileSheet({ onClose: dismiss });
  const sheetRef = sheet.ref;
  const attachModal = useCallback((node: HTMLElement | null) => {
    sheetRef(node);
    setModalEl(node);
  }, [sheetRef]);

  // ── The board on screen ───────────────────────────────────────
  const errors = useMemo(() => nameErrors(board, isScoped), [board, isScoped]);
  const moves = useMemo(() => movesFor(board, parent), [board, parent]);
  const tally = useMemo(() => tallyBoard(board, isExisting), [board, isExisting]);
  const totalPapers = moves.length + board.unplaced.length;

  const normalizedQuery = query.trim().toLocaleLowerCase();
  const matches = useCallback((document: OrganizationPlanDocument) => (
    !normalizedQuery
    || `${document.title} ${document.authors ?? ""} ${document.venue ?? ""} ${document.year ?? ""}`
      .toLocaleLowerCase().includes(normalizedQuery)
  ), [normalizedQuery]);

  /** A destination name match keeps that whole destination visible;
   *  otherwise the filter narrows its papers. */
  const visible = useMemo(() => board.groups
    .map((group) => {
      const named = Boolean(normalizedQuery) && group.name.toLocaleLowerCase().includes(normalizedQuery);
      return { group, documents: named ? group.documents : group.documents.filter(matches) };
    })
    .filter(({ documents }) => !normalizedQuery || documents.length > 0),
  [board.groups, matches, normalizedQuery]);
  const visibleExisting = visible.filter(({ group }) => isExisting(group));
  const visibleNew = visible.filter(({ group }) => !isExisting(group));
  const visibleUnplaced = useMemo(() => board.unplaced.filter(matches), [board.unplaced, matches]);

  /** Every row on screen, top to bottom — the order a shift-click range runs
   *  along. */
  const rowOrder = useMemo(() => [
    ...[...visibleExisting, ...visibleNew].flatMap(({ group, documents }) => (
      collapsed.has(group.id) && !normalizedQuery ? [] : documents.map((document) => document.id)
    )),
    ...(collapsed.has(KEEP) && !normalizedQuery ? [] : visibleUnplaced.map((document) => document.id)),
  ], [visibleExisting, visibleNew, visibleUnplaced, collapsed, normalizedQuery]);

  // ── Editing the board ─────────────────────────────────────────
  const reveal = useCallback((target: string) => {
    setCollapsed((current) => {
      if (!current.has(target)) return current;
      const next = new Set(current);
      next.delete(target);
      return next;
    });
    setFlash(target);
  }, []);

  useEffect(() => {
    if (!flash) return;
    document.getElementById(`organizer-dest-${flash}`)?.scrollIntoView({ block: "nearest", behavior: "smooth" });
    const id = window.setTimeout(() => setFlash(null), 900);
    return () => window.clearTimeout(id);
  }, [flash]);

  const edit = useCallback((next: Board) => {
    setBoard(next);
    setDirty(true);
    setConfirmClose(false);
    setError("");
  }, []);

  const fileInto = useCallback((ids: string[], targetGroupID: string | null, source: Board = board) => {
    edit(moveDocuments(source, ids, targetGroupID));
    if (ids.length > 0) reveal(targetGroupID ?? KEEP);
    setSelected((current) => {
      if (!ids.some((id) => current.has(id))) return current;
      const next = new Set(current);
      for (const id of ids) next.delete(id);
      return next;
    });
  }, [board, edit, reveal]);

  /** Turns a menu choice into a destination on the board, adding the
   *  destination first when the choice names one that is not there yet. */
  const applyPick = (pick: DestinationPick, ids: string[]) => {
    if (pick.kind === "stay") { fileInto(ids, null); return; }
    if (pick.kind === "group") { fileInto(ids, pick.id); return; }
    const name = pick.kind === "existing" && parent && pick.path.startsWith(`${parent}/`)
      ? pick.path.slice(parent.length + 1)
      : pick.kind === "existing" ? pick.path : pick.name;
    const added = addGroup(board, name, parent, pick.kind === "existing" ? name : "");
    if (ids.length > 0) fileInto(ids, added.groupID, added.board);
    else { edit(added.board); reveal(added.groupID); }
  };

  const onMenuPick = (pick: DestinationPick) => {
    if (!menu) return;
    const ids = menu.kind === "paper" ? [menu.documentID] : menu.kind === "selection" ? [...selected] : [];
    applyPick(pick, ids);
    setMenu(null);
  };

  const dropGroup = (groupID: string) => {
    edit(removeGroup(board, groupID));
    setCollapsed((current) => {
      if (!current.has(groupID)) return current;
      const next = new Set(current);
      next.delete(groupID);
      return next;
    });
  };

  const toggleCollapsed = (target: string) => setCollapsed((current) => {
    const next = new Set(current);
    if (next.has(target)) next.delete(target);
    else next.add(target);
    return next;
  });

  // ── Selecting ─────────────────────────────────────────────────
  const toggleSelected = (documentID: string, extend: boolean) => {
    setSelected((current) => {
      const next = new Set(current);
      if (extend && lastClicked && lastClicked !== documentID) {
        const from = rowOrder.indexOf(lastClicked);
        const to = rowOrder.indexOf(documentID);
        if (from >= 0 && to >= 0) {
          const [start, end] = from < to ? [from, to] : [to, from];
          for (const id of rowOrder.slice(start, end + 1)) next.add(id);
          return next;
        }
      }
      if (next.has(documentID)) next.delete(documentID);
      else next.add(documentID);
      return next;
    });
    setLastClicked(documentID);
  };

  // ── Dragging ──────────────────────────────────────────────────
  const stopAutoScroll = () => {
    if (autoScroll.current !== null) {
      window.clearInterval(autoScroll.current);
      autoScroll.current = null;
    }
  };
  useEffect(() => () => stopAutoScroll(), []);

  const startDrag = (event: React.DragEvent<HTMLElement>, documentID: string) => {
    event.dataTransfer.effectAllowed = "move";
    event.dataTransfer.setData("text/plain", documentID);
    setDraggedID(documentID);
    setMenu(null);
  };
  const finishDrag = () => { setDraggedID(null); setDropTarget(null); stopAutoScroll(); };

  /** The board is taller than the dialog, and a dragged paper cannot be put
   *  down to scroll. Near either edge the list scrolls itself for as long as
   *  the drag hovers there. */
  const edgeScroll = (event: React.DragEvent<HTMLElement>) => {
    const el = scrollRef.current;
    if (!el) return;
    const box = el.getBoundingClientRect();
    const zone = 64;
    const step = event.clientY - box.top < zone ? -12 : box.bottom - event.clientY < zone ? 12 : 0;
    if (step === 0) { stopAutoScroll(); return; }
    if (autoScroll.current !== null) return;
    autoScroll.current = window.setInterval(() => el.scrollBy({ top: step }), 16);
  };

  /** The handlers that make an element somewhere a paper can be dropped. */
  const dropProps = (target: string) => ({
    onDragOver: (event: React.DragEvent<HTMLElement>) => {
      if (!draggedID) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = "move";
      if (dropTarget !== target) setDropTarget(target);
    },
    onDragLeave: (event: React.DragEvent<HTMLElement>) => {
      if (event.currentTarget.contains(event.relatedTarget as Node | null)) return;
      setDropTarget((current) => current === target ? null : current);
    },
    onDrop: (event: React.DragEvent<HTMLElement>) => {
      event.preventDefault();
      const documentID = event.dataTransfer.getData("text/plain") || draggedID;
      // Dragging one of several selected papers carries the whole selection —
      // the same thing the library's own list does.
      if (documentID) fileInto(selected.has(documentID) ? [...selected] : [documentID], target === KEEP ? null : target);
      finishDrag();
    },
  });

  // ── Applying ──────────────────────────────────────────────────
  const sendMoves = useCallback(async (
    targetPlan: OrganizationPlan, targetBoard: Board, allowRetry: boolean,
  ): Promise<OrganizationApplyResult> => {
    try {
      return await applyOrganizationPlan(targetPlan.id, movesFor(targetBoard, parent));
    } catch (e) {
      // The plan is a fifteen-minute token over work that invites taking your
      // time. When it runs out — or a paper moved in another tab — the board
      // is still exactly what the reader meant, so re-plan the same scope and
      // replay it rather than making them do it all again.
      if (!allowRetry || !(e instanceof AssistantError) || !e.isStalePlan) throw e;
      const next = await createOrganizationPlan(scopeRequest());
      const replayed = replayBoard(next, targetBoard);
      planRef.current = next;
      setPlan(next);
      setBoard(replayed.board);
      if (movesFor(replayed.board, parent).length === 0) {
        throw new AssistantError(
          "These papers have moved elsewhere since the plan was made. Nothing was changed.",
          "", 409,
        );
      }
      if (replayed.dropped.length > 0) {
        setNotice(`${plural(replayed.dropped.length, "paper")} moved elsewhere while you were reviewing, and ${replayed.dropped.length === 1 ? "was" : "were"} left alone.`);
      }
      return sendMoves(next, replayed.board, false);
    }
  }, [parent, scopeRequest]);

  const canApply = stage === "review" && moves.length > 0 && errors.size === 0;
  const apply = useCallback(async () => {
    if (!plan || !canApply) return;
    setError("");
    setMenu(null);
    setConfirmClose(false);
    setStage("applying");
    try {
      const applyResult = await sendMoves(plan, board, true);
      setResult(applyResult);
      onApplied(applyResult);
      setStage("complete");
    } catch (e) {
      // The board survives a failure. It is the reader's work, not the plan's.
      setError(e instanceof Error ? e.message : "Couldn't apply the plan.");
      setStage("review");
    }
  }, [board, canApply, onApplied, plan, sendMoves]);

  // ── Keys ──────────────────────────────────────────────────────
  const menuOpen = menu !== null;
  useEffect(() => {
    const handler = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        if (menuOpen) setMenu(null);
        else if (confirmClose) setConfirmClose(false);
        else dismiss();
      } else if (event.key === "Enter" && (event.metaKey || event.ctrlKey) && canApply && !menuOpen) {
        event.preventDefault();
        void apply();
      }
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [apply, canApply, confirmClose, dismiss, menuOpen]);

  // ── The clock on the plan ─────────────────────────────────────
  const expiresAt = plan?.expires_at ? Date.parse(plan.expires_at) : 0;
  useEffect(() => {
    if (stage !== "review" || !expiresAt) return;
    const id = window.setInterval(() => setClock(Date.now()), 15000);
    return () => window.clearInterval(id);
  }, [stage, expiresAt]);
  const msLeft = expiresAt ? expiresAt - clock : 0;
  const expirySoon = Boolean(expiresAt) && msLeft < EXPIRY_WARNING_MS;

  // ── Copy ──────────────────────────────────────────────────────
  const noun = isScoped ? "sub-collection" : "collection";
  const title = isScoped
    ? `Organize “${parentLabel}”`
    : selectionScope ? `Organize ${plural(selectionScope.length, "selected paper")}` : "Organize unfiled papers";
  const subtitle = isScoped
    ? "Splits the papers filed directly here into sub-collections."
    : "Files into your existing collections first. New ones only where several papers share a topic.";
  const stayTitle = isScoped ? `Staying in “${parentLabel}”` : selectionScope ? "Not moving" : "Left unfiled";
  const stayAction = isScoped ? `Keep in “${parentLabel}”` : selectionScope ? "Don't move" : "Leave unfiled";
  const stayNote = isScoped
    ? "General to the whole collection, or no sub-collection fits."
    : "No clear home yet. Move one into a collection, or leave it for later.";
  const planningSteps = isScoped
    ? [`Reading the papers in “${parentLabel}”`, "Looking for its natural sub-areas", "Drafting sub-collections"]
    : [
      paperCount ? `Reading ${plural(paperCount, "paper")}` : "Reading titles and overviews",
      collections.length > 0 ? `Matching them to your ${plural(collections.length, "collection")}` : "Looking for shared topics",
      "Checking what is left for a shared topic",
    ];
  const refineIdeas = isScoped
    ? ["Fewer, broader sub-collections", "More specific sub-collections", "Group by method"]
    : ["Fewer, broader collections", "Group by method", "Group by application area"];

  const tallyParts = [
    tally.existingPapers > 0 && `${tally.existingPapers} into ${plural(tally.existingGroups, `existing ${noun}`)}`,
    tally.newPapers > 0 && `${tally.newPapers} into ${plural(tally.newGroups, `new ${noun}`)}`,
    tally.staying > 0 && `${tally.staying} ${isScoped || selectionScope ? "not moving" : "left unfiled"}`,
  ].filter(Boolean) as string[];

  // ── Menus ─────────────────────────────────────────────────────
  const destinationOptions = useMemo(() => board.groups.map((group) => {
    const path = groupPath(group, parent);
    return { id: group.id, path, color: colorOf(path), existing: isExisting(group), count: group.documents.length };
  }), [board.groups, colorOf, isExisting, parent]);
  const otherCollections = useMemo(() => {
    const onBoard = new Set(board.groups.map((group) => groupPath(group, parent).toLocaleLowerCase()));
    return collections
      .filter((path) => !onBoard.has(path.toLocaleLowerCase()))
      // Subdividing only files into the collection's own children.
      .filter((path) => !parent || (path.startsWith(`${parent}/`) && !path.slice(parent.length + 1).includes("/")))
      .sort(compareCollectionPaths)
      .map((path) => ({ path, color: colorOf(path) }));
  }, [board.groups, collections, colorOf, parent]);

  const openMenu = (next: MenuState) => setMenu((current) => (
    current && current.anchor === next.anchor ? null : next
  ));

  // ── Pieces ────────────────────────────────────────────────────
  const paperRow = (document: OrganizationPlanDocument, groupID: string | null) => {
    const isSelected = selected.has(document.id);
    const meta = [document.authors, document.venue, document.year].filter(Boolean).join(" · ");
    return (
      <li
        className={`organizer-paper${draggedID === document.id ? " organizer-paper--dragging" : ""}${isSelected ? " organizer-paper--selected" : ""}`}
        key={document.id}
        draggable={!sheet.isPhone}
        onDragStart={sheet.isPhone ? undefined : (event) => startDrag(event, document.id)}
        onDragEnd={sheet.isPhone ? undefined : finishDrag}
        onClick={(event) => {
          if ((event.target as HTMLElement).closest("button, input, label")) return;
          toggleSelected(document.id, event.shiftKey);
        }}
      >
        <label className="organizer-paper__pick">
          <span className="sr-only">Select {document.title}</span>
          <input
            type="checkbox"
            checked={isSelected}
            onClick={(event) => {
              event.preventDefault();
              toggleSelected(document.id, event.shiftKey);
            }}
            onChange={() => {}}
          />
        </label>
        <div className="organizer-paper__copy">
          <span className="organizer-paper__title" title={document.title}>{document.title}</span>
          {meta && <span className="organizer-paper__meta">{meta}</span>}
        </div>
        <button
          type="button"
          className="organizer-paper__move"
          aria-haspopup="dialog"
          aria-expanded={menu?.kind === "paper" && menu.documentID === document.id}
          aria-label={`Move “${document.title}” somewhere else`}
          onClick={(event) => openMenu({ kind: "paper", anchor: event.currentTarget, documentID: document.id, groupID })}
        >
          Move
          <Chevron open />
        </button>
      </li>
    );
  };

  const groupCard = (group: BoardGroup, documents: OrganizationPlanDocument[]) => {
    const path = groupPath(group, parent);
    const existingPath = existingPathOf(group);
    const groupError = errors.get(group.id);
    const open = !collapsed.has(group.id) || Boolean(normalizedQuery);
    // An existing collection is a fact, not a suggestion: it is only renamed
    // by typing over a name the reader gave it themselves.
    const locked = existingPath !== null && group.name === group.proposedName;
    const before = existingPath ? (collectionCounts[existingPath] ?? 0) : 0;
    const prefix = isScoped ? `${parentLabel} /` : locked && path.includes("/") ? `${path.slice(0, path.lastIndexOf("/")).replaceAll("/", " / ")} /` : "";
    const shown = locked && !isScoped ? collectionLabel(path) : group.name;
    return (
      <article
        className={`organizer-group${existingPath ? "" : " organizer-group--new"}${dropTarget === group.id ? " organizer-group--drop" : ""}${flash === group.id ? " organizer-group--flash" : ""}`}
        key={group.id}
        id={`organizer-dest-${group.id}`}
        style={{ "--col": colorOf(path) } as CSSProperties}
        {...dropProps(group.id)}
      >
        <header className="organizer-group__head">
          <button
            type="button"
            className="organizer-group__toggle"
            onClick={() => toggleCollapsed(group.id)}
            aria-expanded={open}
            aria-controls={`organizer-papers-${group.id}`}
            aria-label={`${open ? "Hide" : "Show"} the papers in ${shown || "this collection"}`}
          >
            <Chevron open={open} />
          </button>
          <span className="organizer-group__mark" aria-hidden="true"><IconFolder /></span>
          <div className="organizer-group__title">
            {prefix && <span className="organizer-group__prefix">{prefix}</span>}
            {locked ? (
              <strong className="organizer-group__name">{shown}</strong>
            ) : (
              <label className="organizer-group__rename">
                <span className="sr-only">Name of this new {noun}</span>
                <input
                  value={group.name}
                  onChange={(event) => edit(renameGroup(board, group.id, event.target.value))}
                  aria-invalid={Boolean(groupError)}
                  placeholder={`Name this ${noun}`}
                  maxLength={120}
                  size={Math.max(8, Math.min(group.name.length + 1, 44))}
                />
              </label>
            )}
            <span className={`organizer-badge${existingPath ? "" : " organizer-badge--new"}`}>
              {existingPath ? (before > 0 ? `Existing · ${plural(before, "paper")}` : "Existing") : "New"}
            </span>
          </div>
          <span className="organizer-group__count" title={plural(group.documents.length, "paper")}>
            {normalizedQuery ? `${documents.length}/${group.documents.length}` : `+${group.documents.length}`}
          </span>
          <button
            type="button"
            className="organizer-icon-btn"
            onClick={() => dropGroup(group.id)}
            title={`Drop this destination. Its papers go back to “${stayTitle}”.`}
            aria-label={`Drop the destination ${shown || "without a name"}`}
          >
            <IconX />
          </button>
        </header>
        {groupError
          ? <p className="organizer-group__error" role="alert">{groupError}</p>
          : group.rationale && group.name === group.proposedName && <p className="organizer-group__why">{group.rationale}</p>}
        {open && (
          <ul className="organizer-papers" id={`organizer-papers-${group.id}`}>
            {documents.length > 0
              ? documents.map((document) => paperRow(document, group.id))
              : <li className="organizer-papers__empty">{sheet.isPhone ? "Nothing here yet. Use “Move” on a paper to file it here." : "Nothing here yet. Drop papers on this card."}</li>}
          </ul>
        )}
      </article>
    );
  };

  const railItem = (group: BoardGroup) => {
    const path = groupPath(group, parent);
    return (
      <button
        type="button"
        key={group.id}
        className={`organizer-rail__item${dropTarget === group.id ? " organizer-rail__item--drop" : ""}`}
        style={{ "--col": colorOf(path) } as CSSProperties}
        onClick={() => reveal(group.id)}
        title={path}
        {...dropProps(group.id)}
      >
        <span className="organizer-rail__dot" aria-hidden="true" />
        <span className="organizer-rail__name">{(isScoped ? group.name : collectionLabel(path)) || "Unnamed"}</span>
        <span className="organizer-rail__count">{group.documents.length}</span>
      </button>
    );
  };

  const existingGroups = board.groups.filter(isExisting);
  const newGroups = board.groups.filter((group) => !isExisting(group));
  const stayOpen = !collapsed.has(KEEP) || Boolean(normalizedQuery);
  const nothingProposed = stage === "review" && plan !== null && plan.groups.length === 0 && !dirty;

  // ── Done ──────────────────────────────────────────────────────
  const landed = useMemo(() => {
    if (!result) return [];
    const counts = new Map<string, number>();
    for (const move of result.moves) counts.set(move.collection, (counts.get(move.collection) ?? 0) + 1);
    const created = new Set(result.created ?? []);
    return [...counts].map(([path, moved]) => ({ path, moved, created: created.has(path) }))
      .sort((a, b) => Number(a.created) - Number(b.created) || b.moved - a.moved);
  }, [result]);

  const busy = stage === "planning" || stage === "applying";

  return createPortal(
    <div className="organizer-backdrop" onMouseDown={dismiss}>
      <section
        ref={attachModal}
        className={`organizer organizer--${stage}${sheet.isPhone ? " organizer--sheet" : ""}`}
        role="dialog"
        aria-modal="true"
        aria-labelledby="organizer-title"
        aria-busy={busy}
        onMouseDown={(event) => event.stopPropagation()}
      >
        {sheet.isPhone && <div className="sheet-grab" data-sheet-handle aria-hidden="true" />}
        <header className="organizer__head">
          <span className="organizer__glyph" aria-hidden="true"><IconOrganize /></span>
          <div className="organizer__titles">
            <h2 id="organizer-title">{title}</h2>
            {(stage === "planning" || stage === "review" || stage === "applying") && <p>{subtitle}</p>}
          </div>
          {stage !== "applying" && (
            <button type="button" className="organizer-icon-btn organizer__close" onClick={dismiss} aria-label="Close organizer">
              <IconX />
            </button>
          )}
        </header>

        {stage === "planning" && (
          <div className="organizer__body organizer-planning" role="status" aria-live="polite">
            <div className="organizer-planning__status">
              <span className="organizer-spinner" aria-hidden="true" />
              <strong key={planningStep}>{planningSteps[planningStep]}…</strong>
            </div>
            <p className="organizer-planning__note">Nothing moves until you have reviewed the plan.</p>
            <div className="organizer-planning__ghost" aria-hidden="true">
              {[5, 3, 4].map((rows, card) => (
                <div className="organizer-ghost" key={card}>
                  <div className="organizer-ghost__head"><span /><span /></div>
                  {Array.from({ length: rows }, (_, row) => <div className="organizer-ghost__row" key={row}><span /><span /></div>)}
                </div>
              ))}
            </div>
          </div>
        )}

        {stage === "failed" && (
          <div className="organizer__body organizer-state">
            <span className="organizer-state__glyph organizer-state__glyph--warn" aria-hidden="true"><IconX /></span>
            <h3>Couldn't make a plan</h3>
            <p role="alert">{error || "The assistant couldn't create a plan."}</p>
            <p className="organizer-state__quiet">Nothing in your library was changed.</p>
          </div>
        )}

        {(stage === "review" || stage === "applying") && plan && (
          <div className="organizer__body organizer-review" aria-hidden={stage === "applying" || undefined}>
            <nav className="organizer-rail" aria-label="Destinations in this plan">
              {existingGroups.length > 0 && (
                <div className="organizer-rail__section">
                  <p className="organizer-rail__label">Existing {noun}s</p>
                  {existingGroups.map(railItem)}
                </div>
              )}
              {newGroups.length > 0 && (
                <div className="organizer-rail__section organizer-rail__section--new">
                  <p className="organizer-rail__label">New {noun}s</p>
                  {newGroups.map(railItem)}
                </div>
              )}
              <div className="organizer-rail__section organizer-rail__section--stay">
                <button
                  type="button"
                  className={`organizer-rail__item organizer-rail__item--stay${dropTarget === KEEP ? " organizer-rail__item--drop" : ""}`}
                  onClick={() => reveal(KEEP)}
                  {...dropProps(KEEP)}
                >
                  <span className="organizer-rail__dot" aria-hidden="true" />
                  <span className="organizer-rail__name">{stayTitle}</span>
                  <span className="organizer-rail__count">{board.unplaced.length}</span>
                </button>
              </div>
              {!sheet.isPhone && totalPapers > 1 && (
                <p className="organizer-rail__tip">Drag papers between destinations, or select several and move them together.</p>
              )}
            </nav>

            <div className="organizer-main" ref={scrollRef} onDragOver={edgeScroll} data-sheet-nodrag={sheet.isPhone ? "" : undefined}>
              <div className="organizer-toolbar">
                <label className="organizer-search">
                  <IconSearch />
                  <span className="sr-only">Filter the papers and destinations in this plan</span>
                  <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={`Filter ${plural(totalPapers, "paper")}`} />
                </label>
                <button
                  type="button"
                  className="organizer-btn"
                  aria-haspopup="dialog"
                  onClick={(event) => openMenu({ kind: "add", anchor: event.currentTarget })}
                >
                  <IconPlus /> <span>Add destination</span>
                </button>
                <button
                  type="button"
                  className={`organizer-btn${refineOpen ? " organizer-btn--on" : ""}`}
                  onClick={() => setRefineOpen((open) => !open)}
                  aria-expanded={refineOpen}
                  aria-controls="organizer-refine"
                >
                  <IconSliders /> <span>Refine</span>
                </button>
              </div>

              {refineOpen && (
                <form
                  className="organizer-refine"
                  id="organizer-refine"
                  onSubmit={(event) => { event.preventDefault(); void makePlan({ hint, existingOnly }); }}
                >
                  <label className="organizer-refine__field">
                    <span>How should the assistant group them instead?</span>
                    <input
                      value={hint}
                      onChange={(event) => setHint(event.target.value)}
                      maxLength={280}
                      placeholder="e.g. by method rather than by topic"
                      autoFocus
                    />
                  </label>
                  <div className="organizer-refine__ideas">
                    {refineIdeas.map((idea) => (
                      <button type="button" key={idea} className={`organizer-chip${hint === idea ? " organizer-chip--on" : ""}`} onClick={() => setHint(hint === idea ? "" : idea)}>{idea}</button>
                    ))}
                  </div>
                  <label className="organizer-refine__switch">
                    <input type="checkbox" checked={existingOnly} onChange={(event) => setExistingOnly(event.target.checked)} />
                    <span>Only use {noun}s I already have</span>
                  </label>
                  <div className="organizer-refine__foot">
                    <p>{dirty ? "Re-planning replaces this plan, including your changes to it." : "Re-planning replaces the plan below."}</p>
                    <button type="submit" className="organizer-btn organizer-btn--primary">Re-plan</button>
                  </div>
                </form>
              )}

              {error && stage === "review" && <p className="organizer-banner organizer-banner--error" role="alert">{error}</p>}
              {notice && <p className="organizer-banner" role="status">{notice}</p>}
              {Boolean(plan.deferred) && (
                <p className="organizer-banner" role="note">
                  This plan covers the first {totalPapers} papers. The other {plan.deferred} are untouched, and you can organize them next.
                </p>
              )}
              {nothingProposed && (
                <div className="organizer-callout" role="status">
                  <strong>{isScoped ? "No split suggested" : "Nothing to file"}</strong>
                  <p>{plan.summary}</p>
                  {board.unplaced.length > 0 && (
                    <p>Use “Move” to file papers yourself, or Refine to steer the plan.</p>
                  )}
                </div>
              )}

              {visibleExisting.length > 0 && (
                <section className="organizer-section" aria-label={`Into existing ${noun}s`}>
                  <h3 className="organizer-section__label">Into existing {noun}s <span>{plural(visibleExisting.reduce((n, entry) => n + entry.documents.length, 0), "paper")}</span></h3>
                  {visibleExisting.map(({ group, documents }) => groupCard(group, documents))}
                </section>
              )}
              {visibleNew.length > 0 && (
                <section className="organizer-section" aria-label={`New ${noun}s`}>
                  <h3 className="organizer-section__label">New {noun}s <span>{plural(visibleNew.reduce((n, entry) => n + entry.documents.length, 0), "paper")}</span></h3>
                  {visibleNew.map(({ group, documents }) => groupCard(group, documents))}
                </section>
              )}

              {(board.unplaced.length > 0 || draggedID !== null) && (!normalizedQuery || visibleUnplaced.length > 0) && (
                <section
                  className={`organizer-section organizer-stay${dropTarget === KEEP ? " organizer-stay--drop" : ""}${flash === KEEP ? " organizer-group--flash" : ""}`}
                  id={`organizer-dest-${KEEP}`}
                  aria-label={stayTitle}
                  {...dropProps(KEEP)}
                >
                  <header className="organizer-stay__head">
                    <button type="button" className="organizer-group__toggle" onClick={() => toggleCollapsed(KEEP)} aria-expanded={stayOpen} aria-label={`${stayOpen ? "Hide" : "Show"} the papers that are ${stayTitle.toLocaleLowerCase()}`}>
                      <Chevron open={stayOpen} />
                    </button>
                    <h3 className="organizer-section__label">{stayTitle} <span>{normalizedQuery ? `${visibleUnplaced.length}/${board.unplaced.length}` : plural(board.unplaced.length, "paper")}</span></h3>
                  </header>
                  <p className="organizer-stay__note">{stayNote}</p>
                  {stayOpen && visibleUnplaced.length > 0 && (
                    <ul className="organizer-papers">{visibleUnplaced.map((document) => paperRow(document, null))}</ul>
                  )}
                </section>
              )}

              {normalizedQuery && visible.length === 0 && visibleUnplaced.length === 0 && (
                <p className="organizer-none">No paper or destination matches “{query.trim()}”.</p>
              )}

              {selected.size > 0 && (
                <div className="organizer-dock" role="group" aria-label="Selected papers">
                  <strong>{selected.size} selected</strong>
                  <button
                    type="button"
                    className="organizer-btn organizer-btn--primary"
                    aria-haspopup="dialog"
                    onClick={(event) => openMenu({ kind: "selection", anchor: event.currentTarget })}
                  >
                    Move to… <Chevron open />
                  </button>
                  <button type="button" className="organizer-btn organizer-btn--quiet" onClick={() => setSelected(new Set())}>Clear</button>
                </div>
              )}
            </div>

            {stage === "applying" && (
              <div className="organizer-veil" role="status">
                <span className="organizer-spinner" aria-hidden="true" />
                <strong>Filing {plural(moves.length, "paper")}…</strong>
              </div>
            )}
          </div>
        )}

        {stage === "complete" && result && (
          <div className="organizer__body organizer-state organizer-state--done" role="status" aria-live="polite">
            <span className="organizer-state__glyph" aria-hidden="true"><IconCheck /></span>
            <h3>{plural(result.moved, "paper")} filed</h3>
            <p>
              Into {plural(landed.length, noun)}
              {landed.some((entry) => entry.created) && `, ${landed.filter((entry) => entry.created).length} of them new`}.
            </p>
            <ul className="organizer-landed">
              {landed.map((entry) => (
                <li key={entry.path} style={{ "--col": colorOf(entry.path) } as CSSProperties}>
                  <span className="organizer-group__mark" aria-hidden="true"><IconFolder /></span>
                  <span className="organizer-landed__name" title={entry.path}>{entry.path.replaceAll("/", " / ")}</span>
                  {entry.created && <span className="organizer-badge organizer-badge--new">New</span>}
                  <span className="organizer-landed__count">+{entry.moved}</span>
                </li>
              ))}
            </ul>
            {result.failed && result.failed.length > 0 && (
              <p className="organizer-banner organizer-banner--error">
                {plural(result.failed.length, "paper")} couldn't be filed and {result.failed.length === 1 ? "is" : "are"} still where {result.failed.length === 1 ? "it was" : "they were"}. Organizing again will pick {result.failed.length === 1 ? "it" : "them"} up.
              </p>
            )}
            {Boolean(plan?.deferred) && (
              <p className="organizer-state__quiet">{plural(plan?.deferred ?? 0, "more paper")} {plan?.deferred === 1 ? "is" : "are"} waiting to be organized.</p>
            )}
          </div>
        )}

        <footer className="organizer__foot">
          {stage === "planning" && <>
            <span className="organizer__foot-note" />
            <button type="button" className="organizer-btn" onClick={cancelPlanning}>Cancel</button>
          </>}
          {stage === "failed" && <>
            <span className="organizer__foot-note" />
            <button type="button" className="organizer-btn" onClick={onClose}>Close</button>
            <button type="button" className="organizer-btn organizer-btn--primary" onClick={() => void makePlan({ hint, existingOnly })}>Try again</button>
          </>}
          {(stage === "review" || stage === "applying") && (confirmClose ? <>
            <span className="organizer__foot-note organizer__foot-note--strong" role="alert">Discard this plan and your changes to it?</span>
            <button type="button" className="organizer-btn" onClick={() => setConfirmClose(false)} autoFocus>Keep reviewing</button>
            <button type="button" className="organizer-btn organizer-btn--danger" onClick={onClose}>Discard</button>
          </> : <>
            <span className="organizer__foot-note">
              {expirySoon
                ? (msLeft > 0
                  ? `This plan refreshes in about ${Math.max(1, Math.round(msLeft / 60000))} min. Your changes are kept.`
                  : "This plan will be refreshed when you apply it. Your changes are kept.")
                : tallyParts.join(" · ")}
            </span>
            <button type="button" className="organizer-btn" onClick={dismiss} disabled={stage === "applying"}>Cancel</button>
            <button
              type="button"
              className="organizer-btn organizer-btn--primary"
              onClick={() => void apply()}
              disabled={!canApply}
              title={errors.size > 0 ? "Fix the highlighted names first" : moves.length === 0 ? "Nothing is set to move" : "Ctrl/⌘ + Enter"}
            >
              {moves.length > 0 ? `${isScoped ? "Move" : "File"} ${plural(moves.length, "paper")}` : "Nothing to file"}
            </button>
          </>)}
          {stage === "complete" && result && <>
            <span className="organizer__foot-note" />
            {onUndo && result.moved > 0 && <button type="button" className="organizer-btn" onClick={onUndo}>Undo</button>}
            {Boolean(plan?.deferred) && (
              <button type="button" className="organizer-btn" onClick={() => void makePlan({ hint, existingOnly })}>Organize the next {Math.min(plan?.deferred ?? 0, 150)}</button>
            )}
            <button type="button" className="organizer-btn organizer-btn--primary" onClick={onClose} autoFocus>Done</button>
          </>}
        </footer>

        {menu && modalEl && (
          <OrganizerDestinationMenu
            key={menu.kind === "paper" ? menu.documentID : menu.kind}
            anchor={menu.anchor}
            container={modalEl}
            title={menu.kind === "add" ? "Add a destination" : menu.kind === "selection" ? `Move ${plural(selected.size, "paper")} to` : "Move to"}
            destinations={menu.kind === "add" ? [] : destinationOptions}
            others={otherCollections}
            currentID={menu.kind === "paper" ? menu.groupID : undefined}
            stayLabel={menu.kind === "add" ? undefined : stayAction}
            parent={parent}
            createNoun={`New ${noun}`}
            autoFocus={!sheet.isPhone}
            onPick={onMenuPick}
            onClose={() => setMenu(null)}
          />
        )}
      </section>
    </div>,
    document.body,
  );
}
