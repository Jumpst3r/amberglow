import { useUserEvents } from "../lib/userEvents";

/**
 * Waits for an answer whose page the reader left mid-stream: the server keeps
 * writing it and saves it to the conversation list. The live stream says when
 * a conversation is saved ("conversations"), and the list is re-read then.
 * A (re)connect snapshot also re-reads it, since an answer may have landed
 * while the stream was down, paused or reconnecting. Nothing polls.
 *
 * Rendered only while such an answer is outstanding, so nothing runs (and no
 * stream is opened on its account) the rest of the time.
 */
export default function DetachedAnswerWatcher({ onChange }: { onChange: () => void }) {
  useUserEvents({ conversations: onChange, snapshot: onChange });
  return null;
}
