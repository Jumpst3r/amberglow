/**
 * Papers research found outside the library (backend
 * conversation/external.go). Such a source's `doc_id` is "external:<doi>"
 * and its text is the paper's abstract: there is no PDF, notes or summary to
 * open, so opening one goes to the paper's own page instead.
 */

const EXTERNAL_PREFIX = "external:";

export function isExternalDocId(docId: string | undefined | null): boolean {
  return !!docId && docId.startsWith(EXTERNAL_PREFIX);
}

/** The DOI an external source's id carries ("" for a library paper). */
export function externalDoi(docId: string): string {
  return isExternalDocId(docId) ? docId.slice(EXTERNAL_PREFIX.length) : "";
}

/** Where an external paper can be read: its stored link, else its DOI. */
export function externalUrl(source: { doc_id: string; url?: string; doi?: string }): string {
  const url = source.url?.trim();
  if (url && /^https?:\/\//i.test(url)) return url;
  const doi = source.doi || externalDoi(source.doc_id);
  return `https://doi.org/${doi}`;
}

/** Opens an external paper's page in a new tab. */
export function openExternalSource(source: { doc_id: string; url?: string; doi?: string }): void {
  window.open(externalUrl(source), "_blank", "noopener,noreferrer");
}

/** Sites whose name reads better than their host. */
const SITE_NAMES: Record<string, string> = {
  "arxiv.org": "arXiv",
  "openalex.org": "OpenAlex",
  "semanticscholar.org": "Semantic Scholar",
  "biorxiv.org": "bioRxiv",
  "medrxiv.org": "medRxiv",
  "ncbi.nlm.nih.gov": "PubMed Central",
  "pubmed.ncbi.nlm.nih.gov": "PubMed",
};

/** What the link to an external paper says: "View on arXiv", "View on
 *  example.org"; a bare DOI link goes to the publisher's page. */
export function externalLinkLabel(url: string): string {
  let host: string;
  try {
    host = new URL(url).hostname.toLowerCase().replace(/^www\./, "");
  } catch {
    return "View the paper's page";
  }
  if (host === "doi.org" || host === "dx.doi.org") return "View on the publisher's site";
  const named = SITE_NAMES[host] ?? Object.entries(SITE_NAMES).find(([h]) => host.endsWith(`.${h}`))?.[1];
  return `View on ${named ?? host}`;
}
