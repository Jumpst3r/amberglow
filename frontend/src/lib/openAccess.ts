/**
 * Open-access source detection from a DOI prefix.
 *
 * Preprint servers mint DOIs under stable prefixes, so a paper hosted on one is
 * recognisable without a network call. Discovery rows use this to promise a
 * free PDF before the user commits to opening the paper.
 */
export function getOpenAccessLabel(doi: string): string | null {
  if (!doi) return null;
  if (/^10\.48550\/[aA]r[xX]iv\./.test(doi)) return "arXiv";
  if (/^10\.1101\/\d{4}\.\d{2}\.\d{2}\./.test(doi)) return "bioRxiv";
  return null;
}
