import { createContext, useContext, type ReactNode } from "react";
import { useNotifications, type NotificationsState } from "./useNotifications";

/* One poller for the whole app.
 *
 * Both the sidebar's inbox and the phone tab bar show the unread badge, and
 * the badge has to agree in both places — so the polling lives here once
 * rather than in each consumer. */

const NotificationsContext = createContext<NotificationsState | null>(null);

export function NotificationsProvider({ children }: { children: ReactNode }) {
  const value = useNotifications();
  return <NotificationsContext.Provider value={value}>{children}</NotificationsContext.Provider>;
}

/** Empty state for the surfaces that render before the provider is up (a
 *  pending account, say) — a badge that never lights rather than a crash. */
const IDLE: NotificationsState = {
  items: [],
  unread: 0,
  loading: false,
  error: false,
  refresh: () => {},
  markAllSeen: () => {},
  clearAll: () => {},
};

// eslint-disable-next-line react-refresh/only-export-components
export function useNotificationsState(): NotificationsState {
  return useContext(NotificationsContext) ?? IDLE;
}
