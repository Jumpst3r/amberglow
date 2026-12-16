import { useAICredits } from "../../hooks/useAICredits";
import { creditsLeft, creditsLevel, creditsPercent, renewalDay } from "../../lib/aiCredits";
import { Card, Row, Section } from "./ui";

/**
 * This month's AI credits, and what draws on them.
 *
 * Credits are the account's monthly allowance for the work models do on its
 * behalf. They are shown as credits only, never as money: what a credit is
 * worth is the operator's business, and the reader needs to know how much is
 * left and what spends it, not what it costs.
 */
export default function AICreditsTab() {
  const { credits } = useAICredits();
  const day = credits ? renewalDay(credits.resets_at) : null;

  return (
    <div className="settings-stack">
      <Section title="This month">
        <Card>
          {!credits ? (
            <div className="settings-storage settings-storage--loading" aria-busy="true">
              <span className="settings-skeleton settings-skeleton--line" />
              <span className="settings-skeleton settings-skeleton--bar" />
              <span className="settings-skeleton settings-skeleton--line settings-skeleton--short" />
            </div>
          ) : !credits.limit_credits ? (
            <Row
              label="No monthly limit"
              help="Your account can use AI features without a monthly allowance."
            />
          ) : (
            <CreditsBar used={credits.used_credits} limit={credits.limit_credits}
              percent={creditsPercent(credits)} level={creditsLevel(credits)}
              left={creditsLeft(credits)} day={day} />
          )}
        </Card>
      </Section>

      <Section
        title="What uses credits"
        description="Credits renew on the 1st of every month. Unused credits don't carry over."
      >
        <Card>
          <Row label="Questions and paper chats" help={`Each answer uses some credits. Longer answers, deep research and chatting with a whole paper use more.${credits?.reserve_credits ? ` A question needs up to ${credits.reserve_credits.toLocaleString()} credits free to start; what it doesn't use is not counted.` : ""}`} />
          <Row label="Adding papers" help="Reading and indexing a new paper uses a little." />
          <Row label="Discovery" help="Your weekly paper recommendations use a little." />
        </Card>
      </Section>

      {credits?.exhausted && (
        <Section title="When credits run out">
          <Card>
            <Row
              label="Your library stays yours"
              help={`Reading, notes, collections and exports keep working. Questions wait until your credits renew${day ? ` on ${day}` : ""}. New papers are still added: any your credits can't cover are marked "Not indexed yet" and join search, chat and summaries once they renew. Discovery keeps its feed, without the AI ranking.`}
            />
          </Card>
        </Section>
      )}
    </div>
  );
}

function CreditsBar({ used, limit, percent, level, left, day }: {
  used: number;
  limit: number;
  percent: number;
  level: "ok" | "warning" | "full";
  left: number;
  day: string | null;
}) {
  return (
    <div className={`settings-storage settings-storage--${level}`}>
      <div className="settings-storage__line">
        <span className="settings-storage__figures">
          <strong>{used.toLocaleString()}</strong> of {limit.toLocaleString()} credits used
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
        aria-valuenow={Math.round(percent)}
        aria-valuetext={`${used.toLocaleString()} of ${limit.toLocaleString()} AI credits used this month`}
        aria-label="AI credits used this month"
      >
        <span className="settings-storage__fill settings-storage__fill--library" style={{ width: `${percent}%` }} />
      </div>
      {day && <span className="settings-storage__renews">Renews on {day}.</span>}
    </div>
  );
}
