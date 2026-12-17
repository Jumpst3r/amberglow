import { useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { formatBytes, storageLevel, type StorageUsage } from "../../lib/storage";
import { creditsLeft, creditsLevel, creditsPercent, renewalDay, renewalMoment, type AICredits } from "../../lib/aiCredits";
import { emitStorageChanged, useStorageUsage } from "../../hooks/useStorageUsage";
import { useAICredits } from "../../hooks/useAICredits";
import { Card, Confirm, FlashFor, Row, Section } from "./ui";
import { useFlash } from "./useFlash";

/**
 * What the account is using against its limits: storage, and this month's AI
 * credits with when they renew. The sidebar's meter is only two rings and
 * opens this tab; the figures, the breakdown and the explanations live here.
 *
 * Credits are shown as credits only, never as money: what a credit is worth
 * is the operator's business, and the reader needs to know how much is left,
 * what spends it and when it comes back, not what it costs.
 */
export default function UsageTab() {
  const { usage } = useStorageUsage();
  const { credits } = useAICredits();
  return (
    <div className="settings-stack">
      <CreditsSection credits={credits} />
      <StorageSection usage={usage} />
    </div>
  );
}

function Loading() {
  return (
    <div className="settings-storage settings-storage--loading" aria-busy="true">
      <span className="settings-skeleton settings-skeleton--line" />
      <span className="settings-skeleton settings-skeleton--bar" />
      <span className="settings-skeleton settings-skeleton--line settings-skeleton--short" />
    </div>
  );
}

function CreditsSection({ credits }: { credits: AICredits | null }) {
  const limited = !!credits?.limit_credits;
  const moment = renewalMoment(credits?.resets_at);
  const day = renewalDay(credits?.resets_at);

  return (
    <>
      <Section title="AI credits">
        <Card>
          {!credits ? (
            <Loading />
          ) : !limited ? (
            <Row
              label="No monthly limit"
              help="Your account can use AI features without a monthly allowance."
            />
          ) : (
            <>
              <CreditsBar credits={credits} />
              <Row
                label="Renews"
                help={
                  moment
                    ? `${moment.when}, ${moment.inDays === 0 ? "today" : moment.inDays === 1 ? "tomorrow" : `in ${moment.inDays} days`}. Every allowance renews at the start of each month (midnight UTC). Unused credits don't carry over.`
                    : "At the start of each month (midnight UTC). Unused credits don't carry over."
                }
              />
            </>
          )}
        </Card>
      </Section>

      {limited && (
        <Section title="What uses credits">
          <Card>
            <Row
              label="Questions and paper chats"
              help={`Each answer uses some credits. Longer answers, deep research and chatting with a whole paper use more.${credits?.reserve_credits ? ` A question needs up to ${credits.reserve_credits.toLocaleString()} credits free to start; what it doesn't use is not counted.` : ""}`}
            />
            <Row label="Adding papers" help="Reading and indexing a new paper uses a little." />
            <Row label="Discovery" help="Your weekly paper recommendations use a little." />
          </Card>
        </Section>
      )}

      {credits?.exhausted && (
        <Section title="Until they renew">
          <Card>
            <Row
              label="Your library keeps working"
              help={`Reading, notes, collections and exports work as usual. Questions wait until your credits renew${day ? ` on ${day}` : ""}. New papers are still added: any your credits can't cover are marked "Not indexed yet" and join search, chat and summaries once they renew. Discovery keeps its feed, without the AI ranking.`}
            />
          </Card>
        </Section>
      )}
    </>
  );
}

function CreditsBar({ credits }: { credits: AICredits }) {
  const level = creditsLevel(credits);
  const left = creditsLeft(credits);
  const used = credits.used_credits.toLocaleString();
  const limit = credits.limit_credits.toLocaleString();
  return (
    <div className={`settings-storage settings-storage--${level}`}>
      <div className="settings-storage__line">
        <span className="settings-storage__figures">
          <strong>{used}</strong> of {limit} credits used
        </span>
        <span className="settings-storage__free">
          {level === "full" ? (left > 0 ? `${left.toLocaleString()} left: too few for an answer` : "Used up") : `${left.toLocaleString()} left`}
        </span>
      </div>
      <div
        className="settings-storage__track"
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(creditsPercent(credits))}
        aria-valuetext={`${used} of ${limit} AI credits used this month`}
        aria-label="AI credits used this month"
      >
        <span className="settings-storage__fill settings-storage__fill--library" style={{ width: `${creditsPercent(credits)}%` }} />
      </div>
    </div>
  );
}

/** A share of the limit as a bar width, floored so a sliver is still visible.
 *  With no limit (limit_bytes 0) the bar is the breakdown of what is used. */
function share(bytes: number, usage: StorageUsage): number {
  const whole = usage.limit_bytes || usage.used_bytes;
  if (!whole || bytes <= 0) return 0;
  return Math.max(1, Math.min(100, (bytes / whole) * 100));
}

/** The storage breakdown and the one action that recovers space, in the
 *  same card. */
function StorageSection({ usage }: { usage: StorageUsage | null }) {
  const { flash, say } = useFlash();
  const [emptying, setEmptying] = useState(false);
  const [confirmEmpty, setConfirmEmpty] = useState(false);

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

  return (
    <Section
      title="Storage"
      description={usage?.limit_bytes ? "Storage doesn't renew: deleting papers and emptying the trash frees it." : undefined}
    >
      <Card>
        {!usage ? (
          <Loading />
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
  );
}
