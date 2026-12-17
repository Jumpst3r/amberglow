-- The waitlist is read oldest first, and a waiting account's place is the
-- number of waiting accounts created before it.
CREATE INDEX IF NOT EXISTS idx_users_waiting ON users (created_at, user_id) WHERE status = 'pending';
