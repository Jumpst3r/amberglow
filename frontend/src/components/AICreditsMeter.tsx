import { creditsLeft, creditsLevel, creditsPercent, renewalDay, type AICredits } from "../lib/aiCredits";

interface Props {
  credits: AICredits | null;
}

/**
 * This month's AI credits, under the storage meter at the foot of the
 * sidebar: both are limits on the account, and both matter most just before
 * the thing that spends them, which can start from anywhere.
 *
 * Only for an account with a monthly limit; without one there is nothing to
 * run out of. Settings > AI credits has the longer story.
 */
export default function AICreditsMeter({ credits }: Props) {
  if (!credits || !credits.limit_credits) return null;

  const level = creditsLevel(credits);
  const percent = creditsPercent(credits);
  const day = renewalDay(credits.resets_at);
  // "Used up" when nothing is left; "too few for an answer" when a few
  // credits are, but less than one answer can take.
  const left = creditsLeft(credits);
  const note =
    level === "full"
      ? `${left > 0 ? "Too few left for an answer" : "Used up"}${day ? ` · renew on ${day}` : ""}`
      : `${left.toLocaleString()} left${day ? ` · renew on ${day}` : ""}`;

  return (
    <div className={`storage-meter storage-meter--${level}`}>
      <div className="storage-meter__line">
        <span className="storage-meter__label">AI credits</span>
        <span className="storage-meter__figures">
          {credits.used_credits.toLocaleString()} / {credits.limit_credits.toLocaleString()}
        </span>
      </div>
      <div
        className="storage-meter__track"
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(percent)}
        aria-valuetext={`${credits.used_credits.toLocaleString()} of ${credits.limit_credits.toLocaleString()} AI credits used this month`}
        aria-label="AI credits used this month"
      >
        <div className="storage-meter__fill" style={{ width: `${percent}%` }} />
      </div>
      <span className="storage-meter__note">{note}</span>
    </div>
  );
}
