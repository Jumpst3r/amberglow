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
  /** What leaves your account, after "Receives". Nothing about request headers or IPs. */
  data_sent: string;
  /** What is missing while it is off, in a few words. */
  impact_if_disabled: string;
}

export const INTEGRATIONS: IntegrationInfo[] = [
  {
    key: "opencitations",
    name: "OpenCitations",
    url: "https://opencitations.net",
    privacy_url: "https://opencitations.net/privacy-policy/",
    data_sent: "the DOI of the paper being looked up.",
    impact_if_disabled: "no citation counts, cited-by lists or extracted references.",
  },
  {
    key: "crossref",
    name: "Crossref",
    url: "https://www.crossref.org",
    privacy_url: "https://www.crossref.org/operations-and-sustainability/privacy/",
    data_sent: "a paper's DOI, or an author's name when you browse their papers.",
    impact_if_disabled: "no author pages, and less metadata.",
  },
  {
    key: "openalex",
    name: "OpenAlex",
    url: "https://openalex.org",
    privacy_url: "https://openalex.org/privacy-policy",
    data_sent: "DOIs, and search terms from your question when an answer looks beyond your library (you can turn that off alone under Answers).",
    impact_if_disabled: "no abstracts, topics or citation counts, and answers stay within your library.",
  },
];
