/**
 * Where the deployment's legal documents live, for the places the app links to
 * them: the sign-in footer, the share dialog, the add-ins. A deployment sets
 * them in src/hosted/legal.ts (see ext.tsx); without one there are no links.
 *
 * Kept apart from ext.tsx so the add-ins, which are bundles of their own, can
 * read two URLs without loading the deployment's whole app.
 */
export interface LegalLinks {
  /** The Terms of Use. */
  terms?: string;
  /** The Privacy Policy. */
  privacy?: string;
}

const found = import.meta.glob<{ default: LegalLinks }>("./hosted/legal.ts", { eager: true });

export const legalLinks: LegalLinks = Object.values(found)[0]?.default ?? {};
