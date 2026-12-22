// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";

const authFetch = vi.fn();
vi.mock("../../lib/authFetch", () => ({ authFetch: (...a: unknown[]) => authFetch(...a) }));

const signOut = vi.fn();
vi.mock("../../lib/signOut", () => ({ signOut: () => signOut() }));

import DataTab from "./DataTab";
import type { SettingsUser } from "./SettingsPage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  authFetch.mockReset();
  signOut.mockReset();
});

const reader: SettingsUser = { name: "Ada Lovelace", email: "a@example.com", avatar_url: "", role: "user" };

async function mount(isAdmin: boolean, body: unknown, user: Partial<SettingsUser> = {}) {
  authFetch.mockImplementation(async (url: string) => {
    if (url.includes("trace-content")) return new Response(JSON.stringify(body), { status: 200 });
    if (url.includes("share-links")) return new Response(JSON.stringify({ links: [] }), { status: 200 });
    return new Response("{}", { status: 200 });
  });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(
    <MemoryRouter>
      <DataTab user={{ ...reader, role: isAdmin ? "admin" : "user", ...user }} />
    </MemoryRouter>,
  ));
  return host;
}

const hasDebugLogging = (el: HTMLElement) => el.textContent!.includes("Debug logging");

describe("DataTab debug logging", () => {
  it("shows the switch to an admin when the server traces", async () => {
    expect(hasDebugLogging(await mount(true, { consent: false, tracing: true }))).toBe(true);
  });

  it("leaves it out when the server does not trace", async () => {
    expect(hasDebugLogging(await mount(true, { consent: true, tracing: false }))).toBe(false);
  });

  it("leaves it out for a server that does not say", async () => {
    expect(hasDebugLogging(await mount(true, { consent: true }))).toBe(false);
  });

  it("never asks for non-admins", async () => {
    expect(hasDebugLogging(await mount(false, { consent: true, tracing: true }))).toBe(false);
    expect(authFetch.mock.calls.some(([url]) => String(url).includes("trace-content"))).toBe(false);
  });
});

describe("DataTab delete account", () => {
  const google = { email: "u_mfrggzdfmztwq2lk", account_email: "ada@example.com" };
  const button = (el: HTMLElement, text: string) =>
    [...el.querySelectorAll("button")].find((b) => b.textContent === text)!;

  async function open(user: Partial<SettingsUser>) {
    const el = await mount(false, {}, user);
    await act(async () => button(el, "Delete account…").click());
    return el;
  }

  async function type(el: HTMLElement, text: string) {
    const input = el.querySelector<HTMLInputElement>("#settings-delete-input")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, text);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
  }

  it("asks for the email, never the account key", async () => {
    const el = await open(google);
    expect(el.textContent).toContain("Type ada@example.com to confirm");
    expect(el.textContent).not.toContain(google.email);
  });

  it("asks for the name when there is no email to show", async () => {
    const el = await open({ ...google, account_email: "" });
    expect(el.textContent).toContain("Type Ada Lovelace to confirm");
  });

  it("takes the email in any case and sends what was typed", async () => {
    const el = await open(google);
    expect(button(el, "Permanently delete").disabled).toBe(true);
    await type(el, " Ada@Example.com ");
    await act(async () => button(el, "Permanently delete").click());
    const [url, init] = authFetch.mock.calls.find(([, i]) => i?.method === "DELETE")!;
    expect(url).toBe("/api/user/account");
    expect(JSON.parse(init.body)).toEqual({ confirm: "Ada@Example.com" });
    expect(signOut).toHaveBeenCalledOnce();
  });

  it("takes the login of an account that is keyed by one", async () => {
    const el = await open({ email: "ada", account_email: "ada@example.com" });
    await type(el, "ada");
    expect(button(el, "Permanently delete").disabled).toBe(false);
  });

  it("holds back anything else, and says what to type", async () => {
    const el = await open(google);
    await type(el, "grace@example.com");
    expect(button(el, "Permanently delete").disabled).toBe(true);
    expect(el.textContent).toContain("That doesn’t match. Type ada@example.com.");
  });

  it("stays signed in and shows the reason when the server refuses", async () => {
    const el = await open(google);
    authFetch.mockImplementation(async () => new Response(JSON.stringify({ error: "Nothing was deleted." }), { status: 400 }));
    await type(el, "ada@example.com");
    await act(async () => button(el, "Permanently delete").click());
    expect(el.textContent).toContain("Nothing was deleted.");
    expect(signOut).not.toHaveBeenCalled();
  });
});
