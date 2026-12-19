// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";

const mode = vi.hoisted(() => ({ value: null as string | null }));
vi.mock("../../hooks/useSignInProviders", () => ({
  useSignupMode: () => mode.value,
  useSignInMode: () => "oidc",
  useSignInProviders: () => ["github"],
}));
vi.mock("../../ext", () => ({ hosted: { signUpLabel: "Try for free" } }));
vi.mock("../../lib/loginTransition", () => ({ navigateToLogin: vi.fn(), preloadLogin: vi.fn() }));

import { PublicFollowUpBar, PublicShareBar, SharedPapers } from "./PublicShareChrome";
import type { CitationItem, Source } from "../../types/conversation";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function button(): HTMLAnchorElement | null {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<MemoryRouter><PublicShareBar signedIn={false} /></MemoryRouter>));
  return host.querySelector<HTMLAnchorElement>(".share-btn--primary");
}

describe("PublicShareBar", () => {
  it("offers the deployment's sign-up where anyone can join, and says so to the sign-in page", () => {
    mode.value = "open";
    const b = button();
    expect(b?.textContent).toBe("Try for free");
    expect(b?.getAttribute("href")).toBe("/api/auth/login?intent=signup");
  });

  it("only offers to sign in where new accounts need an invite", () => {
    mode.value = "invite";
    const b = button();
    expect(b?.textContent).toBe("Sign in");
    expect(b?.getAttribute("href")).toBe("/api/auth/login");
  });
});

function source(docId: string, title: string, page = 1): Source {
  return { doc_id: docId, file_name: "", page, text: "", score: 1, description: title, authors: "Someone et al." };
}

function renderPapers(citedItems: CitationItem[], sources: Source[], onOpen = vi.fn()) {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<SharedPapers citedItems={citedItems} sources={sources} onOpen={onOpen} />));
  return host;
}

describe("SharedPapers", () => {
  it("names each cited paper once and opens it at its first cited passage", () => {
    const onOpen = vi.fn();
    const sources = [source("a", "Paper A", 3), source("b", "Paper B", 5), source("a", "Paper A", 7)];
    const el = renderPapers([
      { sourceIndex: 1, verbatimQuote: "first quote", displayNum: 1 },
      { sourceIndex: 3, verbatimQuote: "later quote", displayNum: 2 },
      { sourceIndex: 2, verbatimQuote: "quote b", displayNum: 3 },
    ], sources, onOpen);
    expect(el.querySelector(".shared-papers__label")?.textContent).toBe("From 2 papers");
    const titles = [...el.querySelectorAll(".shared-papers__title")].map((t) => t.textContent);
    expect(titles).toEqual(["Paper A", "Paper B"]);
    act(() => (el.querySelector(".shared-papers__item") as HTMLButtonElement).click());
    expect(onOpen).toHaveBeenCalledWith("a", 3, "first quote");
  });

  it("names four papers and counts the rest", () => {
    const sources = ["a", "b", "c", "d", "e", "f"].map((id) => source(id, `Paper ${id}`));
    const el = renderPapers(sources.map((_, i) => ({ sourceIndex: i + 1, verbatimQuote: "q", displayNum: i + 1 })), sources);
    expect(el.querySelectorAll(".shared-papers__item")).toHaveLength(4);
    expect(el.querySelector(".shared-papers__more")?.textContent).toContain("2 more");
  });

  it("shows nothing for an answer that cites no paper with a known id", () => {
    const el = renderPapers([{ sourceIndex: 1, verbatimQuote: "q", displayNum: 1 }], [source("", "Withheld")]);
    expect(el.querySelector(".shared-papers")).toBeNull();
  });
});

describe("PublicFollowUpBar", () => {
  it("opens the sign-in card when a signed-out reader sends a follow-up", () => {
    mode.value = "open";
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
    act(() => root!.render(<MemoryRouter><PublicFollowUpBar /></MemoryRouter>));
    const input = host.querySelector("input")!;
    const setValue = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    act(() => {
      setValue.call(input, "Does it scale?");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => host!.querySelector("form")!.requestSubmit());
    const dialog = document.querySelector('[role="alertdialog"]');
    expect(dialog?.querySelector(".auth-card__title")?.textContent).toBe("Sign in to ask a follow-up");
    expect(dialog?.textContent).toContain("Continue with GitHub");
    const notNow = [...dialog!.querySelectorAll("button")].find((b) => b.textContent === "Not now")!;
    act(() => notNow.click());
    expect(document.querySelector('[role="alertdialog"]')).toBeNull();
  });
});
