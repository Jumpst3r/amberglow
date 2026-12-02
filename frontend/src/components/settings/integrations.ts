/**
 * The third-party sources the app can consult, and what it tells the reader
 * about each one.
 *
 * Kept out of the settings component because it is reference copy, not UI: the
 * disclosure in Settings shows it, the privacy page could show the same text,
 * and neither should have to reach into a dialog for it.
 */

export type IntegrationKey = "opencitations" | "dblp" | "crossref" | "openalex";

export interface IntegrationInfo {
  key: IntegrationKey;
  name: string;
  url: string;
  // Empty for a source queried locally: with nothing sent, there is no data
  // handling by a third party to disclose, and showing a privacy policy would
  // imply otherwise.
  privacy_url: string;
  // local marks a source that is read from a copy on our own servers rather
  // than called over the network. It changes what the info panel claims.
  local?: boolean;
  summary: string;
  /** What leaves your account, in one line. Nothing about request headers or IPs. */
  data_sent: string;
  /** What stops working if switched off, in one line. */
  impact_if_disabled: string;
}

export const INTEGRATIONS: IntegrationInfo[] = [
  {
    key: "opencitations",
    name: "OpenCitations",
    url: "https://opencitations.net",
    privacy_url: "https://opencitations.net/privacy-policy/",
    summary: "Open citation graph: which paper cites which, keyed by DOI.",
    data_sent: "Only the DOI of a paper being looked up.",
    impact_if_disabled:
      "No citation counts, cited-by lists or extracted references.",
  },
  {
    key: "crossref",
    name: "Crossref",
    url: "https://www.crossref.org",
    privacy_url: "https://www.crossref.org/operations-and-sustainability/privacy/",
    summary: "The DOI registry, for author and work metadata across publishers.",
    data_sent: "A paper's DOI, or an author name when you browse their papers.",
    impact_if_disabled:
      "No extra citation metadata, and no author-papers view.",
  },
  {
    key: "openalex",
    name: "OpenAlex",
    url: "https://openalex.org",
    privacy_url: "https://openalex.org/privacy-policy",
    summary:
      "Open catalogue of scholarly works, for abstracts, citation counts and topics.",
    data_sent: "Only the DOIs of papers being enriched.",
    impact_if_disabled:
      "No abstracts, topics, citation counts or “Most cited” sort from OpenAlex.",
  },
];
