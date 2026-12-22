import { useEffect, useId, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { announceLibraryPicksPref, onLibraryPicksPref } from "../../lib/libraryPicks";
import { FlashFor, Row, Switch } from "./ui";
import { useFlash } from "./useFlash";

/**
 * The switch for discovery's picks at the top of the library. Stored on the
 * account, so it follows the reader to every device; the library's own
 * "Hide picks in library" sets the same thing.
 */
export default function LibraryPicksSetting() {
  const [on, setOn] = useState<boolean | null>(null);
  const [saving, setSaving] = useState(false);
  const { flash, say } = useFlash();
  const switchId = useId();

  useEffect(() => {
    let live = true;
    void authFetch("/api/user/preferences/library-picks", { credentials: "include" })
      .then((r) => (r.ok ? r.json() : null))
      .then((body: { enabled?: boolean } | null) => { if (live && body) setOn(body.enabled !== false); })
      .catch(() => undefined);
    const off = onLibraryPicksPref((next) => { if (live) setOn(next); });
    return () => { live = false; off(); };
  }, []);

  const save = async (next: boolean) => {
    const prev = on;
    setOn(next);
    setSaving(true);
    try {
      const r = await authFetch("/api/user/preferences/library-picks", {
        method: "PUT",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ enabled: next }),
      });
      if (!r.ok) throw new Error();
      announceLibraryPicksPref(next);
      say("picks", "ok", next ? "Picks will show in your library." : "Picks hidden from your library.");
    } catch {
      setOn(prev);
      say("picks", "error", "Couldn't save that. Try again.");
    } finally {
      setSaving(false);
    }
  };

  if (on === null) return null;
  return (
    <Row
      label="Discovery picks"
      labelId={switchId}
      help="Show a few of Discover's top picks above your papers, chosen for the collection you have open."
      control={<Switch checked={on} labelledBy={switchId} disabled={saving} onChange={(next) => void save(next)} />}
    >
      <FlashFor flash={flash} at="picks" />
    </Row>
  );
}
