-- Monthly AI allowance in credits, measured by what the models cost rather
-- than by tokens (an embedding token costs a small fraction of a chat model's
-- output token). One credit is a thousandth of AI_COST_CURRENCY. NULL means
-- the deployment default (USER_MONTHLY_AI_CREDITS), 0 no limit.
-- monthly_token_limit stays, unused, so a rollback finds it as it was.
ALTER TABLE users ADD COLUMN IF NOT EXISTS monthly_ai_credits BIGINT
    CHECK (monthly_ai_credits IS NULL OR monthly_ai_credits >= 0);

-- What model calls in flight may still cost, held against the allowance of
-- the account they are charged to, so that calls running at once cannot pass
-- it together. A hold is deleted when its call ends; expires_at stops one
-- whose process died from counting for ever.
CREATE TABLE IF NOT EXISTS ai_credit_holds (
    id          BIGSERIAL PRIMARY KEY,
    user_id     TEXT NOT NULL,
    cost_micros BIGINT NOT NULL CHECK (cost_micros >= 0),
    expires_at  TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ai_credit_holds_user ON ai_credit_holds (user_id, expires_at);
