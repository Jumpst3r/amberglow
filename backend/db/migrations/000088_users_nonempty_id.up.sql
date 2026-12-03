-- An account row with an empty user_id cannot be signed in to (an identity
-- lookup that finds nothing also returns ""), and the admin console cannot act
-- on it: /api/admin/users//reject has no id segment to route. Remove any such
-- row (its identities, outbox and feed rows cascade) and its stray in-app
-- notifications, then forbid it.
DELETE FROM user_notifications WHERE user_id = '';
DELETE FROM users WHERE user_id = '';

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_user_id_not_empty;
ALTER TABLE users ADD CONSTRAINT users_user_id_not_empty CHECK (user_id <> '');
