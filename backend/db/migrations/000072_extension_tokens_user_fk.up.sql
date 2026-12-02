-- TR-001: extension_tokens had no foreign key to users, so a deleted account
-- could leave live bearer credentials behind. Drop any existing orphans, then
-- make the database enforce what the delete path now also does explicitly.

DELETE FROM extension_tokens t
WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.user_id = t.user_id);

ALTER TABLE extension_tokens
    DROP CONSTRAINT IF EXISTS extension_tokens_user_id_fkey;

ALTER TABLE extension_tokens
    ADD CONSTRAINT extension_tokens_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users (user_id) ON DELETE CASCADE;
