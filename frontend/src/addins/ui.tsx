import type { ReactNode } from "react";
import type { DocHost } from "./host";

/** A link that opens in the browser, never inside the pane. */
export function PaneLink({ host, href, children }: { host: DocHost; href: string; children: ReactNode }) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noreferrer"
      className="link"
      onClick={(e) => {
        if (!host.openUrl) return;
        e.preventDefault();
        host.openUrl(href);
      }}
    >
      {children}
    </a>
  );
}
