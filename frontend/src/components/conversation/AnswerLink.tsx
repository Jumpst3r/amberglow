/* eslint-disable react-refresh/only-export-components */
import type { ComponentPropsWithoutRef } from "react";

function isExternalHref(href: string | undefined): boolean {
  if (!href) return false;
  try {
    const url = new URL(href, window.location.href);
    return (url.protocol === "http:" || url.protocol === "https:") && url.origin !== window.location.origin;
  } catch {
    return false;
  }
}

/** Links in model-written text: never followed by crawlers or given this
 *  tab's opener, and another site opens in a new tab rather than replacing
 *  the page. */
export default function AnswerLink({
  // eslint-disable-next-line @typescript-eslint/no-unused-vars
  node,
  href,
  children,
  ...props
}: ComponentPropsWithoutRef<"a"> & { node?: unknown }) {
  const external = isExternalHref(href);
  return (
    <a {...props} href={href} rel="noopener noreferrer nofollow" target={external ? "_blank" : undefined}>
      {children}
    </a>
  );
}

/** Elements model-written markdown may not produce: an image's URL would be
 *  fetched with the reader's cookies the moment it renders. */
export const MODEL_MARKDOWN_DISALLOWED = ["img"];
