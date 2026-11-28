BEGIN;

-- Where each Discord-originated teobot message was posted, and how widely it was visible at that time.
-- Used to decide which messages may be used as context for a reply posted elsewhere:
--   * visibility = 'public':  visible to everyone in the guild; may be shared within the same guild.
--   * visibility = 'private': visible only to members of scope_channel_id; may be shared only within that channel.
-- DMs have no guild and are always 'private'.
CREATE TABLE discord_message_locations(
    chatgpt_message_id UUID NOT NULL PRIMARY KEY REFERENCES chatgpt_messages(id),
    -- NULL for DMs.
    guild_id TEXT,
    -- The channel (or thread) where the message was posted.
    channel_id TEXT NOT NULL,
    -- The channel that bounds the visibility: the parent channel for public threads (including forum posts),
    -- and the channel itself otherwise (including private threads and DMs).
    scope_channel_id TEXT NOT NULL,
    visibility VARCHAR(16) NOT NULL CHECK (visibility IN ('public', 'private')),

    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_discord_message_locations_guild_id ON discord_message_locations(guild_id);
CREATE INDEX idx_discord_message_locations_scope_channel_id ON discord_message_locations(scope_channel_id);

CREATE TRIGGER update_discord_message_locations_updated_at
    BEFORE UPDATE ON discord_message_locations
    FOR EACH ROW
EXECUTE FUNCTION set_updated_at();

COMMIT;
