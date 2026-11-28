BEGIN;

-- NOTE: The user_id backfill done in the up migration is not reverted.
DROP INDEX IF EXISTS idx_chatgpt_messages_user_id_timestamp;
ALTER TABLE chatgpt_messages DROP COLUMN IF EXISTS channel_type;
DROP TABLE IF EXISTS discord_message_mappings;
DROP TABLE IF EXISTS discord_user_mappings;
DROP INDEX IF EXISTS idx_mastodon_user_mappings_user_id;

COMMIT;
