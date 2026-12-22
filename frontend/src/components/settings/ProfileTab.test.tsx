// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import type { UserProfile } from "../../hooks/useUserProfile";

vi.mock("../../lib/authFetch", () => ({ authFetch: async () => new Response("[]", { status: 200 }) }));

import ProfileTab from "./ProfileTab";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

const saved: UserProfile = {
  display_name: "Ada Lovelace", institution: "", academic_field_id: null, field_subcategory_id: null,
  followed_venue_ids: [], onboarding_completed: true,
  disable_opencitations: false, disable_dblp: false, disable_crossref: false, disable_openalex: false,
};

async function mount(profile: UserProfile) {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(
    <ProfileTab profile={profile} fallbackDisplayName="Ada" onProfileSave={async () => {}} onDirtyChange={() => {}} />,
  ));
  return host;
}

const save = (el: HTMLElement) => el.querySelector<HTMLButtonElement>('button[type="submit"]')!;

async function type(el: HTMLElement, selector: string, text: string) {
  const input = el.querySelector<HTMLInputElement>(selector)!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, text);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

describe("ProfileTab save", () => {
  it("waits for a change, and goes quiet again when it is undone", async () => {
    const el = await mount(saved);
    expect(save(el).disabled).toBe(true);
    await type(el, "#profile-institution", "University of Example");
    expect(save(el).disabled).toBe(false);
    await type(el, "#profile-institution", " ");
    expect(save(el).disabled).toBe(true);
  });

  it("can save the name filled in from the sign-in as it stands", async () => {
    const el = await mount({ ...saved, display_name: "", onboarding_completed: false });
    expect(save(el).disabled).toBe(false);
  });
});
