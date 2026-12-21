import { useState } from "react";
import { QRCodeSVG } from "qrcode.react";
import { adminSend, useAdminData } from "./useAdminData";
import { Badge, Empty, ErrorBanner, Panel } from "./ui";
import { fmtDate, fmtDateTime, fmtRelative } from "./format";
import type { InviteLink } from "./types";

function inviteUrl(token: string) {
  return `${window.location.origin}/api/auth/login?invite=${encodeURIComponent(token)}`;
}

function linkState(l: InviteLink): { tone: "good" | "bad" | "neutral"; label: string } {
  if (l.revoked_at) return { tone: "neutral", label: "Revoked" };
  if (l.live) return { tone: "good", label: "Live" };
  if (l.expires_at && new Date(l.expires_at) < new Date()) return { tone: "bad", label: "Expired" };
  return { tone: "bad", label: "Used up" };
}

function NewInviteForm({ onCreated }: { onCreated: () => void }) {
  const [label, setLabel] = useState("");
  const [days, setDays] = useState("");
  const [maxUses, setMaxUses] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const d = Number(days);
    const m = Number(maxUses);
    setBusy(true);
    setError(null);
    adminSend("/api/admin/invites", "POST", {
      label: label.trim(),
      expires_at: days && d > 0 ? new Date(Date.now() + d * 86_400_000).toISOString() : null,
      max_uses: maxUses && m > 0 ? Math.floor(m) : null,
    })
      .then(() => {
        setLabel("");
        setDays("");
        setMaxUses("");
        onCreated();
      })
      .catch((err: Error) => setError(err.message))
      .finally(() => setBusy(false));
  };

  return (
    <form className="admin-invite-form" onSubmit={submit}>
      <label>
        <span>Label</span>
        <input className="admin-input" value={label} onChange={(e) => setLabel(e.target.value)} placeholder="e.g. Reading group" maxLength={100} />
      </label>
      <label>
        <span>Expires after (days)</span>
        <input className="admin-input" type="number" min={1} value={days} onChange={(e) => setDays(e.target.value)} placeholder="Never" />
      </label>
      <label>
        <span>Max uses</span>
        <input className="admin-input" type="number" min={1} value={maxUses} onChange={(e) => setMaxUses(e.target.value)} placeholder="Unlimited" />
      </label>
      <button type="submit" className="admin-btn admin-btn--sm admin-btn--primary" disabled={busy}>
        {busy ? "Creating…" : "Create link"}
      </button>
      {error && <ErrorBanner message={error} />}
    </form>
  );
}

function InviteRow({ link, onChange }: { link: InviteLink; onChange: () => void }) {
  const [copied, setCopied] = useState(false);
  const [showQr, setShowQr] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const url = inviteUrl(link.token);
  const state = linkState(link);

  const copy = () => {
    navigator.clipboard.writeText(url).then(
      () => {
        setCopied(true);
        setTimeout(() => setCopied(false), 1500);
      },
      () => setError("Couldn’t copy to the clipboard. Select the link and copy it by hand."),
    );
  };

  const revoke = () => {
    setBusy(true);
    setError(null);
    adminSend(`/api/admin/invites/${link.id}/revoke`)
      .then(() => {
        setConfirming(false);
        onChange();
      })
      .catch((e: Error) => setError(e.message))
      .finally(() => setBusy(false));
  };

  return (
    <div className={`admin-invite${link.live ? "" : " admin-invite--dead"}`}>
      <div className="admin-invite__head">
        <strong>{link.label || "Untitled link"}</strong>
        <Badge tone={state.tone}>{state.label}</Badge>
        <span className="admin-note">
          {link.use_count} use{link.use_count === 1 ? "" : "s"}
          {link.max_uses ? ` of ${link.max_uses}` : ""}
          {link.expires_at ? ` · ${link.live ? "expires" : "expired"} ${fmtDate(link.expires_at)}` : ""}
          {link.last_used_at ? ` · last used ${fmtRelative(link.last_used_at)}` : ""}
        </span>
      </div>
      {link.live && !link.token && (
        <div className="admin-toolbar">
          <span className="admin-note">
            This link still works, but it can’t be shown again here (it was saved under an earlier server secret). Revoke it and create a new one to share it.
          </span>
          <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={revoke} disabled={busy}>
            {busy ? "Revoking…" : "Revoke"}
          </button>
        </div>
      )}
      {link.live && link.token && (
        <>
          {showQr && (
            <div className="admin-qr__code">
              <QRCodeSVG value={url} size={148} level="M" marginSize={0} />
            </div>
          )}
          <code className="admin-code">{url}</code>
          <div className="admin-toolbar">
            <button type="button" className="admin-btn admin-btn--sm" onClick={copy}>
              {copied ? "Copied" : "Copy link"}
            </button>
            <button type="button" className="admin-btn admin-btn--sm" onClick={() => setShowQr((v) => !v)}>
              {showQr ? "Hide QR code" : "Show QR code"}
            </button>
            {confirming ? (
              <span className="admin-reset__confirm">
                The link and its QR code stop working.
                <button type="button" className="admin-btn admin-btn--sm admin-btn--danger" onClick={revoke} disabled={busy}>
                  {busy ? "Revoking…" : "Revoke"}
                </button>
                <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={() => setConfirming(false)}>
                  Cancel
                </button>
              </span>
            ) : (
              <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={() => setConfirming(true)}>
                Revoke…
              </button>
            )}
          </div>
        </>
      )}
      {!link.live && <div className="admin-note">Created {fmtDateTime(link.created_at)}</div>}
      {error && <ErrorBanner message={error} />}
    </div>
  );
}

/** Signup links: anyone who signs in through a live one skips the queue. */
export default function InviteLinks() {
  const { data, error, reload, loading } = useAdminData<InviteLink[]>("/api/admin/invites");
  const [showDead, setShowDead] = useState(false);
  const live = (data ?? []).filter((l) => l.live);
  const dead = (data ?? []).filter((l) => !l.live);

  return (
    <Panel
      title="Invite links"
      description="Anyone who signs in through a live link is approved automatically. Give each audience its own link so you can see where people came from and revoke one without the others."
    >
      {error && <ErrorBanner message={error} onRetry={reload} />}
      <NewInviteForm onCreated={reload} />
      {live.length === 0 ? (
        <Empty>{loading ? "Loading…" : "No live links. Create one above."}</Empty>
      ) : (
        <div className="admin-invites">
          {live.map((l) => (
            <InviteRow key={l.id} link={l} onChange={reload} />
          ))}
        </div>
      )}
      {dead.length > 0 && (
        <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={() => setShowDead((v) => !v)}>
          {showDead ? "Hide" : "Show"} {dead.length} revoked, expired or used-up link{dead.length === 1 ? "" : "s"}
        </button>
      )}
      {showDead && (
        <div className="admin-invites">
          {dead.map((l) => (
            <InviteRow key={l.id} link={l} onChange={reload} />
          ))}
        </div>
      )}
    </Panel>
  );
}
