// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";

const mode = vi.hoisted(() => ({ value: null as string | null }));
vi.mock("../../hooks/useSignInProviders", () => ({ useSignupMode: () => mode.value }));
vi.mock("../../ext", () => ({ hosted: { signUpLabel: "Try for free" } }));
vi.mock("../../lib/loginTransition", () => ({ navigateToLogin: vi.fn(), preloadLogin: vi.fn() }));

import { PublicShareBar } from "./PublicShareChrome";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function buttonText(): string {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<MemoryRouter><PublicShareBar signedIn={false} /></MemoryRouter>));
  return host.querySelector(".share-btn--primary")?.textContent ?? "";
}

describe("PublicShareBar", () => {
  it("offers the deployment's sign-up where anyone can join", () => {
    mode.value = "open";
    expect(buttonText()).toBe("Try for free");
  });

  it("only offers to sign in where new accounts need an invite", () => {
    mode.value = "invite";
    expect(buttonText()).toBe("Sign in");
  });
});
