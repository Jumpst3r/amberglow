/**
 * The third-party sources the app can consult, and what it tells the reader
 * about each one. Reference copy, kept apart from the settings UI that shows it.
 */

export type IntegrationKey = "opencitations" | "dblp" | "crossref" | "openalex";

interface IntegrationInfo {
  key: IntegrationKey;
  name: string;
  url: string;
  /** Empty when nothing is sent to the source, so no third-party policy applies. */
  privacy_url: string;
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
    data_sent: "The DOIs of papers being enriched and, when an answer looks beyond your library, search terms drawn from your question.",
    impact_if_disabled:
      "No abstracts, topics, citation counts or “Most cited” sort from OpenAlex, and answers never look beyond your library.",
  },
];
