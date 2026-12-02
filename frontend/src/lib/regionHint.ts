/**
 * The Service is not offered in the EU, the EEA or the UK (Terms of Use,
 * section 1). Approving someone the admin can tell is there undercuts that,
 * so the approval queue flags addresses on those countries' domains. It is a
 * hint, not a rule: a .de address says little about where someone lives.
 */
const EXCLUDED_TLDS = new Set([
  // EU
  "at", "be", "bg", "hr", "cy", "cz", "dk", "ee", "fi", "fr", "de", "gr", "hu", "ie", "it",
  "lv", "lt", "lu", "mt", "nl", "pl", "pt", "ro", "sk", "si", "es", "se", "eu",
  // EEA outside the EU
  "is", "li", "no",
  // United Kingdom
  "uk",
]);

/** Returns the country domain that put an address in the excluded region, or null. */
export function excludedRegionDomain(...addresses: (string | null | undefined)[]): string | null {
  for (const a of addresses) {
    const at = a?.lastIndexOf("@") ?? -1;
    if (!a || at < 0) continue;
    const tld = a.slice(at + 1).toLowerCase().split(".").pop() ?? "";
    if (EXCLUDED_TLDS.has(tld)) return `.${tld}`;
  }
  return null;
}
