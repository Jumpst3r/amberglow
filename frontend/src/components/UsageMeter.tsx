import { Link, useLocation } from "react-router-dom";
import { creditsLeft, creditsLevel, creditsPercent, renewalDay, type AICredits } from "../lib/aiCredits";
import { fillPercent, formatBytes, storageLevel, type StorageUsage } from "../lib/storage";
import { overlayLinkState } from "../lib/overlayRoutes";

type Level = "ok" | "warning" | "full";

interface Props {
  usage: StorageUsage | null;
  credits: AICredits | null;
}

interface Item {
  key: string;
  label: string;
  percent: number;
  level: Level;
  /** What a screen reader and the tooltip say about it. */
  detail: string;
}

/**
 * The account's limits at the foot of the sidebar: a ring and a percentage
 * for storage and for this month's AI credits, on one line, which opens
 * Settings > Usage for the figures and when they renew.
 *
 * It stays quiet on purpose. The state is in the ring's colour and the
 * number; the words belong where they are needed: the composer says why it
 * can't ask, the upload page why a paper wasn't indexed, and the Usage tab
 * the rest.
 *
 * A limit the account doesn't have isn't shown, and nothing renders until a
 * reading arrives: a ring that sweeps up from zero on every page load would
 * read as a library that was just emptied.
 */
export default function UsageMeter({ usage, credits }: Props) {
  const location = useLocation();
  const items: Item[] = [];

  if (usage && usage.limit_bytes) {
    const level = storageLevel(usage);
    items.push({
      key: "storage",
      label: "Storage",
      percent: fillPercent(usage),
      level,
      detail: level === "full"
        ? `Storage full: ${formatBytes(usage.used_bytes)} of ${formatBytes(usage.limit_bytes)}`
        : `Storage: ${formatBytes(usage.used_bytes)} of ${formatBytes(usage.limit_bytes)} used`,
    });
  }

  if (credits && credits.limit_credits) {
    const level = creditsLevel(credits);
    const day = renewalDay(credits.resets_at);
    const renew = day ? `, renew on ${day}` : "";
    items.push({
      key: "ai",
      label: "AI credits",
      percent: creditsPercent(credits),
      level,
      detail: level === "full"
        ? `AI credits: too few left for an answer${renew}`
        : `AI credits: ${creditsLeft(credits).toLocaleString()} of ${credits.limit_credits.toLocaleString()} left${renew}`,
    });
  }

  if (items.length === 0) return null;

  const summary = items.map((i) => i.detail).join(". ");
  return (
    <Link
      className="usage-meter"
      to="/settings/usage"
      state={overlayLinkState(location)}
      title={`${summary}.`}
      aria-label={`${summary}. Open usage settings.`}
    >
      {items.map((i) => (
        <span key={i.key} className={`usage-meter__item usage-meter__item--${i.level}`}>
          <Ring percent={i.percent} />
          <span className="usage-meter__label">{i.label}</span>
          <span className="usage-meter__value">{Math.round(i.percent)}%</span>
        </span>
      ))}
    </Link>
  );
}

// r = 4.75 in a 12px box leaves room for the 1.75px stroke.
const RADIUS = 4.75;
const CIRCUMFERENCE = 2 * Math.PI * RADIUS;

function Ring({ percent }: { percent: number }) {
  // A sliver stays visible above zero so "a little used" doesn't read as
  // "nothing used".
  const shown = percent > 0 ? Math.max(percent, 5) : 0;
  return (
    <svg className="usage-meter__ring" viewBox="0 0 12 12" aria-hidden="true">
      <circle className="usage-meter__ring-track" cx="6" cy="6" r={RADIUS} />
      <circle
        className="usage-meter__ring-fill"
        cx="6"
        cy="6"
        r={RADIUS}
        strokeDasharray={CIRCUMFERENCE}
        strokeDashoffset={CIRCUMFERENCE * (1 - shown / 100)}
      />
    </svg>
  );
}
