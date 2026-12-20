// A ribbon command runs in a page of its own, with no pane: what it did is
// posted here, and a pane open on the same document says so and reads the
// document again. Where Word runs the two apart (no shared channel), the
// document itself is the only news.

const CHANNEL = "amberglow-word-commands";

export interface CommandNews {
  text: string;
}

function open(): BroadcastChannel | null {
  try {
    return typeof BroadcastChannel === "function" ? new BroadcastChannel(CHANNEL) : null;
  } catch {
    return null;
  }
}

export function announce(news: CommandNews) {
  const ch = open();
  if (!ch) return;
  ch.postMessage(news);
  ch.close();
}

/** Calls back with each command's news; returns the unsubscribe. */
export function onCommandNews(cb: (news: CommandNews) => void): () => void {
  const ch = open();
  if (!ch) return () => {};
  ch.onmessage = (e: MessageEvent) => {
    const text = (e.data as Partial<CommandNews> | null)?.text;
    if (typeof text === "string" && text) cb({ text });
  };
  return () => ch.close();
}
