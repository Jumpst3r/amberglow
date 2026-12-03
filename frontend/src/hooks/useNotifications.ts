import { useCallback, useEffect, useRef, useState } from "react";
import {
  clearNotifications,
  fetchNotifications,
  markNotificationsSeen,
  type Notification,
} from "../lib/notifications";
import { useDocumentVisible } from "./usePolling";
import { useTrailingThrottle, useUserEvents } from "../lib/userEvents";
import { afterBoot } from "../lib/afterBoot";

/** A snapshot right after a load (the stream's first one, on page load) adds
 *  nothing; one later on follows a gap in which entries may have arrived. */
const SNAPSHOT_RELOAD_AFTER_MS = 10_000;
/** A bulk import into a shared collection sends one event per paper to every
 *  member; this folds them into at most one inbox read per interval. */
const EVENT_RELOAD_INTERVAL_MS = 15_000;

export interface NotificationsState {
  items: Notification[];
  unread: number;
  loading: boolean;
  error: boolean;
  refresh: () => void;
  /** Clears the badge by moving the server-side read-marker forward. The
   *  entries themselves keep their unread styling until the next fetch. */
  markAllSeen: () => void;
  /** Empties the inbox. Optimistic: the list clears at once and is fetched
   *  back if the server refuses. */
  clearAll: () => void;
}

/**
 * Feeds the notification inbox: the entries themselves plus the unread count
 * behind the badge. The event stream says when the inbox gains an entry, and
 * its reconnect snapshot covers any gap; nothing polls. It also refreshes once
 * when the tab comes back to the front, so a tab left open overnight is not
 * stale.
 */
export function useNotifications(): NotificationsState {
  const [items, setItems] = useState<Notification[]>([]);
  const [unread, setUnread] = useState(0);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(false);
  const visible = useDocumentVisible();
  const lastLoadRef = useRef(0);

  const load = useCallback(
    (silent: boolean) => {
      if (!silent) setLoading(true);
      lastLoadRef.current = Date.now();
      fetchNotifications()
        .then((data) => {
          setItems(data.notifications);
          setUnread(data.unread_count);
          setError(false);
        })
        .catch(() => setError(true))
        .finally(() => setLoading(false));
    },
    [],
  );

  // Initial load, and a fresh one whenever the tab comes back to the front.
  // Only the first one shows a spinner; a refresh behind an open panel should
  // not blank out the list the user is reading.
  const loadedOnce = useRef(false);
  useEffect(() => {
    if (!visible) return;
    if (!loadedOnce.current) {
      // The first read is a badge nobody waits on: after the library, not
      // alongside it. Marked as loaded now so the event stream's first
      // snapshot does not fetch it early instead.
      loadedOnce.current = true;
      lastLoadRef.current = Date.now();
      return afterBoot(() => load(false));
    }
    load(true);
  }, [visible, load]);

  const reloadSoon = useTrailingThrottle(() => load(true), EVENT_RELOAD_INTERVAL_MS);
  useUserEvents({
    notifications: reloadSoon,
    snapshot: (s) => {
      // A resync means events were lost, however recent the last load.
      if (s.resync || Date.now() - lastLoadRef.current > SNAPSHOT_RELOAD_AFTER_MS) load(true);
    },
  });

  const markAllSeen = useCallback(() => {
    if (unread === 0) return;
    // The newest entry the user can actually see is the read-marker, so
    // anything logged between this render and the request stays unread.
    const newest = items[0]?.created_at;
    setUnread(0);
    markNotificationsSeen(newest).then((ok) => {
      // A failed write would otherwise leave a badge-free inbox that is still
      // unread on the server, so pull the real state back.
      if (!ok) load(true);
    });
  }, [items, unread, load]);

  const clearAll = useCallback(() => {
    if (items.length === 0) return;
    // Up to the newest entry on screen, so nothing that arrives mid-request
    // is cleared unseen.
    const newest = items[0]?.created_at;
    setItems([]);
    setUnread(0);
    clearNotifications(newest)
      .then((ok) => { if (!ok) load(true); })
      .catch(() => load(true));
  }, [items, load]);

  return { items, unread, loading, error, refresh: () => load(true), markAllSeen, clearAll };
}
