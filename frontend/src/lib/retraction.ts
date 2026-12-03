import type { Retraction } from "../types/library";

/** The card badge: one word where one will do. */
export function retractionBadge(status: string): string {
  switch (status) {
    case "retraction": return "Retracted";
    case "partial_retraction": return "Partly retracted";
    case "withdrawal": return "Withdrawn";
    case "removal": return "Removed";
    case "expression_of_concern": return "Concern";
    default: return "Notice";
  }
}

/** The fact-line form: "Retracted 2020", "Expression of concern 2021". */
export function retractionFact(r: Retraction): string {
  const label = r.status === "expression_of_concern" ? "Expression of concern" : retractionBadge(r.status);
  const year = r.date?.slice(0, 4);
  return year ? `${label} ${year}` : label;
}

/** The tooltip: when, and who reported it. */
export function retractionTitle(r: Retraction): string {
  const by = r.source === "retraction-watch" ? "Retraction Watch" : "the publisher";
  return `${retractionFact(r)}, reported by ${by}`;
}
