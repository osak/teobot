-- name: CreateChatgptMessage :one
INSERT INTO chatgpt_messages (
    id, message_type, json_body, user_name, mastodon_status_id, timestamp, privacy_level, user_id, channel_type
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: FindChatgptMessageByMastodonStatusId :one
SELECT *
FROM chatgpt_messages
WHERE mastodon_status_id = $1;

-- name: CreateChatgptThread :one
INSERT INTO chatgpt_threads (id) VALUES ($1)
RETURNING *;

-- name: GetChatgptMessagesByThreadId :many
SELECT
    json_body,
    user_name
FROM chatgpt_messages
INNER JOIN chatgpt_threads_rel ON chatgpt_messages.id = chatgpt_threads_rel.chatgpt_message_id
WHERE chatgpt_threads_rel.thread_id = $1
AND message_type != 'pseudo_message'
ORDER BY chatgpt_threads_rel.sequence_num;

-- name: GetRecentChatgptMessages :many
SELECT
    json_body,
    user_name
FROM chatgpt_messages
WHERE message_type != 'pseudo_message'
AND privacy_level != 'private'
ORDER BY timestamp DESC
LIMIT $1;

-- name: GetFullChatgptMessagesByThreadId :many
SELECT chatgpt_messages.*
FROM chatgpt_messages
 INNER JOIN chatgpt_threads_rel ON chatgpt_messages.id = chatgpt_threads_rel.chatgpt_message_id
WHERE chatgpt_threads_rel.thread_id = $1
  AND message_type != 'pseudo_message'
ORDER BY chatgpt_threads_rel.sequence_num;

-- name: GetRecentFullChatgptMessagesBefore :many
SELECT *
FROM chatgpt_messages
WHERE message_type != 'pseudo_message'
AND timestamp IS NOT NULL
AND (timestamp, id) < (sqlc.arg(before_timestamp)::timestamptz, sqlc.arg(before_id)::uuid)
ORDER BY timestamp DESC, id DESC
LIMIT sqlc.arg(max_rows);

-- name: CreateChatgptThreadRel :exec
INSERT INTO chatgpt_threads_rel (
    thread_id, chatgpt_message_id, sequence_num
) VALUES ($1, $2, $3);

-- name: GetChatgptThreadRels :many
SELECT *
FROM chatgpt_threads_rel
WHERE thread_id IN (SELECT DISTINCT thread_id FROM chatgpt_threads_rel WHERE chatgpt_threads_rel.chatgpt_message_id = $1)
ORDER BY thread_id, sequence_num;

-- name: GetMaxSequenceNum :one
SELECT COALESCE(MAX(sequence_num), 0)::INT AS max_sequence_num
FROM chatgpt_threads_rel
WHERE thread_id = $1;

-- name: GetRecentThreadIdsByUserName :many
SELECT DISTINCT thread_id
FROM chatgpt_threads_rel
WHERE chatgpt_message_id IN (
    SELECT id
    FROM chatgpt_messages
    WHERE user_name = $1
    AND message_type != 'pseudo_message'
    ORDER BY timestamp DESC
    LIMIT $2
);

-- name: GetRecentThreadIdsByUserId :many
SELECT DISTINCT thread_id
FROM chatgpt_threads_rel
WHERE chatgpt_message_id IN (
    SELECT id
    FROM chatgpt_messages
    WHERE user_id = $1
    AND message_type != 'pseudo_message'
    ORDER BY timestamp DESC
    LIMIT $2
);

-- name: CreateUser :exec
INSERT INTO users (id, name)
VALUES($1, $2);

-- name: CreateMastodonUserMapping :exec
INSERT INTO mastodon_user_mappings (mastodon_account_id, user_id)
VALUES($1, $2);

-- name: GetUserByMastodonAccountId :one
SELECT users.*
FROM users
INNER JOIN mastodon_user_mappings ON users.id = mastodon_user_mappings.user_id
WHERE mastodon_user_mappings.mastodon_account_id = $1;

-- name: UpdateMastodonStatusId :exec
UPDATE chatgpt_messages SET mastodon_status_id = $1
WHERE id = $2;

-- name: CreateImage :exec
INSERT INTO images (id, url)
VALUES($1, $2);

-- name: CreateChatGptMessageImageRel :exec
INSERT INTO chatgpt_message_image_rel (chatgpt_message_id, image_id, position)
VALUES($1, $2, $3);

-- name: GetImagesByChatGptMessageId :many
SELECT images.*
FROM images
INNER JOIN chatgpt_message_image_rel AS cmir ON images.id = cmir.image_id
WHERE cmir.chatgpt_message_id = $1;

-- name: GetImagesByChatGptMessageIds :many
SELECT
    rel.chatgpt_message_id,
    rel.image_id,
    images.*
FROM chatgpt_message_image_rel AS rel
INNER JOIN images ON rel.image_id = images.id
WHERE rel.chatgpt_message_id = ANY($1 :: UUID[])
ORDER BY rel.chatgpt_message_id, rel.position;

-- name: GetUserById :one
SELECT *
FROM users
WHERE id = $1;

-- name: CreateDiscordUserMapping :exec
INSERT INTO discord_user_mappings (discord_user_id, user_id)
VALUES($1, $2);

-- name: GetUserByDiscordUserId :one
SELECT users.*
FROM users
INNER JOIN discord_user_mappings ON users.id = discord_user_mappings.user_id
WHERE discord_user_mappings.discord_user_id = $1;

-- name: ListMastodonUserMappingsByUserId :many
SELECT *
FROM mastodon_user_mappings
WHERE user_id = $1
ORDER BY created_at;

-- name: ListDiscordUserMappingsByUserId :many
SELECT *
FROM discord_user_mappings
WHERE user_id = $1
ORDER BY created_at;

-- name: CountChatgptMessagesByUserId :one
SELECT COUNT(*)
FROM chatgpt_messages
WHERE user_id = $1;

-- name: ReassignMastodonUserMappings :execrows
UPDATE mastodon_user_mappings SET user_id = @to_user_id
WHERE user_id = @from_user_id;

-- name: ReassignDiscordUserMappings :execrows
UPDATE discord_user_mappings SET user_id = @to_user_id
WHERE user_id = @from_user_id;

-- name: ReassignChatgptMessagesUser :execrows
UPDATE chatgpt_messages SET user_id = @to_user_id
WHERE user_id = @from_user_id;

-- name: DeleteUser :exec
DELETE FROM users
WHERE id = $1;

-- name: CreateDiscordMessageMapping :exec
INSERT INTO discord_message_mappings (discord_message_id, discord_channel_id, chatgpt_message_id)
VALUES($1, $2, $3)
ON CONFLICT (discord_message_id) DO NOTHING;

-- name: FindChatgptMessageByDiscordMessageId :one
SELECT chatgpt_messages.*
FROM chatgpt_messages
INNER JOIN discord_message_mappings AS dmm ON chatgpt_messages.id = dmm.chatgpt_message_id
WHERE dmm.discord_message_id = $1;

-- name: CreateDiscordMessageLocation :exec
INSERT INTO discord_message_locations (chatgpt_message_id, guild_id, channel_id, scope_channel_id, visibility)
VALUES($1, $2, $3, $4, $5)
ON CONFLICT (chatgpt_message_id) DO NOTHING;

-- name: GetDiscordMessageLocation :one
SELECT *
FROM discord_message_locations
WHERE chatgpt_message_id = $1;

-- name: GetDiscordMessageLocationsByMessageIds :many
SELECT *
FROM discord_message_locations
WHERE chatgpt_message_id = ANY(sqlc.arg(message_ids)::uuid[]);

-- name: CreateTimer :execrows
-- The unique slot constraint enforces the account limit even for concurrent requests.
INSERT INTO timers (id, platform, account_id, slot, thread_id, reply_to, destination, reminder, due_at)
SELECT $1, $2, $3, candidate.slot, $4, $5, $6, $7, $8
FROM generate_series(1, 3) AS candidate(slot)
WHERE NOT EXISTS (
    SELECT 1 FROM timers t
    WHERE t.platform = $2 AND t.account_id = $3 AND t.slot = candidate.slot
)
LIMIT 1
ON CONFLICT DO NOTHING;

-- name: ClaimDueTimer :one
-- Move the next attempt forward so no transaction is held across network calls.
UPDATE timers SET due_at = now() + interval '5 minutes', attempts = attempts + 1
WHERE id = (
    SELECT t.id FROM timers t
    WHERE t.platform = $1 AND t.due_at <= now()
    ORDER BY t.due_at
    LIMIT 1 FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: DeleteTimer :exec
DELETE FROM timers WHERE id = $1;
