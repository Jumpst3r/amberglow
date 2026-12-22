import { useEffect, useRef, useState } from "react";
import ProfileForm from "../ProfileForm";
import { Card, Status } from "./ui";
import type { UserProfile } from "../../hooks/useUserProfile";

interface Props {
  profile: UserProfile | null;
  /** Used only until the reader saves a profile of their own. */
  fallbackDisplayName?: string;
  onProfileSave: (p: UserProfile) => Promise<void>;
  /** Lets the shell warn before navigating away from unsaved edits. */
  onDirtyChange: (dirty: boolean) => void;
}

/** How long the "saved" confirmation stays up before it stops being true. */
const SAVED_NOTICE_MS = 4000;

export default function ProfileTab({ profile, fallbackDisplayName = "", onProfileSave, onDirtyChange }: Props) {
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const savedTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  // Hide the confirmation after a while, so it never claims a save that later
  // edits have made stale.
  useEffect(() => {
    if (!saved) return;
    savedTimer.current = setTimeout(() => setSaved(false), SAVED_NOTICE_MS);
    return () => { if (savedTimer.current) clearTimeout(savedTimer.current); };
  }, [saved]);

  // Leaving the tab drops the guard with it, so the shell does not keep asking
  // about a form that is no longer mounted.
  useEffect(() => () => onDirtyChange(false), [onDirtyChange]);

  return (
    <div className="settings-stack">
      <Card padded>
        {profile ? (
          <ProfileForm
            initialValues={{
              ...profile,
              // The sign-in provider already supplied a name. Prefill it for
              // the full editor instead of making a new collaborator type it
              // before they can use the collection.
              display_name: profile.display_name || fallbackDisplayName,
            }}
            saving={saving}
            error={error}
            onDirtyChange={onDirtyChange}
            unsaved={!profile.onboarding_completed || !profile.display_name}
            onSave={async (p) => {
              setSaving(true);
              setError(null);
              setSaved(false);
              try {
                await onProfileSave(p);
                onDirtyChange(false);
                setSaved(true);
              } catch (e) {
                setError(e instanceof Error ? e.message : "Failed to save profile");
              } finally {
                setSaving(false);
              }
            }}
          />
        ) : (
          <div className="settings-skeleton-rows" aria-busy="true">
            <span className="settings-skeleton settings-skeleton--line" />
            <span className="settings-skeleton settings-skeleton--line" />
            <span className="settings-skeleton settings-skeleton--line settings-skeleton--short" />
          </div>
        )}
        {saved && <Status tone="ok">Profile saved.</Status>}
      </Card>
    </div>
  );
}
