// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter, Route, Routes } from "react-router-dom";

const fetchSharePreview = vi.fn();
const acceptShareLink = vi.fn();
vi.mock("../lib/sharing", () => ({
  fetchSharePreview: (...args: unknown[]) => fetchSharePreview(...args),
  acceptShareLink: (...args: unknown[]) => acceptShareLink(...args),
}));

import ShareAcceptPage from "./ShareAcceptPage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function open(onJoined = vi.fn()) {
  await act(async () => {
    root!.render(
      <MemoryRouter initialEntries={["/share/tok123"]}>
        <Routes>
          <Route path="/share/:token" element={<ShareAcceptPage onJoined={onJoined} />} />
        </Routes>
      </MemoryRouter>,
    );
  });
  return onJoined;
}

const button = (label: string) =>
  [...host!.querySelectorAll("button")].find((b) => b.textContent === label) as HTMLButtonElement | undefined;

beforeEach(() => {
  fetchSharePreview.mockReset();
  acceptShareLink.mockReset();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe("ShareAcceptPage", () => {
  it("shows what the link offers and joins only when asked", async () => {
    fetchSharePreview.mockResolvedValue({ collection_name: "Reading group", owner_name: "Ann", document_count: 3, permission: "read", note: "Welcome" });
    acceptShareLink.mockResolvedValue({ id: "c1", name: "Reading group", owner_name: "Ann", permission: "read" });
    const onJoined = await open();

    expect(fetchSharePreview).toHaveBeenCalledWith("tok123");
    expect(acceptShareLink).not.toHaveBeenCalled();
    expect(host!.textContent).toContain('Join "Reading group"?');
    expect(host!.textContent).toContain("Ann shared this collection of 3 papers with read access");
    expect(host!.textContent).toContain("Welcome");

    await act(async () => {
      button("Join collection")!.click();
    });
    expect(acceptShareLink).toHaveBeenCalledWith("tok123");
    expect(onJoined).toHaveBeenCalled();
    expect(host!.textContent).toContain('You joined "Reading group"');
  });

  it("says when the link is no longer valid, without trying to join", async () => {
    fetchSharePreview.mockResolvedValue(null);
    await open();
    expect(acceptShareLink).not.toHaveBeenCalled();
    expect(host!.textContent).toContain("invalid, has expired or has been revoked");
    expect(button("Join collection")).toBeUndefined();
  });
});
