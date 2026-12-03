import { useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { formatBytes, storageLevel, type StorageUsage } from "../../lib/storage";
import { emitStorageChanged, useStorageUsage } from "../../hooks/useStorageUsage";
import type { SettingsUser } from "./SettingsPage";
import SignInMethods from "./SignInMethods";
import { useSignInMode } from "../../hooks/useSignInProviders";
import { Card, Confirm, FlashFor, Row, Section } from "./ui";
import { useFlash } from "./useFlash";
import { avatarSrc } from "../../lib/avatar";

interface Props {
  user: SettingsUser;
}

/** The line under the account's name: its email, else its key when that is a
 *  readable login rather than an opaque u_… key. */
function accountLabel(user: SettingsUser): string {
  if (user.account_email) return user.account_email;
  return user.email.startsWith("u_") ? "" : user.email;
}

/** Up to two initials, for an account whose provider supplied no picture. */
function initials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return "?";
  const first = parts[0][0] ?? "";
  const last = parts.length > 1 ? parts[parts.length - 1][0] ?? "" : "";
  return (first + last).toUpperCase();
}

/** A share of the limit as a bar width, floored so a sliver is still visible.
 *  With no limit (limit_bytes 0) the bar is the breakdown of what is used. */
function share(bytes: number, usage: StorageUsage): number {
  const whole = usage.limit_bytes || usage.used_bytes;
  if (!whole || bytes <= 0) return 0;
  return Math.max(1, Math.min(100, (bytes / whole) * 100));
}

/**
 * Who you are signed in as, and what that account is holding: the storage
 * breakdown (the sidebar has only a meter) and the one action that recovers
 * space, in the same card.
 */
