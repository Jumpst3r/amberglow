import { useCallback, useEffect, useId, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { FlashFor, Row, Switch } from "./ui";
import { useFlash } from "./useFlash";
import { DIGEST_DAYS, browserTimeZone } from "../../lib/digest";

interface Settings {
  mode: "off" | "weekly";
  /** Local weekday, 0 Sunday … 6 Saturday. */
  day: number;
  timezone: string;
  email_ready: boolean;
  sent_at?: string;
}

/**
 * The weekly discovery digest: one email a week with the few new papers worth
 * the reader's time across their collections. It needs email notifications
 * on, so it sits under that switch and waits for it.
 */
export default function DigestSettings({ emailReady }: { emailReady: boolean }) {
  const [s, setS] = useState<Settings | null>(null);
  const [saving, setSaving] = useState(false);
  const [preview, setPreview] = useState<number | null>(null);
  const { flash, say } = useFlash();
  const switchId = useId();
  const dayId = useId();

  const load = useCallback(async () => {
    const r = await authFetch("/api/user/discovery-digest", { credentials: "include" });
    if (r.ok) setS((await r.json()) as Settings);
  }, []);

  // Reloaded when email readiness changes: the server's email_ready follows it.
  useEffect(() => { void load(); }, [load, emailReady]);

  useEffect(() => {
    if (s?.mode !== "weekly" || !emailReady) {
      setPreview(null);
      return;
    }
    let live = true;
    void authFetch("/api/user/discovery-digest/preview", { credentials: "include" })
      .then((r) => (r.ok ? r.json() : null))
      .then((body: { count?: number } | null) => { if (live && body) setPreview(body.count ?? 0); })
      .catch(() => undefined);
    return () => { live = false; };
  }, [s?.mode, emailReady]);

  const save = async (next: Partial<Settings>) => {
    if (!s) return;
    const prev = s;
    const merged = { ...s, ...next };
    setS(merged);
    setSaving(true);
    try {
      const r = await authFetch("/api/user/discovery-digest", {
        method: "PUT",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ mode: merged.mode, day: merged.day, timezone: browserTimeZone() }),
      });
      if (!r.ok) {
        const body = (await r.json().catch(() => ({}))) as { error?: string };
        throw new Error(body.error || "Couldn't save the digest settings.");
      }
      setS((await r.json()) as Settings);
      say("digest", "ok", merged.mode === "weekly" ? `Digest on, every ${DIGEST_DAYS[merged.day]} morning.` : "Digest off.");
    } catch (e) {
      setS(prev);
      say("digest", "error", e instanceof Error ? e.message : "Couldn't save the digest settings.");
    } finally {
      setSaving(false);
    }
  };

  if (!s) return null;
  const on = s.mode === "weekly" && emailReady;

  return (
    <>
      <Row
        label="Weekly discovery digest"
        labelId={switchId}
        help={
          !emailReady
            ? "Turn on email above to get it."
            : on
              ? preview === null
                ? "New papers for the collections you work in most, from followed authors and your topic watches, once a week."
                : preview === 0
                  ? "Nothing new yet this week. An empty digest is never sent."
                  : `The next one would hold ${preview} paper${preview === 1 ? "" : "s"}.`
              : "New papers for the collections you work in most, from followed authors and your topic watches, once a week."
        }
        control={
          <Switch
            checked={on}
            labelledBy={switchId}
            disabled={saving || !emailReady}
            onChange={(next) => void save({ mode: next ? "weekly" : "off" })}
          />
        }
      >
        <FlashFor flash={flash} at="digest" />
      </Row>
      {on && (
        <Row
          label="Send it on"
          htmlFor={dayId}
          help={s.timezone ? `Mornings, ${s.timezone} time.` : "Mornings, UTC."}
          control={
            <select
              id={dayId}
              className="settings-select"
              value={s.day}
              disabled={saving}
              onChange={(e) => void save({ day: Number(e.target.value) })}
            >
              {DIGEST_DAYS.map((d, i) => (
                <option key={d} value={i}>{d}</option>
              ))}
            </select>
          }
        />
      )}
    </>
  );
}
