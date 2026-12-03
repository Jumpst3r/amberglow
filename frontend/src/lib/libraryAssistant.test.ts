import { describe, it, expect, vi, beforeEach } from "vitest";

const { authFetch } = vi.hoisted(() => ({ authFetch: vi.fn() }));
vi.mock("./authFetch", () => ({ authFetch }));

import { AssistantError, applyOrganizationPlan, createOrganizationPlan } from "./libraryAssistant";

function jsonResponse(body: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
  } as Response;
}

function sentBody(): Record<string, unknown> {
  return JSON.parse((authFetch.mock.calls[0][1] as { body: string }).body);
}

beforeEach(() => authFetch.mockReset());

describe("createOrganizationPlan", () => {
  it("sends only the scope it was given", async () => {
    authFetch.mockResolvedValue(jsonResponse({ id: "plan-1", groups: [] }));
    await createOrganizationPlan({ collection: "Thesis" });
    expect(sentBody()).toEqual({ collection: "Thesis" });
  });

  it("carries a selection and a trimmed hint", async () => {
    authFetch.mockResolvedValue(jsonResponse({ id: "plan-1", groups: [] }));
    await createOrganizationPlan({ documentIDs: ["a", "b"], hint: "  by method  " });
    expect(sentBody()).toEqual({ document_ids: ["a", "b"], hint: "by method" });
  });

  it("asks for existing collections only when told to, and never sends false", async () => {
    authFetch.mockResolvedValue(jsonResponse({ id: "plan-1", groups: [] }));
    await createOrganizationPlan({ existingOnly: true });
    expect(sentBody()).toEqual({ existing_only: true });
    authFetch.mockClear();
    await createOrganizationPlan({ existingOnly: false });
    expect(sentBody()).toEqual({});
  });

  it("always answers with the lists a review reads, even from an empty plan", async () => {
    authFetch.mockResolvedValue(jsonResponse({ id: "", summary: "Nothing to organize." }));
    const plan = await createOrganizationPlan();
    expect(plan.groups).toEqual([]);
    expect(plan.unplaced).toEqual([]);
  });

  it("leaves an empty hint out rather than sending an empty string", async () => {
    authFetch.mockResolvedValue(jsonResponse({ id: "plan-1", groups: [] }));
    await createOrganizationPlan({ hint: "   " });
    expect(sentBody()).toEqual({});
  });
});

describe("applyOrganizationPlan", () => {
  it("marks an expired plan as recoverable, so the board can be replayed", async () => {
    authFetch.mockResolvedValue(jsonResponse(
      { error: "this plan has expired. Create a new plan.", code: "plan_expired" }, 410,
    ));
    const error = await applyOrganizationPlan("plan-1", []).catch((e: unknown) => e);
    expect(error).toBeInstanceOf(AssistantError);
    expect((error as AssistantError).isStalePlan).toBe(true);
    expect((error as AssistantError).status).toBe(410);
  });

  it("treats a document that changed elsewhere the same way", async () => {
    authFetch.mockResolvedValue(jsonResponse({ error: "a paper changed", code: "plan_conflict" }, 409));
    const error = await applyOrganizationPlan("plan-1", []).catch((e: unknown) => e);
    expect((error as AssistantError).isStalePlan).toBe(true);
  });

  it("does not offer to re-plan around an error a new plan would not clear", async () => {
    authFetch.mockResolvedValue(jsonResponse({ error: "one or more papers are unavailable" }, 403));
    const error = await applyOrganizationPlan("plan-1", []).catch((e: unknown) => e);
    expect((error as AssistantError).isStalePlan).toBe(false);
    expect((error as AssistantError).message).toBe("one or more papers are unavailable");
  });

  it("always answers with move lists, so an undo never has to guess", async () => {
    authFetch.mockResolvedValue(jsonResponse({ moved: 0, collections_created_or_used: 0 }));
    const result = await applyOrganizationPlan("plan-1", []);
    expect(result.moves).toEqual([]);
    expect(result.failed).toEqual([]);
  });
});
