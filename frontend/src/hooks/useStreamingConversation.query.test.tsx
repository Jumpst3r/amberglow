// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, useEffect } from "react";
import { createRoot, type Root } from "react-dom/client";

// Each question's answer lands as soon as it is asked.
vi.mock("../lib/authFetch", () => ({
  authFetch: async (_url: string, init: { body: string }) => {
    const { query } = JSON.parse(init.body);
    return new Response(`event: done\ndata: ${JSON.stringify({ id: `id-${query}`, query })}\n\n`);
  },
}));

import { useStreamingConversation } from "./useStreamingConversation";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let seen: [string | null, string | undefined][] = [];

function Probe({ query }: { query: string | null }) {
  const { finalData } = useStreamingConversation(query);
  // As the page does: whatever an effect sees is acted on.
  useEffect(() => { seen.push([query, finalData?.id]); }, [query, finalData]);
  return null;
}

async function show(query: string | null) {
  await act(async () => root!.render(<Probe query={query} />));
  // Outside act, so the stream's own updates are flushed as they come.
  await act(() => new Promise<void>((r) => setTimeout(r, 30)));
}

beforeEach(() => {
  seen = [];
  root = createRoot(document.createElement("div"));
});
afterEach(() => act(() => root?.unmount()));

describe("useStreamingConversation, one question after another", () => {
  it("never pairs a new question with the answer before it", async () => {
    await show("first");
    expect(seen.at(-1)).toEqual(["first", "id-first"]);
    // Taken away (the saved answer took over): the page may still show it.
    await show(null);
    expect(seen.at(-1)).toEqual([null, "id-first"]);
    await show("second");
    expect(seen.filter(([q]) => q === "second")).toEqual([["second", undefined], ["second", "id-second"]]);
  });

  it("starts over when the same question is asked again later", async () => {
    await show("first");
    await show(null);
    seen = [];
    await show("first");
    expect(seen).toEqual([["first", undefined], ["first", "id-first"]]);
  });
});
