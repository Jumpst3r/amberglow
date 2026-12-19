import type { AcademicVenue } from "../types/library";
import { venueMatchesTaxonomyVenue } from "./venueUtils";

// Well-known venues whose full names carry no acronym of their own. Checked
// after the taxonomy, so an admin's abbreviation always wins.
const KNOWN: [RegExp, string][] = [
  [/\bieee symposium on security and privacy\b/i, "IEEE S&P"],
  [/\busenix security\b/i, "USENIX Security"],
  [/\bnetwork and distributed system security\b/i, "NDSS"],
  [/\bcomputer and communications security\b/i, "CCS"],
  [/\bapplied cryptography and network security\b/i, "ACNS"],
  [/\bannual computer security applications\b/i, "ACSAC"],
  [/\bpublic[- ]key cryptography\b/i, "PKC"],
  [/\bfinancial cryptography\b/i, "FC"],
  [/\bsecurity and cryptography for networks\b/i, "SCN"],
  [/\bneural information processing systems\b/i, "NeurIPS"],
  [/\binternational conference on machine learning\b/i, "ICML"],
  [/\binternational conference on learning representations\b/i, "ICLR"],
];

// An acronym token: two or more capitals, optionally mixed with lower case or
// digits ("CCS", "ASIACCS", "EuroS&P", "USENIX", "NeurIPS"). The run before
// the second capital takes no capitals, so the two runs cannot trade
// characters: overlapping, they backtracked in cubic time on a crafted venue
// ("A&A&A&…") and froze the tab of everyone shown it.
const ACRONYM = String.raw`[A-Z][a-z&]*[A-Z][A-Za-z&\d]*`;
// How much of a venue the patterns look at. A short form sits at the start
// ("CCS '22: …", "Proceedings of USENIX 2019"); the full venue is returned
// untouched when none is found.
const SCAN_CHARS = 300;
// "CCS '22", "ASIACCS '12", "CRYPTO 2019".
const ACRONYM_YEAR = new RegExp(String.raw`\b(${ACRONYM})\s*(?:'\d{2}|\d{4})\b`);
// "CCS '22: ACM SIGSAC Conference …" — the part before the colon is the short form.
const LEADING_LABEL = /^([^:]{2,24}):\s/;

/**
 * The short form of a venue for a one-line table cell, e.g.
 * "CCS '22: ACM SIGSAC Conference on Computer and Communications Security"
 * becomes "CCS". Returns the venue unchanged when no short form is known, so
 * the caller can always render the result and keep the full string as a
 * tooltip.
 */
export function shortVenueLabel(venue: string, taxonomy: AcademicVenue[] = []): string {
  const v = venue.trim();
  if (!v) return "";
  if (v.length <= 18) return v;

  for (const tv of taxonomy) {
    if (tv.abbreviation && venueMatchesTaxonomyVenue(v, tv)) {
      return tv.abbreviation.split(/[,/]+/)[0].trim();
    }
  }

  const head = v.slice(0, SCAN_CHARS);
  const lead = LEADING_LABEL.exec(head);
  if (lead) {
    const label = lead[1].trim();
    const acr = ACRONYM_YEAR.exec(label);
    return acr ? acr[1] : label;
  }

  const acr = ACRONYM_YEAR.exec(head);
  if (acr && !/^(IEEE|ACM|IACR|LNCS)$/.test(acr[1])) return acr[1];

  for (const [re, short] of KNOWN) {
    if (re.test(head)) return short;
  }
  return v;
}
