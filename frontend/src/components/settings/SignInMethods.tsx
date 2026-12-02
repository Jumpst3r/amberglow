import { useCallback, useEffect, useId, useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { authFetch } from "../../lib/authFetch";
import ProviderIcon from "../ProviderIcon";
import { PROVIDER_LABEL, isSignInProvider, providerLoginUrl, type SignInProvider } from "../../lib/signIn";
import { Card, Confirm, FlashFor, Row, Section, Status, Switch } from "./ui";
import { useFlash } from "./useFlash";
import DigestSettings from "./DigestSettings";

interface Identity {
  provider: SignInProvider;
  login: string;
  email: string;
  email_verified: boolean;
  linked_at: string;
}

interface AccountEmail {
  email: string;
  email_verified: boolean;
  email_source: string;
  notify_opt_in: boolean;
}

interface IdentitiesResponse {
  identities: Identity[];
  available_providers: SignInProvider[];
  account_email: AccountEmail;
  verified_emails: string[];
}

/** What the server's redirect after a connect flow means, in words. */
const LINK_MESSAGES: Record<string, string> = {
  identity_in_use: "That account already signs in to a different Amberglow account. Sign in with it and delete that account first if you want to move it here.",
  provider_already_linked: "This account already has one of those connected. Disconnect it first to connect a different one.",
  session: "The connection could not be confirmed in this browser. Please try again.",
  cancelled: "Connecting was cancelled. Nothing changed.",
  provider: "The sign-in provider did not complete the connection. Please try again.",
};

/**
 * The account's sign-in methods (connect / disconnect) and the address the
 * account's notifications go to.
 */
export default function SignInMethods() {
  const location = useLocation();
  const navigate = useNavigate();
  const [data, setData] = useState<IdentitiesResponse | null>(null);
  const [loadError, setLoadError] = useState(false);
  const [notice, setNotice] = useState<{ kind: "ok" | "error"; text: string } | null>(null);
  const [confirmUnlink, setConfirmUnlink] = useState<SignInProvider | null>(null);
  const [busy, setBusy] = useState(false);
  const [savingEmail, setSavingEmail] = useState(false);
  const { flash, say, clear } = useFlash();
  const emailId = useId();
  const optInId = useId();

  const load = useCallback(async () => {
    try {
      const res = await authFetch("/api/auth/identities", { credentials: "include" });
      if (!res.ok) throw new Error(String(res.status));
      const body = (await res.json()) as IdentitiesResponse;
      body.identities = (body.identities ?? []).filter((i) => isSignInProvider(i.provider));
      body.available_providers = (body.available_providers ?? []).filter(isSignInProvider);
      setData(body);
      setLoadError(false);
    } catch {
      setLoadError(true);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  // The connect flow comes back to /settings/account?linked=… or ?link_error=….
  // Show what happened once, then drop the parameter from the address.
  useEffect(() => {
    const params = new URLSearchParams(location.search);
    const linked = params.get("linked");
    const linkError = params.get("link_error");
    if (!linked && !linkError) return;
    if (linked && isSignInProvider(linked)) {
      setNotice({ kind: "ok", text: `${PROVIDER_LABEL[linked]} is connected. You can sign in with it from now on.` });
    } else if (linkError) {
      setNotice({ kind: "error", text: LINK_MESSAGES[linkError] ?? LINK_MESSAGES.provider });
    }
    params.delete("linked");
    params.delete("link_error");
    const rest = params.toString();
    navigate(`${location.pathname}${rest ? `?${rest}` : ""}`, { replace: true, state: location.state });
  }, [location.search, location.pathname, location.state, navigate]);

  const unlink = async (provider: SignInProvider) => {
    setBusy(true);
    setNotice(null);
    try {
      const res = await authFetch(`/api/auth/identities/${provider}`, { method: "DELETE", credentials: "include" });
      if (!res.ok) {
        const body = await res.json().catch(() => null);
        setNotice({ kind: "error", text: body?.error ?? "Could not disconnect. Please try again." });
      } else {
        setNotice({ kind: "ok", text: `${PROVIDER_LABEL[provider]} is disconnected.` });
        await load();
      }
    } catch {
      setNotice({ kind: "error", text: "Network error. Please try again." });
    } finally {
      setBusy(false);
      setConfirmUnlink(null);
    }
  };

  /**
   * Saves the address and the opt-in together, as soon as either changes.
   *
   * They used to wait for a Save button — the only two controls in Settings
   * that did, beside switches that take effect when touched. The change shows
   * at once and is put back if the server refuses it.
   */
  const saveEmail = async (email: string, optIn: boolean) => {
    if (!data) return;
    const previous = data.account_email;
    setData({ ...data, account_email: { ...previous, email, notify_opt_in: optIn } });
    setSavingEmail(true);
    clear();
    try {
      const res = await authFetch("/api/auth/account-email", {
        method: "PUT",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email, notify_opt_in: optIn }),
      });
      if (!res.ok) {
        const body = await res.json().catch(() => null);
        setData((d) => (d ? { ...d, account_email: previous } : d));
        say("email", "error", body?.error ?? "Could not save. Please try again.");
        return;
      }
      const acct = (await res.json()) as AccountEmail;
      setData((d) => (d ? { ...d, account_email: acct } : d));
      say("email", "ok", "Saved.");
    } catch {
      setData((d) => (d ? { ...d, account_email: previous } : d));
      say("email", "error", "Network error. Please try again.");
    } finally {
      setSavingEmail(false);
    }
  };

  if (loadError) {
    return (
      <Section title="Sign-in methods">
        <Card padded>
          <Status tone="error">Could not load your sign-in methods.</Status>
          <div className="settings-actions">
            <button type="button" className="settings-btn" onClick={() => void load()}>Try again</button>
          </div>
        </Card>
      </Section>
    );
  }
  if (!data) {
    return (
      <Section title="Sign-in methods">
        <Card padded>
          <div className="settings-skeleton-rows" aria-busy="true">
            <span className="settings-skeleton settings-skeleton--line" />
            <span className="settings-skeleton settings-skeleton--line settings-skeleton--short" />
          </div>
        </Card>
      </Section>
    );
  }

  const byProvider = new Map(data.identities.map((i) => [i.provider, i]));
  const providers = Array.from(new Set<SignInProvider>([...data.available_providers, ...data.identities.map((i) => i.provider)]));
  const onlyOne = data.identities.length <= 1;
  const acct = data.account_email;
  const email = acct.email ?? "";

  return (
    <>
      <Section
        title="Sign-in methods"
        description="Connect more than one so you can still get in if you lose access to one of them."
      >
        {notice && <Status tone={notice.kind}>{notice.text}</Status>}
        <Card>
          {providers.map((p) => {
            const ident = byProvider.get(p);
            const available = data.available_providers.includes(p);
            const handle = ident ? (ident.provider === "github" ? `@${ident.login}` : ident.login || ident.email) : "";
            return (
              <Row
                key={p}
                icon={<ProviderIcon provider={p} size={18} />}
                label={
                  <>
                    {PROVIDER_LABEL[p]}
                    {ident && <span className="settings-badge settings-badge--ok">Connected</span>}
                  </>
                }
                help={
                  ident
                    ? onlyOne ? `${handle} · your only way in, so it can’t be disconnected` : handle
                    : "Not connected"
                }
                control={
                  ident ? (
                    !onlyOne && confirmUnlink !== p && (
                      <button type="button" className="settings-btn" disabled={busy} onClick={() => setConfirmUnlink(p)}>
                        Disconnect
                      </button>
                    )
                  ) : available ? (
                    <a className="settings-btn" href={providerLoginUrl(p, { link: true })}>
                      Connect
                    </a>
                  ) : null
                }
              >
                {confirmUnlink === p && (
                  <Confirm
                    confirmLabel={`Disconnect ${PROVIDER_LABEL[p]}`}
                    busyLabel="Disconnecting…"
                    busy={busy}
                    onConfirm={() => void unlink(p)}
                    onCancel={() => setConfirmUnlink(null)}
                  >
                    You will no longer be able to sign in with {PROVIDER_LABEL[p]}. Your library is not affected.
                  </Confirm>
                )}
              </Row>
            );
          })}
        </Card>
      </Section>

      <Section
        title="Email"
        description={
          data.verified_emails.length === 0
            ? undefined
            : "Pick from your verified addresses."
        }
      >
        <Card>
          {data.verified_emails.length === 0 ? (
            <Row
              label="No verified address yet"
              help="Connect Google, or verify an address on your GitHub account and sign in again."
            />
          ) : (
            <>
              <Row
                label="Notification address"
                htmlFor={emailId}
                control={
                  <select
                    id={emailId}
                    className="settings-select"
                    value={email}
                    disabled={savingEmail}
                    onChange={(e) => void saveEmail(e.target.value, e.target.value === "" ? false : acct.notify_opt_in)}
                  >
                    {!data.verified_emails.includes(email) && email !== "" && (
                      <option value={email}>{email}</option>
                    )}
                    {data.verified_emails.map((e) => (
                      <option key={e} value={e}>{e}</option>
                    ))}
                    <option value="">None</option>
                  </select>
                }
              />
              <Row
                label="Email me about my account"
                labelId={optInId}
                help={
                  email === ""
                    ? "Choose an address above to turn this on."
                    : "Budget warnings and similar notices. Off by default."
                }
                control={
                  <Switch
                    checked={email !== "" && acct.notify_opt_in}
                    labelledBy={optInId}
                    disabled={savingEmail || email === ""}
                    onChange={(next) => void saveEmail(email, next)}
                  />
                }
              >
                <FlashFor flash={flash} at="email" />
              </Row>
              <DigestSettings emailReady={email !== "" && acct.notify_opt_in} />
            </>
          )}
        </Card>
      </Section>
    </>
  );
}
