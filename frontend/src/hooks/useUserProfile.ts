import { useState, useEffect, useCallback } from "react";
import { authFetch } from "../lib/authFetch";
import { resetTaxonomyVenues } from "../lib/taxonomyVenues";

export interface UserProfile {
  display_name: string;
  institution: string;
  academic_field_id: number | null;
  field_subcategory_id: number | null;
  followed_venue_ids: number[];
  onboarding_completed: boolean;
  disable_opencitations: boolean;
  disable_dblp: boolean;
  disable_crossref: boolean;
  disable_openalex: boolean;
}

interface UseUserProfileResult {
  profile: UserProfile | null;
  loading: boolean;
  save: (p: UserProfile) => Promise<void>;
  reload: () => void;
}

export function useUserProfile(isApprovedUser: boolean): UseUserProfileResult {
  const [profile, setProfile] = useState<UserProfile | null>(null);
  const [loading, setLoading] = useState(false);

  const load = useCallback(() => {
    if (!isApprovedUser) return;
    setLoading(true);
    authFetch("/api/user/profile", { credentials: "include" })
      .then((res) => (res.ok ? res.json() : null))
      .then((data) => {
        if (data) setProfile(data as UserProfile);
      })
      .catch(() => {})
      .finally(() => setLoading(false));
  }, [isApprovedUser]);

  useEffect(() => {
    load();
  }, [load]);

  const save = useCallback(async (p: UserProfile) => {
    const res = await authFetch("/api/user/profile", {
      method: "PUT",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(p),
    });
    if (!res.ok) {
      const data = await res.json().catch(() => ({}));
      throw new Error((data as { error?: string }).error ?? "Failed to save profile");
    }
    // Followed venues may have changed; the next reader fetches them afresh.
    resetTaxonomyVenues();
    setProfile({ ...p, onboarding_completed: true });
  }, []);

  return { profile, loading, save, reload: load };
}
