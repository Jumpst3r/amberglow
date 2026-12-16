import type { ReactNode } from "react";
import { AICreditsContext, useAICreditsSource } from "./useAICredits";

/** Reads the reader's AI credits once for everything below it (see
 *  useAICredits). */
export function AICreditsProvider({ children }: { children: ReactNode }) {
  const value = useAICreditsSource();
  return <AICreditsContext.Provider value={value}>{children}</AICreditsContext.Provider>;
}
