import { beforeEach, describe, expect, it, vi } from "vitest";

const authFetch = vi.fn();
vi.mock("./authFetch", () => ({ authFetch: (...a: unknown[]) => authFetch(...a) }));
vi.mock("./docMetadataCache", () => ({ fetchDocMetadata: () => Promise.resolve(null) }));

import { docPaneUrls, getPrefetchable, prefetchDocPane } from "./prefetch";

describe("pane prefetch", () => {
  beforeEach(() => {
    authFetch.mockReset();
    authFetch.mockImplementation((url: string) => Promise.resolve(new Response(url)));
  });

  it("hands a prefetched response to the first reader only", async () => {
    prefetchDocPane("d1");
    const urls = docPaneUrls("d1");
    expect(authFetch).toHaveBeenCalledTimes(urls.length);

    const first = await getPrefetchable(urls[0]);
    expect(await first.text()).toBe(urls[0]);
    expect(authFetch).toHaveBeenCalledTimes(urls.length);

    // Taken: the next read goes to the network again.
    await getPrefetchable(urls[0]);
    expect(authFetch).toHaveBeenCalledTimes(urls.length + 1);
  });

  it("does not refetch while a prefetch is fresh", () => {
    prefetchDocPane("d2");
    prefetchDocPane("d2");
    expect(authFetch).toHaveBeenCalledTimes(docPaneUrls("d2").length);
  });

  it("falls back to a fresh fetch when the prefetch failed", async () => {
    authFetch.mockImplementationOnce(() => Promise.reject(new Error("offline")));
    prefetchDocPane("d3");
    const url = docPaneUrls("d3")[0];
    const res = await getPrefetchable(url);
    expect(await res.text()).toBe(url);
  });
});
