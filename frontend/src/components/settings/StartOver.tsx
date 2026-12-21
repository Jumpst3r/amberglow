import { useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { resetSyncedPrefs } from "../../lib/uiPrefs";
import { Card, FlashFor, Row, Section } from "./ui";
import { useFlash } from "./useFlash";

/** Putting the look and the first-run panel back as they started. Neither
 *  touches a paper. */
export default function StartOver() {
  const { flash, say, clear } = useFlash();
  const [restoring, setRestoring] = useState(false);
  const [resetting, setResetting] = useState(false);

  const restoreBootstrap = async () => {
    setRestoring(true);
    clear();
    try {
      const res = await authFetch("/api/user/preferences/tour-dismissed", {
        method: "DELETE",
        credentials: "include",
      });
      if (!res.ok) throw new Error();
      say("tour", "ok", "It shows next time you open the library.");
    } catch {
      say("tour", "error", "Could not bring it back. Please try again.");
    } finally {
      setRestoring(false);
    }
  };

  const resetAppearance = async () => {
    setResetting(true);
    clear();
    await resetSyncedPrefs();
    setResetting(false);
    say("appearance", "ok", "Back to the defaults.");
  };

  return (
    <Section title="Start over">
      <Card>
        <Row
          label="Getting-started panel"
          help="The first steps a new library shows."
          control={
            <button type="button" className="settings-btn" onClick={restoreBootstrap} disabled={restoring}>
              {restoring ? "Restoring…" : "Show again"}
            </button>
          }
        >
          <FlashFor flash={flash} at="tour" />
        </Row>
        <Row
          label="Appearance"
          help="Theme, text, highlights and density, back to the defaults."
          control={
            <button type="button" className="settings-btn" onClick={resetAppearance} disabled={resetting}>
              {resetting ? "Resetting…" : "Reset"}
            </button>
          }
        >
          <FlashFor flash={flash} at="appearance" />
        </Row>
      </Card>
    </Section>
  );
}
