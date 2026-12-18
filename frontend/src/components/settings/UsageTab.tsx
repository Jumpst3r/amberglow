import { useState } from "react";
import { authFetch } from "../../lib/authFetch";
import { formatBytes, storageLevel, type StorageUsage } from "../../lib/storage";
import { creditsLeft, creditsLevel, creditsPercent, renewalDay, renewalMoment, type AICredits } from "../../lib/aiCredits";
import { emitStorageChanged, useStorageUsage } from "../../hooks/useStorageUsage";
import { useAICredits } from "../../hooks/useAICredits";
import { Card, Confirm, FlashFor, Row, Section } from "./ui";
import { useFlash } from "./useFlash";

/**
 * What the account is using against its limits: this month's AI credits and
 * when they renew, and storage with the one action that frees it. The
 * sidebar's meter opens this tab.
 *
 * Credits are shown as credits only, never as money: what a credit is worth
 * is the operator's business.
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
  const inDays = moment
    ? moment.inDays === 0 ? "today" : moment.inDays === 1 ? "tomorrow" : `in ${moment.inDays} days`
    : null;

  return (
    <Section
      title="AI credits"
      description={limited ? "Answers use the most; adding papers and weekly picks use a little." : undefined}
    >
      <Card>
        {!credits ? (
          <Loading />
        ) : !limited ? (
          <Row label="No monthly limit" />
        ) : (
          <>
            <CreditsBar credits={credits} />
            {credits.exhausted ? (
              <Row
                label={day ? `Questions are paused until ${day}` : "Questions are paused until the credits renew"}
                help="Reading, notes and imports keep working; new papers are indexed then."
              />
            ) : (
              <Row
                label="Renews"
                help={moment ? `${moment.when}, ${inDays}. Unused credits don't carry over.` : "On the 1st. Unused credits don't carry over."}
              />
            )}
          </>
        )}
      </Card>
    </Section>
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
          <strong>{used}</strong> of {limit} used
        </span>
        <span className="settings-storage__free">
          {level === "full" ? (left > 0 ? `${left.toLocaleString()} left, too few for an answer` : "Used up") : `${left.toLocaleString()} left`}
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
    <Section title="Storage">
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
                <span className="settings-storage__fill settings-storage__fill--data" style={{ width: `${share(usage.data_bytes ?? 0, usage)}%` }} />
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
                <li>
                  <span className="settings-storage__dot settings-storage__dot--data" aria-hidden="true" />
                  Notes &amp; conversations
                  <span className="settings-storage__amount">{formatBytes(usage.data_bytes ?? 0)}</span>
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
            <PapersRow usage={usage} />
            {(usage.trash_bytes > 0 || confirmEmpty || flash?.at === "trash") && (
              <Row
                label="Empty the trash"
                help={usage.trash_bytes > 0 ? `Frees ${formatBytes(usage.trash_bytes)}. Cannot be undone.` : undefined}
                control={
                  !confirmEmpty && usage.trash_bytes > 0 && (
                    <button type="button" className="settings-btn" onClick={() => setConfirmEmpty(true)}>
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
            )}
          </>
        )}
      </Card>
    </Section>
  );
}

/** How many papers the account holds against its cap, and why a paper with
 *  no PDF still takes space. */
function PapersRow({ usage }: { usage: StorageUsage }) {
  const held = usage.document_count + (usage.trash_document_count ?? 0);
  const limit = usage.document_limit ?? 0;
  const perPaper = usage.record_bytes_per_document ?? 0;
  if (!limit && !perPaper) return null;
  const label = limit
    ? `${held.toLocaleString()} of ${limit.toLocaleString()} papers`
    : `${held.toLocaleString()} ${held === 1 ? "paper" : "papers"}`;
  const parts: string[] = [];
  if (perPaper) parts.push(`Each paper counts ${formatBytes(perPaper)} for its record and search index, on top of its PDF.`);
  if (limit) parts.push("Papers in the trash count until it is emptied.");
  return <Row label={label} help={parts.join(" ")} />;
}
