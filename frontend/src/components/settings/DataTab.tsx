import { useEffect, useId, useRef, useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { resetSyncedPrefs } from "../../lib/uiPrefs";
import { clearListCache } from "../../lib/listCache";
import { Card, Disclosure, FlashFor, Row, Section, Status, Switch } from "./ui";
import { useFlash } from "./useFlash";

interface Props {
  /** The address the delete confirmation asks for. */
  userEmail: string;
  /** Only admin accounts are traced to LangSmith, so only they see the
   *  logging switch, and only where the server traces at all. */
  isAdmin: boolean;
}

/**
 * What you can take with you, what is logged, what you can put back, and how
 * to leave.
 *
 * Closing an account loses the library unless it was exported first, so the
 * export sits at the top and again inside the delete flow. Each action reports
 * next to its own button.
 */
export default function DataTab({ userEmail, isAdmin }: Props) {
  const { flash, say, clear } = useFlash();
  const consentId = useId();
  // null until the stored answer arrives — the toggle must not show "off" and
  // then flip to "on" under the reader, nor "on" before the server said so.
  const [traceConsent, setTraceConsent] = useState<boolean | null>(null);
  // Whether this server traces at all. The switch stays out until the server
  // says yes: without a tracer it would record a choice that does nothing.
  const [tracing, setTracing] = useState(false);
  const [savingConsent, setSavingConsent] = useState(false);
  const [restoringBootstrap, setRestoringBootstrap] = useState(false);
  const [resetting, setResetting] = useState(false);

  const [showDelete, setShowDelete] = useState(false);
  const [confirmText, setConfirmText] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [exportedBeforeDelete, setExportedBeforeDelete] = useState(false);
  const confirmRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (showDelete) confirmRef.current?.focus();
  }, [showDelete]);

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
      say(
        "consent",
        "ok",
        next
          ? "Debug logging is on: your requests now produce full traces."
          : "Debug logging is off: traces no longer include your content.",
      );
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
    say(
      "export",
      "ok",
      format === "json"
        ? "Your export is downloading."
        : "Your export is downloading. With your PDFs included a large library can take a few minutes.",
    );
  };

  const restoreBootstrap = async () => {
    setRestoringBootstrap(true);
    clear();
    try {
      const res = await authFetch("/api/user/preferences/tour-dismissed", {
        method: "DELETE",
        credentials: "include",
      });
      if (!res.ok) throw new Error("Could not restore the getting-started panel.");
      say("tour", "ok", "It will show again next time you open the library.");
    } catch (e) {
      say("tour", "error", e instanceof Error ? e.message : "Could not restore the getting-started panel.");
    } finally {
      setRestoringBootstrap(false);
    }
  };

  const resetAppearance = async () => {
    setResetting(true);
    clear();
    await resetSyncedPrefs();
    setResetting(false);
    say("appearance", "ok", "Back to the defaults.");
  };

  const deleteAccount = async () => {
    setDeleting(true);
    setDeleteError(null);
    try {
      const res = await authFetch("/api/user/account", {
        method: "DELETE",
        credentials: "include",
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        setDeleteError(
          (data as { error?: string }).error ?? "Failed to delete account. Please try again.",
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
      // Redirect to logout to clear the auth cookie, once the lists kept
      // between visits are gone too.
      await clearListCache();
      window.location.href = "/api/auth/logout";
    } catch {
      setDeleteError("Network error. Please try again.");
      setDeleting(false);
    }
  };

  const confirmMatches = confirmText.trim() === userEmail;
  const confirmMismatch = confirmText.trim().length > 0 && !confirmMatches;

  const cancelDelete = () => {
    setShowDelete(false);
    setConfirmText("");
    setDeleteError(null);
  };

  return (
    <div className="settings-stack">
      <Section title="Your data">
        <Card>
          <Row
            label="Export your library"
            help="A .zip with your PDFs, notes, highlights, collections, tags and chats. Zotero can import it, and so can Amberglow."
            control={
              <button type="button" className="settings-btn" onClick={() => download()}>
                Download export
              </button>
            }
          >
            <FlashFor flash={flash} at="export" />
            <Disclosure summary="What is in it, and how to import it">
              <p>
                The archive holds a Zotero RDF file with your papers&rsquo; metadata, collections, tags, notes and
                citation keys, your PDFs beside it, and <code>amberglow.json</code> with everything else: your
                highlights as data, your conversations and your profile. Each paper you highlighted also gets a
                &ldquo;Highlights&rdquo; note, so you can read them in Zotero.
              </p>
              <p>
                <strong>Zotero:</strong> unzip it, then choose File &rarr; Import and pick{" "}
                <code>amberglow-library.rdf</code>. <strong>Amberglow:</strong> upload the .zip as it is under Import
                &rarr; Zotero; your highlights come back too.
              </p>
              <p>
                Only need the data?{" "}
                <button type="button" className="settings-text-btn" onClick={() => download("json")}>
                  Download it as JSON, without PDFs
                </button>
                .
              </p>
            </Disclosure>
          </Row>
        </Card>
      </Section>

      {isAdmin && tracing && (
      <Section title="Logging">
        <Card>
          <Row
            label="Debug logging"
            labelId={consentId}
            help="Sends full request traces so bad answers can be investigated. Off by default."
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
            <Disclosure summary="What is logged, and where it goes">
              <p>
                Only admin accounts are traced, and only requests that touch
                no other account&rsquo;s library. Every such answer is traced so its cost, timing and failures can be
                investigated. Those traces carry no content: not your questions,
                not the answers, not a line of your papers. Turning on debug
                logging makes every one of your requests produce a full trace,
                with that content and the retrieved passages included, which
                helps when you are reporting a bad answer and it cannot be
                reproduced without seeing it.
              </p>
              <p>
                The traces go to LangSmith, an observability service outside
                this application. Your answer is built from your papers and from
                any shared library you are reading, so content is only ever
                included when every account involved has turned this on.
              </p>
              <p>
                You can turn it back off at any time; traces already sent are
                not recalled.
              </p>
            </Disclosure>
          </Row>
        </Card>
      </Section>
      )}

      <Section title="Start over" description="Neither of these touches your papers.">
        <Card>
          <Row
            label="Getting-started panel"
            help="Bring back the first steps shown in a new library."
            control={
              <button type="button" className="settings-btn" onClick={restoreBootstrap} disabled={restoringBootstrap}>
                {restoringBootstrap ? "Restoring…" : "Show again"}
              </button>
            }
          >
            <FlashFor flash={flash} at="tour" />
          </Row>
          <Row
            label="Appearance settings"
            help="Theme, answer text, highlight defaults and row density, back to how they started."
            control={
              <button type="button" className="settings-btn" onClick={resetAppearance} disabled={resetting}>
                {resetting ? "Resetting…" : "Reset"}
              </button>
            }
          >
            <FlashFor flash={flash} at="appearance" />
          </Row>
        </Card>
      </Section>

      <Section title="Delete account" danger>
        <Card>
          <Row
            label="Delete your account"
            help="Removes all your data. Cannot be undone."
            control={
              !showDelete && (
                <button type="button" className="settings-btn settings-btn--danger-outline" onClick={() => setShowDelete(true)}>
                  Delete account…
                </button>
              )
            }
          >
            {showDelete && (
              <div className="settings-delete">
                {!exportedBeforeDelete && (
                  <div className="settings-delete__export">
                    <p>Download your library first. Afterwards there is no copy.</p>
                    <button type="button" className="settings-btn" onClick={() => download()}>
                      Download export
                    </button>
                  </div>
                )}

                <label className="settings-delete__label" htmlFor="settings-delete-input">
                  Type <code>{userEmail}</code> to confirm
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
                  placeholder={userEmail}
                  disabled={deleting}
                  aria-invalid={confirmMismatch}
                  aria-describedby="settings-delete-hint"
                  autoComplete="off"
                  spellCheck={false}
                />
                <p id="settings-delete-hint" className="settings-delete__hint">
                  {confirmMismatch
                    ? "That isn’t the address this account signs in with."
                    : "The delete button turns on once it matches."}
                </p>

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
    </div>
  );
}
