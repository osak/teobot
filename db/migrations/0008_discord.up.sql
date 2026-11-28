BEGIN;

-- Discord accounts are mapped to teobot users independently of Mastodon accounts.
-- A user can later be merged with another one (see `teobot merge-users`), in which case
-- both mapping rows point to the same users.id.
CREATE TABLE discord_user_mappings(
    discord_user_id TEXT NOT NULL UNIQUE,
    user_id UUID NOT NULL REFERENCES users(id),

    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_discord_user_mappings_user_id ON discord_user_mappings(user_id);
CREATE INDEX IF NOT EXISTS idx_mastodon_user_mappings_user_id ON mastodon_user_mappings(user_id);

CREATE TRIGGER update_discord_user_mappings_updated_at
    BEFORE UPDATE ON discord_user_mappings
    FOR EACH ROW
EXECUTE FUNCTION set_updated_at();

-- A single teobot message may be posted as multiple Discord messages (when it is split),
-- so the association is kept in a separate table rather than in chatgpt_messages.
CREATE TABLE discord_message_mappings(
    discord_message_id TEXT NOT NULL PRIMARY KEY,
    discord_channel_id TEXT NOT NULL,
    chatgpt_message_id UUID NOT NULL REFERENCES chatgpt_messages(id),

    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_discord_message_mappings_chatgpt_message_id ON discord_message_mappings(chatgpt_message_id);

CREATE TRIGGER update_discord_message_mappings_updated_at
    BEFORE UPDATE ON discord_message_mappings
    FOR EACH ROW
EXECUTE FUNCTION set_updated_at();

-- Which platform the message came from. Existing rows are all from Mastodon.
ALTER TABLE chatgpt_messages
    ADD COLUMN channel_type VARCHAR(32) NOT NULL DEFAULT 'mastodon';

-- Per-user history is now looked up by user_id instead of user_name, because user_name is
-- only unique within a platform and is not affected by user merges.
CREATE INDEX IF NOT EXISTS idx_chatgpt_messages_user_id_timestamp ON chatgpt_messages (user_id, timestamp);

-- Backfill: messages created after 0006 were saved without user_id, and Mastodon accounts first seen
-- after 0006 may not have a mapping. Create the missing users / mappings and fill user_id.
WITH missing AS (
    SELECT DISTINCT CASE WHEN m.user_name = '' THEN 'teobot' ELSE m.user_name END AS acct
    FROM chatgpt_messages AS m
    WHERE NOT EXISTS (
        SELECT 1 FROM mastodon_user_mappings AS mum
        WHERE mum.mastodon_account_id = CASE WHEN m.user_name = '' THEN 'teobot' ELSE m.user_name END
    )
), new_users AS (
    INSERT INTO users (id, name)
    SELECT gen_random_uuid(), acct FROM missing
    RETURNING id, name
)
INSERT INTO mastodon_user_mappings (mastodon_account_id, user_id)
SELECT name, id FROM new_users;

UPDATE chatgpt_messages SET user_id = mum.user_id
FROM mastodon_user_mappings AS mum
WHERE chatgpt_messages.user_id IS NULL
AND mum.mastodon_account_id = CASE
    WHEN chatgpt_messages.user_name = '' THEN 'teobot'
    ELSE chatgpt_messages.user_name
END;

COMMIT;
