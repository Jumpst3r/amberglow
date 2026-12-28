import { useEffect, useId, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { announceConversationsDeleted } from "../../lib/conversationCache";
import { Card, Confirm, FlashFor, Row, Section, Switch } from "./ui";
import { useFlash } from "./useFlash";

const URL = "/api/user/preferences/auto-delete-conversations";

interface Setting {
  enabled: boolean;
  /** How many conversations turning it on would delete right away. */
  due: number;
}

function load(): Promise<Setting> {
  return authFetch(URL, { credentials: "include" }).then((r) => {
    if (!r.ok) throw new Error();
    return r.json() as Promise<Setting>;
  });
}

const conversations = (n: number) => (n === 1 ? "1 conversation" : `${n} conversations`);

/**
 * The switch for deleting conversations left alone for three months. Turning
 * it on deletes the ones that are already that old, so when there are any it
 * asks first and says how many.
 */
export default function AutoDeleteConversations() {
  const [on, setOn] = useState<boolean | null>(null);
  const [due, setDue] = useState<number | null>(null);
  const [saving, setSaving] = useState(false);
  const { flash, say, clear } = useFlash();
  const switchId = useId();

  useEffect(() => {
    let live = true;
    load().then((s) => { if (live) setOn(s.enabled); }).catch(() => undefined);
    return () => { live = false; };
  }, []);

  const save = async (next: boolean) => {
    setSaving(true);
    try {
      const r = await authFetch(URL, {
        method: "PUT",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ enabled: next }),
      });
      if (!r.ok) throw new Error();
      const { deleted = 0 } = (await r.json()) as { deleted?: number };
      setOn(next);
      setDue(null);
      if (deleted > 0) announceConversationsDeleted();
      say("auto-delete", "ok", !next ? "Auto-delete is off." : deleted > 0 ? `Auto-delete is on. Deleted ${conversations(deleted)}.` : "Auto-delete is on.");
    } catch {
      say("auto-delete", "error", "Could not save that. Please try again.");
    } finally {
      setSaving(false);
    }
  };

  // The count is read again here: a link revoked further down this page, or
  // the time since it opened, may have changed it.
  const toggle = async (next: boolean) => {
    clear();
    if (!next) return save(false);
    setSaving(true);
    try {
      const s = await load();
      if (s.due > 0) {
        setDue(s.due);
        return;
      }
    } catch {
      say("auto-delete", "error", "Could not save that. Please try again.");
      return;
    } finally {
      setSaving(false);
    }
    await save(true);
  };

  if (on === null) return null;
  return (
    <Section title="Conversations">
      <Card>
        <Row
          label="Auto-delete old conversations"
          labelId={switchId}
          help="Deletes conversations you haven’t added to for 3 months. Ones with an active public link are kept."
          control={<Switch checked={on} labelledBy={switchId} disabled={saving || due !== null} onChange={(next) => void toggle(next)} />}
        >
          {due !== null && (
            <Confirm
              confirmLabel="Turn on and delete"
              busyLabel="Deleting…"
              busy={saving}
              onConfirm={() => void save(true)}
              onCancel={() => { setDue(null); clear(); }}
            >
              This deletes {conversations(due)} now, and others once they are 3 months old. Deleted conversations cannot be recovered.
            </Confirm>
          )}
          <FlashFor flash={flash} at="auto-delete" />
        </Row>
      </Card>
    </Section>
  );
}
