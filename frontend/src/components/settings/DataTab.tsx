import { useEffect, useId, useRef, useState } from "react";
import { Link, useLocation } from "react-router-dom";
import { authFetch } from "../../lib/authFetch";
import { signOut } from "../../lib/signOut";
import { legalLinks } from "../../legalLinks";
import { overlayLinkState } from "../../lib/overlayRoutes";
import AutoDeleteConversations from "./AutoDeleteConversations";
import MetadataLookups from "./MetadataLookups";
import PublicLinksSection from "./PublicLinksSection";
import { confirmsDelete, deleteConfirmation } from "./accountLabel";
import type { SettingsUser } from "./SettingsPage";
import { Card, Disclosure, FlashFor, Row, Section, Status, Switch } from "./ui";
import { useFlash } from "./useFlash";
import { useReveal } from "./useReveal";

interface Props {
  user: SettingsUser;
}

/**
 * What leaves the account and who can see it, then what you can take with
 * you, and how to leave.
 *
 * Closing an account loses the library unless it was exported first, so the
 * export sits above the delete flow and again inside it. Each action reports
 * next to its own button.
 */
export default function DataTab({ user }: Props) {
  // Only admin accounts are traced to LangSmith, so only they see the
  // logging switch, and only where the server traces at all.
  const isAdmin = user.role === "admin";
  const { flash, say, clear } = useFlash();
  const consentId = useId();
  // null until the stored answer arrives — the toggle must not show "off" and
  // then flip to "on" under the reader, nor "on" before the server said so.
  const [traceConsent, setTraceConsent] = useState<boolean | null>(null);
  // Whether this server traces at all. The switch stays out until the server
  // says yes: without a tracer it would record a choice that does nothing.
  const [tracing, setTracing] = useState(false);
  const [savingConsent, setSavingConsent] = useState(false);

  const [showDelete, setShowDelete] = useState(false);
  const [confirmText, setConfirmText] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [exportedBeforeDelete, setExportedBeforeDelete] = useState(false);
  const confirmRef = useRef<HTMLInputElement>(null);
  const deleteRef = useRef<HTMLDivElement>(null);

  useReveal(deleteRef, confirmRef, showDelete);

  useEffect(() => {
    if (!isAdmin) return;
    authFetch("/api/user/preferences/trace-content", { credentials: "include" })
      .then((r) => (r.ok ? r.json() : null))
      .then((data) => {
        setTraceConsent(data ? Boolean(data.consent) : false);
        setTracing(Boolean(data?.tracing));
      })
      .catch(() => setTraceConsent(false));
  }, [isAdmin]);

  const setConsent = async (next: boolean) => {
    setSavingConsent(true);
    clear();
    try {
      const res = await authFetch("/api/user/preferences/trace-content", {
        method: "PUT",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ consent: next }),
      });
      if (!res.ok) throw new Error("Could not save that. Please try again.");
      const data = await res.json();
      setTraceConsent(Boolean(data.consent));
      say("consent", "ok", next ? "Full traces are on." : "Full traces are off.");
    } catch (e) {
      say("consent", "error", e instanceof Error ? e.message : "Could not save that.");
    } finally {
      setSavingConsent(false);
    }
  };

  // A plain navigation rather than fetch().blob(): with the PDFs included the
  // archive can run to gigabytes, which the browser should stream to disk as
  // it arrives instead of holding in memory until the last byte. The session
  // cookie authenticates it, and the server names the file.
  const download = (format: "zip" | "json" = "zip") => {
    clear();
    const a = document.createElement("a");
    a.href = format === "json" ? "/api/user/export?format=json" : "/api/user/export";
    a.download = "";
    document.body.appendChild(a);
    a.click();
    a.remove();
    setExportedBeforeDelete(true);
    say("export", "ok", format === "json" ? "Downloading." : "Downloading. A large library takes a few minutes.");
  };

  const deleteAccount = async () => {
    setDeleting(true);
    setDeleteError(null);
    try {
      const res = await authFetch("/api/user/account", {
        method: "DELETE",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        // The server checks it names this account before deleting anything.
        body: JSON.stringify({ confirm: confirmText.trim() }),
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        setDeleteError(
          (data as { error?: string }).error ?? "Your account couldn't be deleted. Please try again.",
        );
        setDeleting(false);
        return;
      }
      // Account deleted. Forget everything this browser remembered about it —
      // nudge snoozes, hints already seen, layout — so signing in again with
      // the same identity starts exactly like a first sign-in. Cookie consent
      // belongs to the browser, not the account, so it stays.
      try {
        for (const store of [window.localStorage, window.sessionStorage]) {
          for (const key of Object.keys(store)) {
            if (key !== "cookie-consent") store.removeItem(key);
          }
        }
      } catch {
        // Storage can be unavailable (private mode); nothing to clear then.
      }
      // Sign out to clear the auth cookie, once the lists kept between
      // visits are gone too.
      await signOut();
    } catch {
      setDeleteError("Network error. Please try again.");
      setDeleting(false);
    }
  };

  const confirmAs = deleteConfirmation(user);
  const confirmMatches = confirmsDelete(user, confirmText);
  const confirmMismatch = confirmText.trim().length > 0 && !confirmMatches;

  const cancelDelete = () => {
    setShowDelete(false);
    setConfirmText("");
    setDeleteError(null);
  };

  return (
    <div className="settings-stack">
      <MetadataLookups />

      <PublicLinksSection />

      <AutoDeleteConversations />

      {isAdmin && tracing && (
      <Section title="Logging">
        <Card>
          <Row
            label="Debug logging"
            labelId={consentId}
            help="Full traces of your requests, to investigate bad answers."
            control={
              <Switch
                checked={traceConsent ?? false}
                labelledBy={consentId}
                disabled={traceConsent === null || savingConsent}
                onChange={(next) => void setConsent(next)}
              />
            }
          >
            <FlashFor flash={flash} at="consent" />
            <Disclosure summary="What is sent">
              <p>
                Admin requests are always traced to LangSmith without their content. With this on, traces
                include your questions, answers and the passages used. Content from another account&rsquo;s
                library is included only if that account turned this on too. Traces already sent stay.
              </p>
            </Disclosure>
          </Row>
        </Card>
      </Section>
      )}

      <Section title="Your data">
        <Card>
          <Row
            label="Export your library"
            help="PDFs, notes, highlights, collections and chats, as a .zip that Zotero opens."
            control={
              <button type="button" className="settings-btn" onClick={() => download()}>
                Download
              </button>
            }
          >
            <FlashFor flash={flash} at="export" />
            <Disclosure summary="How to import it">
              <p>
                <strong>Zotero:</strong> unzip it, then File &rarr; Import <code>amberglow-library.rdf</code>.
              </p>
              <p>
                <strong>Amberglow:</strong> open Add papers, choose <em>Import from Zotero or BibTeX</em>, and add the .zip. Highlights come with it.
              </p>
              <p>
                <button type="button" className="settings-text-btn" onClick={() => download("json")}>
                  Download as JSON, without PDFs
                </button>
              </p>
            </Disclosure>
          </Row>
        </Card>
      </Section>

      <Section title="Delete account" danger>
        <Card>
          <Row
            label="Delete everything"
            help="Your papers, notes, chats and sign-in. Cannot be undone."
            control={
              !showDelete && (
                <button type="button" className="settings-btn settings-btn--danger-outline" onClick={() => setShowDelete(true)}>
                  Delete account…
                </button>
              )
            }
          >
            {showDelete && (
              <div className="settings-delete" ref={deleteRef}>
                {!exportedBeforeDelete && (
                  <div className="settings-delete__export">
                    <p>Download your library first. Afterwards there is no copy.</p>
                    <button type="button" className="settings-btn" onClick={() => download()}>
                      Download export
                    </button>
                  </div>
                )}

                <label className="settings-delete__label" htmlFor="settings-delete-input">
                  Type <code>{confirmAs}</code> to confirm
                </label>
                <input
                  ref={confirmRef}
                  id="settings-delete-input"
                  className="settings-input"
                  type="text"
                  value={confirmText}
                  onChange={(e) => setConfirmText(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && confirmMatches && !deleting) deleteAccount();
                    // Escape belongs to this flow while it is open, so it backs out
                    // of the deletion rather than closing Settings underneath it.
                    if (e.key === "Escape") {
                      e.stopPropagation();
                      cancelDelete();
                    }
                  }}
                  placeholder={confirmAs}
                  disabled={deleting}
                  aria-invalid={confirmMismatch}
                  aria-describedby={confirmMismatch ? "settings-delete-hint" : undefined}
                  autoComplete="off"
                  spellCheck={false}
                />
                {confirmMismatch && (
                  <p id="settings-delete-hint" className="settings-delete__hint">
                    That doesn’t match. Type {confirmAs}.
                  </p>
                )}

                {deleteError && <Status tone="error">{deleteError}</Status>}

                <div className="settings-actions">
                  <button type="button" className="settings-btn" onClick={cancelDelete} disabled={deleting}>
                    Cancel
                  </button>
                  <button
                    type="button"
                    className="settings-btn settings-btn--danger"
                    onClick={deleteAccount}
                    disabled={!confirmMatches || deleting}
                  >
                    {deleting ? "Deleting…" : "Permanently delete"}
                  </button>
                </div>
              </div>
            )}
          </Row>
        </Card>
      </Section>

      <LegalFooter />
    </div>
  );
}

/** The deployment's privacy policy and terms, when it has them. A path opens
 *  as an overlay in place of Settings (see overlayLinkState); a URL opens in a
 *  new tab. */
function LegalFooter() {
  const location = useLocation();
  const entries = [
    { label: "Privacy policy", href: legalLinks.privacy },
    { label: "Terms of use", href: legalLinks.terms },
  ].filter((e): e is { label: string; href: string } => !!e.href);
  if (entries.length === 0) return null;
  return (
    <p className="settings-legal">
      {entries.map((e) =>
        e.href.startsWith("/") ? (
          <Link key={e.label} to={e.href} state={overlayLinkState(location)} replace>{e.label}</Link>
        ) : (
          <a key={e.label} href={e.href} target="_blank" rel="noopener noreferrer">{e.label}</a>
        ),
      )}
    </p>
  );
}
