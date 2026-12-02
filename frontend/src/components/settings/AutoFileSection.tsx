import { useEffect, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { Card, Section, Status } from "./ui";

type Mode = "off" | "suggest" | "on";

const OPTIONS: { key: Mode; label: string; help: string }[] = [
  {
    key: "suggest",
    label: "Suggest",
    help: "Pre-selects the best fit where you pick a destination.",
  },
  {
    key: "on",
    label: "File automatically",
    help: "As Suggest, and files papers saved without a picker when the fit is clear.",
  },
  { key: "off", label: "Off", help: "Papers go where you send them, and nowhere else." },
];

/**
 * Auto-filing: whether new papers are matched to the collections the reader
 * already has. One light model call per paper, on its title and abstract.
 * It never creates a collection, and never puts a paper in a shared
 * collection without asking.
 */
export default function AutoFileSection() {
  const [mode, setMode] = useState<Mode | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    authFetch("/api/user/preferences/auto-file", { credentials: "include" })
      .then((r) => (r.ok ? r.json() : null))
      .then((data) => setMode((data?.mode as Mode) ?? "suggest"))
      .catch(() => setMode("suggest"));
  }, []);

  const save = async (next: Mode) => {
    if (next === mode) return;
    const prev = mode;
    setMode(next);
    setSaving(true);
    setError(null);
    try {
      const res = await authFetch("/api/user/preferences/auto-file", {
        method: "PUT",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ mode: next }),
      });
      if (!res.ok) throw new Error();
    } catch {
      setMode(prev);
      setError("Could not save that. Please try again.");
    } finally {
      setSaving(false);
    }
  };

  return (
    <Section
      title="Auto-filing"
      description="File new papers into your existing collections. Shared collections always ask first."
    >
      <Card>
        <div className="settings-options" role="radiogroup" aria-label="Auto-filing for new papers">
          {OPTIONS.map((opt) => {
            const on = mode === opt.key;
            return (
              <button
                key={opt.key}
                type="button"
                role="radio"
                aria-checked={on}
                className={`settings-option${on ? " settings-option--on" : ""}`}
                disabled={mode === null || saving}
                onClick={() => void save(opt.key)}
              >
                <span className="settings-option__mark" aria-hidden="true" />
                <span className="settings-option__text">
                  <span className="settings-option__label">{opt.label}</span>
                  <span className="settings-option__help">{opt.help}</span>
                </span>
              </button>
            );
          })}
        </div>
      </Card>
      {error && <Status tone="error">{error}</Status>}
    </Section>
  );
}
