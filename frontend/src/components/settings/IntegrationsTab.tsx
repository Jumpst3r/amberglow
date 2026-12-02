import { useCallback, useEffect, useId, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { INTEGRATIONS, type IntegrationKey } from "./integrations";
import AutoFileSection from "./AutoFileSection";
import { Card, Disclosure, Row, Section, Status, Switch } from "./ui";

/** The four opt-out flags, as the account stores them. */
type IntegrationPrefs = Record<`disable_${IntegrationKey}`, boolean>;

const EMPTY: IntegrationPrefs = {
  disable_opencitations: false,
  disable_dblp: false,
  disable_crossref: false,
  disable_openalex: false,
};

/**
 * Which external sources the app may consult.
 *
 * Each source is one line and one switch. The four-part account of what it is
 * used for, when it is contacted, what is sent and what breaks without it is
 * still here in full — behind a disclosure, because it is reference text that
 * someone reads once, and it used to take up more of the settings dialog than
 * every other setting combined.
 *
 * Writes go to PATCH /api/user/integrations, not to the profile: that endpoint
 * marks onboarding complete on every save, so turning off Crossref used to be
 * recorded as "this reader has filled in their academic field".
 */
export default function IntegrationsTab() {
  const [prefs, setPrefs] = useState<IntegrationPrefs | null>(null);
  const [saving, setSaving] = useState<IntegrationKey | "all" | null>(null);
  const [error, setError] = useState<string | null>(null);
  const masterId = useId();

  useEffect(() => {
    authFetch("/api/user/integrations", { credentials: "include" })
      .then((r) => (r.ok ? r.json() : null))
      .then((data) => setPrefs(data ? (data as IntegrationPrefs) : { ...EMPTY }))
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
      if (!res.ok) throw new Error("Could not save that. Please try again.");
      setPrefs((await res.json()) as IntegrationPrefs);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not save that. Please try again.");
    } finally {
      setSaving(null);
    }
  }, []);

  const allOff = prefs !== null && INTEGRATIONS.every((i) => prefs[`disable_${i.key}`]);

  const setAll = (on: boolean) => patch({
    disable_opencitations: !on,
    disable_crossref: !on,
    disable_openalex: !on,
  }, "all");

  return (
    <div className="settings-stack">
      <AutoFileSection />

      <Section
        title="Metadata sources"
        description="Where venues, DOIs, abstracts and citations are looked up."
      >
        <Card>
          <Row
            label="Look up paper details"
            labelId={masterId}
            help={
              allOff
                ? "Every source is off. Uploads still work; the metadata is left blank."
                : "One switch for all sources below."
            }
            control={
              <Switch
                checked={prefs !== null && !allOff}
                labelledBy={masterId}
                disabled={prefs === null || saving !== null}
                onChange={(next) => void setAll(next)}
              />
            }
          />
          {INTEGRATIONS.map((info) => {
            const off = prefs?.[`disable_${info.key}`] ?? false;
            const busy = saving === info.key || saving === "all";
            return (
              <Row
                key={info.key}
                label={
                  <>
                    {info.name}
                    {info.local && <span className="settings-badge">Queried locally</span>}
                  </>
                }
                help={info.summary}
                control={
                  <Switch
                    checked={prefs !== null && !off}
                    label={`${off ? "Enable" : "Disable"} ${info.name}`}
                    disabled={prefs === null || busy}
                    onChange={(next) => void patch({ [`disable_${info.key}`]: !next } as Partial<IntegrationPrefs>, info.key)}
                  />
                }
              >
                {/* Disclosure rather than a second dialog: this is reference
                    text, and a modal over a modal fought the settings surface
                    for both the Escape key and the focus trap. */}
                <Disclosure summary={`What ${info.name} receives`}>
                  <p>
                    <strong>Sent:</strong> {info.data_sent}
                  </p>
                  <p>
                    <strong>If off:</strong> {info.impact_if_disabled}
                  </p>
                  <p className="settings-info-links">
                    <a href={info.url} target="_blank" rel="noopener noreferrer">Website ↗</a>
                    {info.privacy_url && (
                      <a href={info.privacy_url} target="_blank" rel="noopener noreferrer">
                        Privacy policy ↗
                      </a>
                    )}
                  </p>
                </Disclosure>
              </Row>
            );
          })}
        </Card>
        {error && <Status tone="error">{error}</Status>}
      </Section>
    </div>
  );
}
