import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { authFetch } from "../../lib/authFetch";
import { useSignInMode } from "../../hooks/useSignInProviders";
import { Card, EmptyRow, Row, Section, Status } from "./ui";

interface OwnedLink {
  id: string;
  kind: "conversation" | "collection";
  target_id: string;
  title: string;
  created_at: string;
  expires_at?: string;
}

/** "Expires in 5 h", "Expires in 3 days", or "No expiry". */
function expiry(at: string | undefined, now = Date.now()): string {
  if (!at) return "No expiry";
  const ms = new Date(at).getTime() - now;
  if (Number.isNaN(ms)) return "No expiry";
  const hours = Math.max(1, Math.round(ms / 3_600_000));
  if (hours < 48) return `Expires in ${hours} h`;
  return `Expires in ${Math.round(hours / 24)} days`;
}

/**
 * Every live public link the account made, to conversations and collections,
 * each with a way to turn it off. Anyone holding one of these can open what it
 * points at, so they are listed where the reader looks for who sees what.
 *
 * A single-user install cannot make links; without any it leaves the section
 * out rather than promise a feature it doesn't have.
 */
export default function PublicLinksSection() {
  const [links, setLinks] = useState<OwnedLink[] | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const signInMode = useSignInMode();

  useEffect(() => {
    authFetch("/api/user/share-links", { credentials: "include" })
      .then((r) => (r.ok ? r.json() : null))
      .then((data) => setLinks(Array.isArray(data?.links) ? (data.links as OwnedLink[]) : []))
      .catch(() => setLinks([]));
  }, []);

  const revoke = async (link: OwnedLink) => {
    setBusy(link.id);
    setError(null);
    const url = link.kind === "conversation"
      ? `/api/user/conversation-share-links/${encodeURIComponent(link.id)}`
      : `/api/user/share-links/${encodeURIComponent(link.id)}`;
    try {
      const res = await authFetch(url, { method: "DELETE", credentials: "include" });
      if (!res.ok) throw new Error();
      setLinks((all) => (all ?? []).filter((l) => l.id !== link.id));
    } catch {
      setError("Could not revoke that link. Please try again.");
    } finally {
      setBusy(null);
    }
  };

  if (links === null) return null;
  if (links.length === 0 && signInMode !== "oauth") return null;

  return (
    <Section title="Public links" description="Anyone with one of these can open what it points to.">
      <Card>
        {links.length === 0 ? (
          <EmptyRow label="No public links yet" help="Links you share to a conversation or collection are listed here." />
        ) : (
          links.map((link) => (
            <Row
              key={link.id}
              label={
                link.kind === "conversation" ? (
                  <Link className="settings-row__title-link" to={`/conversation/${encodeURIComponent(link.target_id)}`}>
                    {link.title}
                  </Link>
                ) : (
                  <span className="settings-row__title">{link.title}</span>
                )
              }
              help={`${link.kind === "conversation" ? "Conversation" : "Collection"} · ${expiry(link.expires_at)}`}
              control={
                <button
                  type="button"
                  className="settings-btn"
                  disabled={busy === link.id}
                  aria-label={`Revoke the link to ${link.title}`}
                  onClick={() => void revoke(link)}
                >
                  {busy === link.id ? "Revoking…" : "Revoke"}
                </button>
              }
            />
          ))
        )}
      </Card>
      {error && <Status tone="error">{error}</Status>}
    </Section>
  );
}
