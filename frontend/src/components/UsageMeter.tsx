import { Link, useLocation } from "react-router-dom";
import { creditsLeft, creditsLevel, creditsPercent, renewalDay, renewalDayShort, type AICredits } from "../lib/aiCredits";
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
  /** The figure on the right: what is used, or what is left. */
  value: string;
  percent: number;
  level: Level;
  /** What a screen reader and the tooltip say about it. */
  detail: string;
}

/**
 * The account's limits at the foot of the sidebar: storage and this month's
 * AI credits, each a label, a figure and a hairline bar, which open
 * Settings > Usage.
 *
 * Neutral until a limit is near: the bar turns amber when it is, and red only
 * when the limit stops something. The reasons are said where they matter (the
 * composer, the upload page); this only shows where the account stands.
 *
 * A limit the account doesn't have isn't shown, and nothing renders until a
 * reading arrives: a bar that grows from zero on every page load would read
 * as a library that was just emptied.
 */
export default function UsageMeter({ usage, credits }: Props) {
  const location = useLocation();
  const items: Item[] = [];

  if (usage && usage.limit_bytes) {
    const level = storageLevel(usage);
    const used = formatBytes(usage.used_bytes);
    const limit = formatBytes(usage.limit_bytes);
    items.push({
      key: "storage",
      label: "Storage",
      value: `${used} / ${limit}`,
      percent: fillPercent(usage),
      level,
      detail: level === "full" ? `Storage full: ${used} of ${limit}` : `Storage: ${used} of ${limit} used`,
    });
  }

  if (credits && credits.limit_credits) {
    const level = creditsLevel(credits);
    const day = renewalDay(credits.resets_at);
    const short = renewalDayShort(credits.resets_at);
    const left = creditsLeft(credits).toLocaleString();
    const renew = day ? `, renew on ${day}` : "";
    items.push({
      key: "ai",
      label: "AI credits",
      value: level === "full" && short ? `Renew ${short}` : `${left} left`,
      percent: creditsPercent(credits),
      level,
      detail: level === "full"
        ? `AI credits: too few left for an answer${renew}`
        : `AI credits: ${left} of ${credits.limit_credits.toLocaleString()} left${renew}`,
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
          <span className="usage-meter__head">
            <span className="usage-meter__label">{i.label}</span>
            <span className="usage-meter__value">{i.value}</span>
          </span>
          <span className="usage-meter__track" aria-hidden="true">
            {/* A sliver stays visible above zero, so "a little used" doesn't
                read as "nothing used". */}
            <span className="usage-meter__fill" style={{ width: `${i.percent > 0 ? Math.max(i.percent, 3) : 0}%` }} />
          </span>
        </span>
      ))}
    </Link>
  );
}
