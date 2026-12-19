// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";

vi.mock("../../lib/authFetch", () => ({
  authFetch: async () =>
    new Response(
      JSON.stringify({
        identities: [],
        available_providers: [],
        account_email: { email: "", email_verified: false, email_source: "", notify_opt_in: false },
        verified_emails: [],
      }),
      { status: 200 },
    ),
}));
vi.mock("./DigestSettings", () => ({ default: () => null }));

import SignInMethods from "./SignInMethods";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = host = null;
});

describe("SignInMethods link_error", () => {
  it.each(["__proto__", "constructor", "toString", "made_up"])("shows the generic message for %s", async (code) => {
    await act(async () => {
      root!.render(
        <MemoryRouter initialEntries={[`/settings/account?link_error=${code}`]}>
          <SignInMethods />
        </MemoryRouter>,
      );
    });
    expect(host!.textContent).toContain("The sign-in provider did not complete the connection.");
  });

  it("shows the message for a known code", async () => {
    await act(async () => {
      root!.render(
        <MemoryRouter initialEntries={["/settings/account?link_error=cancelled"]}>
          <SignInMethods />
        </MemoryRouter>,
      );
    });
    expect(host!.textContent).toContain("Connecting was cancelled.");
  });
});
