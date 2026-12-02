import type {
  OrganizationMove, OrganizationPlan, OrganizationPlanDocument,
} from "../types/libraryAssistant";

/**
 * The review board behind the organizer: where every paper in a plan is
 * headed, as the reader has left it. The plan proposes; the board is what
 * gets applied. Everything here is pure so the rules of a review — what a
 * move does, when a name is a problem, what survives a re-plan — can be
 * tested without a dialog around them.
 */

export interface BoardGroup {
  id: string;
  /** What the reader edits. A leaf name when one collection is being
   *  subdivided, a full collection path otherwise. */
  name: string;
  /** The name the plan proposed. The rationale argues for this one. */
  proposedName: string;
  rationale: string;
  documents: OrganizationPlanDocument[];
}

export interface Board {
  groups: BoardGroup[];
  /** Papers the plan authorizes and nobody has filed: they stay where they
   *  are when the plan is applied. */
  unplaced: OrganizationPlanDocument[];
}

export const EMPTY_BOARD: Board = { groups: [], unplaced: [] };

/** A collection path as the server will read it: levels trimmed, empty ones
 *  dropped. */
export function normalizePath(path: string): string {
  return path.split("/").map((segment) => segment.trim()).filter(Boolean).join("/");
}

function leafName(path: string, parent: string): string {
  const prefix = parent ? `${parent}/` : "";
  return prefix && path.startsWith(prefix) ? path.slice(prefix.length) : path;
}

/** The full path a group files into. */
export function groupPath(group: Pick<BoardGroup, "name">, parent: string): string {
  const name = normalizePath(group.name);
  return parent && name ? `${parent}/${name}` : name;
}

let nextGroupID = 0;
function newGroupID(): string {
  nextGroupID += 1;
  return `g${nextGroupID}`;
}

export function buildBoard(plan: OrganizationPlan, parent: string): Board {
  return {
    groups: plan.groups.map((group) => {
      const name = leafName(group.collection, parent);
      return { id: newGroupID(), name, proposedName: name, rationale: group.rationale, documents: group.documents };
    }),
    unplaced: plan.unplaced ?? [],
  };
}

export function allDocuments(board: Board): OrganizationPlanDocument[] {
  return [...board.groups.flatMap((group) => group.documents), ...board.unplaced];
}

/** Moves papers to a group, or — with no target — back to where they stay
 *  put. Papers keep the order they were picked up in and land at the end. */
export function moveDocuments(board: Board, ids: Iterable<string>, targetGroupID: string | null): Board {
  const moving = new Set(ids);
  const carried = allDocuments(board).filter((document) => moving.has(document.id));
  if (carried.length === 0) return board;
  if (targetGroupID && !board.groups.some((group) => group.id === targetGroupID)) return board;
  const groups = board.groups.map((group) => {
    const rest = group.documents.filter((document) => !moving.has(document.id));
    return group.id === targetGroupID
      ? { ...group, documents: [...rest, ...carried] }
      : rest.length === group.documents.length ? group : { ...group, documents: rest };
  });
  const rest = board.unplaced.filter((document) => !moving.has(document.id));
  return { groups, unplaced: targetGroupID ? rest : [...rest, ...carried] };
}

/** Drops a destination. Its papers are not lost: they go back to staying
 *  where they are. */
export function removeGroup(board: Board, groupID: string): Board {
  const removed = board.groups.find((group) => group.id === groupID);
  if (!removed) return board;
  return {
    groups: board.groups.filter((group) => group.id !== groupID),
    unplaced: [...board.unplaced, ...removed.documents],
  };
}

/** Adds an empty destination and says which group it is, so the caller can
 *  file papers into it in the same step. Naming a destination the board
 *  already has returns that one rather than a duplicate. */
export function addGroup(
  board: Board, name: string, parent: string, proposedName = "",
): { board: Board; groupID: string } {
  const wanted = groupPath({ name }, parent).toLocaleLowerCase();
  const present = board.groups.find((group) => groupPath(group, parent).toLocaleLowerCase() === wanted);
  if (present) return { board, groupID: present.id };
  const group: BoardGroup = { id: newGroupID(), name, proposedName, rationale: "", documents: [] };
  return { board: { ...board, groups: [...board.groups, group] }, groupID: group.id };
}

export function renameGroup(board: Board, groupID: string, name: string): Board {
  return {
    ...board,
    groups: board.groups.map((group) => group.id === groupID ? { ...group, name } : group),
  };
}

/** A name nothing on the board uses yet, for a destination the reader adds
 *  before deciding what to call it. */
export function unusedName(board: Board, base: string): string {
  const taken = new Set(board.groups.map((group) => normalizePath(group.name).toLocaleLowerCase()));
  let name = base;
  for (let suffix = 2; taken.has(name.toLocaleLowerCase()); suffix += 1) name = `${base} ${suffix}`;
  return name;
}

/** What stops a board from being applied, by group. Only groups that would
 *  file something are held to it: an empty destination files nothing. */
export function nameErrors(board: Board, scoped: boolean): Map<string, string> {
  const errors = new Map<string, string>();
  const seen = new Map<string, string>();
  for (const group of board.groups) {
    const name = normalizePath(group.name);
    if (!name) {
      if (group.documents.length > 0) errors.set(group.id, "Give this collection a name.");
      continue;
    }
    if (scoped && name.includes("/")) {
      errors.set(group.id, "A sub-collection name cannot contain “/”.");
      continue;
    }
    const key = name.toLocaleLowerCase();
    const first = seen.get(key);
    if (first) {
      errors.set(first, "Two destinations share this name.");
      errors.set(group.id, "Two destinations share this name.");
    } else {
      seen.set(key, group.id);
    }
  }
  return errors;
}

export function movesFor(board: Board, parent: string): OrganizationMove[] {
  return board.groups.flatMap((group) => {
    const collection = groupPath(group, parent);
    return group.documents.map((document) => ({ document_id: document.id, collection }));
  });
}

/** Replays a reviewed board onto a freshly made plan: the reader's names and
 *  their grouping, carrying over every paper the new plan still authorizes.
 *  A paper that left the scope in the meantime is dropped, and reported. */
export function replayBoard(next: OrganizationPlan, current: Board): { board: Board; dropped: OrganizationPlanDocument[] } {
  const allowed = new Set(next.scope_document_ids?.length
    ? next.scope_document_ids
    : [...next.groups.flatMap((group) => group.documents), ...(next.unplaced ?? [])].map((document) => document.id));
  const keep = (documents: OrganizationPlanDocument[]) => documents.filter((document) => allowed.has(document.id));
  return {
    board: {
      groups: current.groups.map((group) => ({ ...group, documents: keep(group.documents) })),
      unplaced: keep(current.unplaced),
    },
    dropped: allDocuments(current).filter((document) => !allowed.has(document.id)),
  };
}

export interface BoardTally {
  /** Papers headed into collections that already exist, and how many. */
  existingPapers: number;
  existingGroups: number;
  /** Papers headed into collections this plan would create, and how many. */
  newPapers: number;
  newGroups: number;
  staying: number;
}

export function tallyBoard(board: Board, isExisting: (group: BoardGroup) => boolean): BoardTally {
  const tally: BoardTally = { existingPapers: 0, existingGroups: 0, newPapers: 0, newGroups: 0, staying: board.unplaced.length };
  for (const group of board.groups) {
    if (group.documents.length === 0) continue;
    if (isExisting(group)) {
      tally.existingGroups += 1;
      tally.existingPapers += group.documents.length;
    } else {
      tally.newGroups += 1;
      tally.newPapers += group.documents.length;
    }
  }
  return tally;
}
