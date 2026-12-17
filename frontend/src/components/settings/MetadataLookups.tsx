import { useCallback, useEffect, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { INTEGRATIONS, type IntegrationKey } from "./integrations";
import { Card, Row, Section, Status, Switch } from "./ui";

/** The opt-out flags, as the account stores them. */
type IntegrationPrefs = Record<`disable_${IntegrationKey}`, boolean>;

const EMPTY: IntegrationPrefs = {
  disable_opencitations: false,
  disable_dblp: false,
  disable_crossref: false,
  disable_openalex: false,
};

/**
 * The outside services asked for paper details: one switch each, saying what
 * the service receives while on and what is missing while off, with a switch
 * for all of them against the heading.
 *
 * Writes go to PATCH /api/user/integrations, not to the profile: a profile
 * save also marks onboarding complete.
 */
export default function MetadataLookups() {
  const [prefs, setPrefs] = useState<IntegrationPrefs | null>(null);
  const [saving, setSaving] = useState<IntegrationKey | "all" | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    authFetch("/api/user/integrations", { credentials: "include" })
      .then((r) => (r.ok ? r.json() : null))
      .then((data) => setPrefs({ ...EMPTY, ...(data as Partial<IntegrationPrefs> | null) }))
      .catch(() => setPrefs({ ...EMPTY }));
  }, []);

  const patch = useCallback(async (body: Partial<IntegrationPrefs>, busy: IntegrationKey | "all") => {
    setSaving(busy);
    setError(null);
    try {
      const res = await authFetch("/api/user/integrations", {
        method: "PATCH",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      if (!res.ok) throw new Error();
      setPrefs((await res.json()) as IntegrationPrefs);
    } catch {
      setError("Could not save that. Please try again.");
    } finally {
      setSaving(null);
    }
  }, []);

  const allOff = prefs !== null && INTEGRATIONS.every((i) => prefs[`disable_${i.key}`]);
  const setAll = (on: boolean) =>
    patch(Object.fromEntries(INTEGRATIONS.map((i) => [`disable_${i.key}`, !on])) as Partial<IntegrationPrefs>, "all");

  return (
    <Section
      title="Metadata lookups"
      description="Services asked for abstracts, venues and citations."
      action={
        <Switch
          checked={prefs !== null && !allOff}
          label="All metadata lookups"
          disabled={prefs === null || saving !== null}
          onChange={(next) => void setAll(next)}
        />
      }
    >
      <Card>
        {INTEGRATIONS.map((info) => {
          const off = prefs?.[`disable_${info.key}`] ?? false;
          const busy = saving === info.key || saving === "all";
          return (
            <Row
              key={info.key}
              label={
                <>
                  {info.name}
                  <a className="settings-row__link" href={info.privacy_url || info.url} target="_blank" rel="noopener noreferrer">
                    {info.privacy_url ? "Privacy policy" : "Website"}
                  </a>
                </>
              }
              help={off ? `Off: ${info.impact_if_disabled}` : `Receives ${info.data_sent}`}
              control={
                <Switch
                  checked={prefs !== null && !off}
                  label={info.name}
                  disabled={prefs === null || busy}
                  onChange={(next) => void patch({ [`disable_${info.key}`]: !next } as Partial<IntegrationPrefs>, info.key)}
                />
              }
            />
          );
        })}
      </Card>
      {error && <Status tone="error">{error}</Status>}
    </Section>
  );
}
