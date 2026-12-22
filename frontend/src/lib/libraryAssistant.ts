import { authFetch } from "./authFetch";
import { emitAICreditsRefused, isCreditsRefusal } from "./aiCredits";
import type {
  OrganizationApplyResult, OrganizationMove, OrganizationPlan, OrganizationScope,
} from "../types/libraryAssistant";

/** The plan behind a review board is gone: it timed out, the API restarted,
 *  or a paper moved in another tab. The board itself is still good, so the
 *  organizer re-plans the same scope and replays it rather than throwing the
 *  reader's work away. */
const RECOVERABLE_PLAN_CODES = ["plan_expired", "plan_conflict"] as const;

export class AssistantError extends Error {
  readonly code: string;
  readonly status: number;

  constructor(message: string, code: string, status: number) {
    super(message);
    this.name = "AssistantError";
    this.code = code;
    this.status = status;
  }

  /** Whether making a fresh plan for the same scope would clear this. */
  get isStalePlan(): boolean {
    return (RECOVERABLE_PLAN_CODES as readonly string[]).includes(this.code);
  }
}

/** The server words its errors as fragments; the organizer shows them whole. */
function asSentence(text: string): string {
  const said = text.charAt(0).toUpperCase() + text.slice(1);
  return /[.!?]$/.test(said) ? said : `${said}.`;
}

async function responseError(res: Response): Promise<AssistantError> {
  const data = await res.json().catch(() => null) as { error?: string; code?: string } | null;
  // Out of AI credits: the sentence says why and until when, and the rest
  // of the app closes its composers too.
  if (isCreditsRefusal(data)) emitAICreditsRefused();
  return new AssistantError(
    asSentence(data?.error || "The assistant couldn't complete that request."),
    data?.code || "",
    res.status,
  );
}

export async function createOrganizationPlan(scope: OrganizationScope = {}, signal?: AbortSignal): Promise<OrganizationPlan> {
  const body: Record<string, unknown> = {};
  if (scope.collection) body.collection = scope.collection;
  if (scope.documentIDs?.length) body.document_ids = scope.documentIDs;
  if (scope.hint?.trim()) body.hint = scope.hint.trim();
  if (scope.existingOnly) body.existing_only = true;
  const res = await authFetch("/api/user/assistant/organize/plan", {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
    signal,
  });
  if (!res.ok) throw await responseError(res);
  const plan = await res.json() as OrganizationPlan;
  return { ...plan, groups: plan.groups ?? [], unplaced: plan.unplaced ?? [], planned_document_ids: plan.planned_document_ids ?? [] };
}

export async function applyOrganizationPlan(planID: string, moves: OrganizationMove[]): Promise<OrganizationApplyResult> {
  const res = await authFetch("/api/user/assistant/organize/apply", {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ plan_id: planID, moves }),
  });
  if (!res.ok) throw await responseError(res);
  const result = await res.json() as OrganizationApplyResult;
  return { ...result, moves: result.moves ?? [], failed: result.failed ?? [], created: result.created ?? [] };
}
