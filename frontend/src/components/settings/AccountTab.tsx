import { useState } from "react";
import { authFetch } from "../../lib/authFetch";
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

/**
 * Who you are signed in as, how, and where else. What the account is using
 * against its limits is on the Usage tab.
 */
export default function AccountTab({ user }: Props) {
  const signInMode = useSignInMode();
  const { flash, say } = useFlash();
  const [revoking, setRevoking] = useState(false);
  const [confirmRevoke, setConfirmRevoke] = useState(false);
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
