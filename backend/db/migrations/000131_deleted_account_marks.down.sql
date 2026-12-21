ALTER TABLE users DROP COLUMN IF EXISTS carried_ai_spend_month;
ALTER TABLE users DROP COLUMN IF EXISTS carried_ai_spend_micros;
DROP TABLE IF EXISTS deleted_account_marks;
