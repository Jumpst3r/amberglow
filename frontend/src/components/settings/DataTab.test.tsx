// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";

const authFetch = vi.fn();
vi.mock("../../lib/authFetch", () => ({ authFetch: (...a: unknown[]) => authFetch(...a) }));

import DataTab from "./DataTab";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  authFetch.mockReset();
});

async function mount(isAdmin: boolean, body: unknown) {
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
      <DataTab userEmail="a@example.com" isAdmin={isAdmin} />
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
