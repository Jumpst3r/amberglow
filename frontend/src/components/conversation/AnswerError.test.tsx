// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import AnswerError from "./AnswerError";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
function render(node: ReactNode) {
  const host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root!.render(node));
  return host;
}
afterEach(() => { act(() => root?.unmount()); root = null; document.body.innerHTML = ""; });

describe("AnswerError", () => {
  it("says what went wrong on the page and offers another try", () => {
    const onRetry = vi.fn();
    const host = render(<AnswerError code="connection_lost" message="The connection dropped." onRetry={onRetry} />);
    expect(host.querySelector('[role="alert"]')!.textContent).toContain("Connection lost");
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    act(() => host.querySelector("button")!.click());
    expect(onRetry).toHaveBeenCalledOnce();
  });

  it("offers no retry, nor a note about one, when another try can't help", () => {
    const host = render(<AnswerError code="ai_credits_exhausted" message="Used up." retryNote="Asks everything." />);
    expect(host.querySelector("button")).toBeNull();
    expect(host.textContent).not.toContain("Asks everything.");
  });
});
