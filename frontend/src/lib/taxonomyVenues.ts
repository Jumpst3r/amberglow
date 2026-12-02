import { useEffect, useState } from "react";
import { authFetch } from "./authFetch";
import type { AcademicVenue } from "../types/library";

/**
 * The venues the reader follows (or their field's venues), from onboarding.
 * They only change when the profile is saved, so one copy serves every
 * surface for the whole session: the library and the discovery feed used to
 * fetch /library-filters each time they mounted.
 */

let cached: Promise<AcademicVenue[]> | null = null;

function load(): Promise<AcademicVenue[]> {
  return authFetch("/api/user/library-filters", { credentials: "include" })
    .then((res) => (res.ok ? res.json() : Promise.reject(new Error(`library-filters ${res.status}`))))
    .then((data) => (Array.isArray(data?.taxonomy_venues) ? (data.taxonomy_venues as AcademicVenue[]) : []));
}

/** The venues, fetched once and shared. A failed read is retried next call. */
export function getTaxonomyVenues(): Promise<AcademicVenue[]> {
  if (!cached) {
    const p = load();
    cached = p;
    p.catch(() => { if (cached === p) cached = null; });
  }
  return cached;
}

/** Forget the venues: after a profile save, and at sign-out. */
export function resetTaxonomyVenues(): void {
  cached = null;
}

export function useTaxonomyVenues(): AcademicVenue[] {
  const [venues, setVenues] = useState<AcademicVenue[]>([]);
  useEffect(() => {
    let cancelled = false;
    getTaxonomyVenues().then((v) => { if (!cancelled) setVenues(v); }).catch(() => {});
    return () => { cancelled = true; };
  }, []);
  return venues;
}
