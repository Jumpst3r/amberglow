// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, useEffect } from "react";
import { createRoot, type Root } from "react-dom/client";

vi.mock("../lib/authFetch", () => ({ authFetch: vi.fn() }));

import { useThemePref, type ThemePref } from "./useThemePref";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;
let osDark = false;
const seen: { value: [ThemePref, (next: ThemePref) => void] | null } = { value: null };

function Probe() {
  const state = useThemePref();
  useEffect(() => { seen.value = state; });
  return null;
}

function mount() {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<Probe />));
}

beforeEach(() => {
  localStorage.clear();
  document.cookie = "signed_in=; expires=Thu, 01 Jan 1970 00:00:00 GMT; path=/";
  document.documentElement.className = "";
  osDark = false;
  window.matchMedia = ((query: string) => ({
    matches: query.includes("dark") ? osDark : false,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  seen.value = null;
});

const dark = () => document.documentElement.classList.contains("theme-dark");

describe("useThemePref", () => {
  it("lets a signed-out visitor follow the OS and stores nothing", () => {
    mount();
    expect(seen.value![0]).toBe("system");
    expect(dark()).toBe(false);
    expect(localStorage.getItem("theme")).toBeNull();
  });

  it("follows a dark OS for a visitor too", () => {
    osDark = true;
    mount();
    expect(dark()).toBe(true);
    expect(localStorage.getItem("theme")).toBeNull();
  });

  it("starts a signed-in reader with no choice in dark, without storing it", () => {
    document.cookie = "signed_in=1; path=/";
    mount();
    expect(seen.value![0]).toBe("dark");
    expect(dark()).toBe(true);
    expect(localStorage.getItem("theme")).toBeNull();
  });

  it("keeps a stored choice and saves a new one", () => {
    localStorage.setItem("theme", "light");
    document.cookie = "signed_in=1; path=/";
    mount();
    expect(seen.value![0]).toBe("light");
    expect(dark()).toBe(false);
    act(() => seen.value![1]("dark"));
    expect(seen.value![0]).toBe("dark");
    expect(dark()).toBe(true);
    expect(localStorage.getItem("theme")).toBe("dark");
  });
});