export default function AccountTab({ user }: Props) {
  const { usage } = useStorageUsage();
  const signInMode = useSignInMode();
  const { flash, say } = useFlash();
  const [revoking, setRevoking] = useState(false);
  const [confirmRevoke, setConfirmRevoke] = useState(false);
  const [emptying, setEmptying] = useState(false);
  const [confirmEmpty, setConfirmEmpty] = useState(false);
  const [avatarFailed, setAvatarFailed] = useState(false);

  const revokeEverywhere = async () => {
    setRevoking(true);
    try {
      const res = await authFetch("/api/auth/revoke-tokens", {
        method: "POST",
        credentials: "include",
      });
      if (!res.ok) {
        say("sessions", "error", "Could not sign out the other sessions. Please try again.");
        setRevoking(false);
        return;
      }
      // Every token, this browser's included, is dead now — go to the login
      // page rather than leaving a session that 401s on its next request.
      window.location.href = "/";
    } catch {
      say("sessions", "error", "Network error. Please try again.");
      setRevoking(false);
    }
  };

  const emptyTrash = async () => {
    setEmptying(true);
    try {
      const res = await authFetch("/api/user/documents/trash/empty", {
        method: "POST",
        credentials: "include",
      });
      if (!res.ok) throw new Error();
      emitStorageChanged();
      setConfirmEmpty(false);
      say("trash", "ok", "Trash emptied.");
    } catch {
      say("trash", "error", "Could not empty the trash. Please try again.");
    } finally {
      setEmptying(false);
    }
  };

  const level = usage ? storageLevel(usage) : "ok";
  const label = accountLabel(user);
  const badges = [
    user.role === "admin" && "Administrator",
    user.status === "pending" && "Awaiting approval",
  ].filter(Boolean) as string[];

  return (
    <div className="settings-stack">
      <div className="settings-identity">
        {user.avatar_url && !avatarFailed ? (
          <img
            className="settings-identity__avatar"
            src={avatarSrc(user.avatar_url)}
            alt=""
            referrerPolicy="no-referrer"
            onError={() => setAvatarFailed(true)}
          />
        ) : (
          <span className="settings-identity__avatar settings-identity__avatar--initials" aria-hidden="true">
            {initials(user.name)}
          </span>
        )}
        <div className="settings-identity__text">
          <span className="settings-identity__name">
            {user.name}
            {badges.map((b) => <span key={b} className="settings-badge">{b}</span>)}
          </span>
          {label && <span className="settings-identity__email">{label}</span>}
        </div>
        {/* A plain link: the app clears what this browser cached on the way out. */}
        <a className="settings-btn" href="/api/auth/logout">Sign out</a>
      </div>

      {/* Linked sign-in providers; a single-user install signs in with its
          password and has none. */}
      {signInMode === "oauth" && <SignInMethods />}

      <Section title="Storage">
        <Card>
          {!usage ? (
            <div className="settings-storage settings-storage--loading" aria-busy="true">
              <span className="settings-skeleton settings-skeleton--line" />
              <span className="settings-skeleton settings-skeleton--bar" />
              <span className="settings-skeleton settings-skeleton--line settings-skeleton--short" />
            </div>
          ) : (
            <>
              <div className={`settings-storage settings-storage--${level}`}>
                <div className="settings-storage__line">
                  <span className="settings-storage__figures">
                    <strong>{formatBytes(usage.used_bytes)}</strong>
                    {usage.limit_bytes ? <> of {formatBytes(usage.limit_bytes)} used</> : " used"}
                  </span>
                  <span className="settings-storage__free">
                    {!usage.limit_bytes ? "No limit" : level === "full" ? "Library full" : `${formatBytes(usage.remaining_bytes)} free`}
                  </span>
                </div>
                <div
                  className="settings-storage__track"
                  role="progressbar"
                  aria-valuemin={0}
                  aria-valuemax={100}
                  aria-valuenow={Math.round(Math.min(100, usage.percent_used))}
                  aria-valuetext={usage.limit_bytes
                    ? `${formatBytes(usage.used_bytes)} of ${formatBytes(usage.limit_bytes)} used`
                    : `${formatBytes(usage.used_bytes)} used, no limit`}
                  aria-label="Storage used"
                >
                  <span className="settings-storage__fill settings-storage__fill--library" style={{ width: `${share(usage.library_bytes, usage)}%` }} />
                  <span className="settings-storage__fill settings-storage__fill--pending" style={{ width: `${share(usage.pending_bytes, usage)}%` }} />
                  <span className="settings-storage__fill settings-storage__fill--trash" style={{ width: `${share(usage.trash_bytes, usage)}%` }} />
                </div>
                <ul className="settings-storage__legend">
                  <li>
                    <span className="settings-storage__dot settings-storage__dot--library" aria-hidden="true" />
                    Library
                    <span className="settings-storage__amount">
                      {formatBytes(usage.library_bytes)} · {usage.document_count.toLocaleString()} {usage.document_count === 1 ? "paper" : "papers"}
                    </span>
                  </li>
                  {usage.pending_bytes > 0 && (
                    <li>
                      <span className="settings-storage__dot settings-storage__dot--pending" aria-hidden="true" />
                      Being imported
                      <span className="settings-storage__amount">{formatBytes(usage.pending_bytes)}</span>
                    </li>
                  )}
                  <li>
                    <span className="settings-storage__dot settings-storage__dot--trash" aria-hidden="true" />
                    Trash
                    <span className="settings-storage__amount">{formatBytes(usage.trash_bytes)}</span>
                  </li>
                </ul>
              </div>
              <Row
                label="Empty the trash"
                help={
                  usage.trash_bytes > 0
                    ? `Frees ${formatBytes(usage.trash_bytes)} now. Cannot be undone.`
                    : "The trash is empty."
                }
                control={
                  !confirmEmpty && (
                    <button
                      type="button"
                      className="settings-btn"
                      disabled={usage.trash_bytes <= 0}
                      onClick={() => setConfirmEmpty(true)}
                    >
                      Empty trash
                    </button>
                  )
                }
              >
                {confirmEmpty && (
                  <Confirm
                    confirmLabel="Empty trash"
                    busyLabel="Emptying…"
                    busy={emptying}
                    onConfirm={emptyTrash}
                    onCancel={() => setConfirmEmpty(false)}
                  >
                    Every paper in the trash is purged for good.
                  </Confirm>
                )}
                <FlashFor flash={flash} at="trash" />
              </Row>
            </>
          )}
        </Card>
      </Section>

      <Section title="Sessions">
        <Card>
          <Row
            label="Sign out everywhere"
            help="Ends every session and revokes all keys and links."
            control={
              !confirmRevoke && (
                <button type="button" className="settings-btn" onClick={() => setConfirmRevoke(true)}>
                  Sign out of all devices
                </button>
              )
            }
          >
            {confirmRevoke && (
              <Confirm
                confirmLabel="Sign out everywhere"
                busyLabel="Signing out…"
                busy={revoking}
                onConfirm={revokeEverywhere}
                onCancel={() => setConfirmRevoke(false)}
              >
                You will be signed out here too, and every key stops working
                until you issue a new one.
              </Confirm>
            )}
            <FlashFor flash={flash} at="sessions" />
          </Row>
        </Card>
      </Section>
    </div>
  );
}
