package teobot

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/osak/teobot/internal/db"
)

type Repository struct {
	queries *db.Queries
	pool    *pgxpool.Pool
	user    User
}

type txKey struct{}

func NewRepository(queries *db.Queries, pool *pgxpool.Pool, teobotUser User) Repository {
	return Repository{
		queries: queries,
		pool:    pool,
		user:    teobotUser,
	}
}

func txFromContext(ctx context.Context) (pgx.Tx, bool) {
	val, ok := ctx.Value(txKey{}).(pgx.Tx)
	return val, ok
}

func (r Repository) WithTransactionInLevel(ctx context.Context, isoLevel pgx.TxIsoLevel, fn func(ctx context.Context) error) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: isoLevel})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	newCtx := context.WithValue(ctx, txKey{}, tx)
	if err = fn(newCtx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// recentMessagesPageSize is the number of messages fetched at once by LoadRecentMessages.
var recentMessagesPageSize = 100

// LoadRecentMessages returns up to n most recent messages that satisfy the filter, newest first.
// At most maxScan messages are examined, so that a long run of filtered-out messages doesn't make it scan the whole
// table.
func (r Repository) LoadRecentMessages(ctx context.Context, n int, maxScan int, filter func(*Message) bool) ([]Message, error) {
	params := db.GetRecentFullChatgptMessagesBeforeParams{
		BeforeTimestamp: pgtype.Timestamptz{InfinityModifier: pgtype.Infinity, Valid: true},
		BeforeID:        uuid.Max,
		MaxRows:         int32(recentMessagesPageSize),
	}
	var result []Message
	for scanned := 0; scanned < maxScan && len(result) < n; {
		rows, err := r.queries.GetRecentFullChatgptMessagesBefore(ctx, params)
		if err != nil {
			return nil, fmt.Errorf("fetch recent messages: %w", err)
		}
		if len(rows) == 0 {
			break
		}
		if remaining := maxScan - scanned; len(rows) > remaining {
			rows = rows[:remaining]
		}
		scanned += len(rows)
		messages, err := r.hydrateChatGptMessages(ctx, rows)
		if err != nil {
			return nil, err
		}
		for i := range messages {
			if filter(&messages[i]) {
				result = append(result, messages[i])
				if len(result) == n {
					break
				}
			}
		}
		last := rows[len(rows)-1]
		params.BeforeTimestamp = last.Timestamp
		params.BeforeID = last.ID
	}
	return result, nil
}

func (r Repository) LoadMessagesInThread(ctx context.Context, threadID uuid.UUID) ([]Message, error) {
	chatGptMessages, err := r.queries.GetFullChatgptMessagesByThreadId(ctx, threadID)
	if err != nil {
		return nil, fmt.Errorf("load chatgpt messages: %w", err)
	}
	return r.hydrateChatGptMessages(ctx, chatGptMessages)
}

func (r Repository) LoadMessageByMastodonStatusID(ctx context.Context, statusID string) (*Message, error) {
	dbMessage, err := r.queries.FindChatgptMessageByMastodonStatusId(ctx, pgtype.Text{String: statusID, Valid: true})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return r.hydrateChatGptMessage(ctx, dbMessage)
}

func (r Repository) LoadMessageByDiscordMessageID(ctx context.Context, discordMessageID string) (*Message, error) {
	dbMessage, err := r.queries.FindChatgptMessageByDiscordMessageId(ctx, discordMessageID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return r.hydrateChatGptMessage(ctx, dbMessage)
}

// SaveDiscordPost records where a teobot message has been posted on Discord: the location of the post and
// the Discord messages that make up the post.
func (r Repository) SaveDiscordPost(ctx context.Context, messageID uuid.UUID, location DiscordLocation, discordMessageIDs ...string) error {
	tx, ok := txFromContext(ctx)
	if !ok {
		return r.WithTransactionInLevel(ctx, pgx.ReadCommitted, func(ctx context.Context) error {
			return r.SaveDiscordPost(ctx, messageID, location, discordMessageIDs...)
		})
	}
	qtx := r.queries.WithTx(tx)
	if err := saveDiscordLocation(ctx, qtx, messageID, location); err != nil {
		return err
	}
	for _, discordMessageID := range discordMessageIDs {
		err := qtx.CreateDiscordMessageMapping(ctx, db.CreateDiscordMessageMappingParams{
			DiscordMessageID: discordMessageID,
			DiscordChannelID: location.ChannelID,
			ChatgptMessageID: messageID,
		})
		if err != nil {
			return fmt.Errorf("insert discord message mapping %s: %w", discordMessageID, err)
		}
	}
	return nil
}

func saveDiscordLocation(ctx context.Context, qtx *db.Queries, messageID uuid.UUID, location DiscordLocation) error {
	location = location.normalized()
	err := qtx.CreateDiscordMessageLocation(ctx, db.CreateDiscordMessageLocationParams{
		ChatgptMessageID: messageID,
		GuildID:          pgtype.Text{String: location.GuildID, Valid: location.GuildID != ""},
		ChannelID:        location.ChannelID,
		ScopeChannelID:   location.ScopeChannelID,
		Visibility:       string(location.Visibility),
	})
	if err != nil {
		return fmt.Errorf("insert discord message location: %w", err)
	}
	return nil
}

func (r Repository) CreateNewChatgptThread(ctx context.Context) (*db.ChatgptThread, error) {
	tx, ok := txFromContext(ctx)
	if !ok {
		var thread *db.ChatgptThread
		err := r.WithTransactionInLevel(ctx, pgx.Serializable, func(ctx context.Context) error {
			var err error
			thread, err = r.CreateNewChatgptThread(ctx)
			return err
		})
		return thread, err
	}
	qtx := r.queries.WithTx(tx)
	thread, err := qtx.CreateChatgptThread(ctx, uuid.Must(uuid.NewV7()))
	if err != nil {
		return nil, err
	}
	return &thread, err
}

func (r Repository) SaveMessages(ctx context.Context, threadID uuid.UUID, messages ...Message) error {
	tx, ok := txFromContext(ctx)
	if !ok {
		return r.WithTransactionInLevel(ctx, pgx.Serializable, func(ctx context.Context) error {
			return r.SaveMessages(ctx, threadID, messages...)
		})
	}
	qtx := r.queries.WithTx(tx)

	maxSeqNum, err := qtx.GetMaxSequenceNum(ctx, threadID)
	if err != nil {
		return err
	}
	for i, message := range messages {
		seqNum := int(maxSeqNum) + i + 1
		createMessageParams, err := r.buildCreateChatgptMessageParams(message)
		if err != nil {
			return fmt.Errorf("convert message %d: %w", i, err)
		}

		dbMessage, err := qtx.CreateChatgptMessage(ctx, *createMessageParams)
		if err != nil {
			return fmt.Errorf("insert message %d: %w", i, err)
		}
		if meta := message.Discord; meta != nil && meta.Location.ChannelID != "" {
			if err := saveDiscordLocation(ctx, qtx, dbMessage.ID, meta.Location); err != nil {
				return fmt.Errorf("message %d: %w", i, err)
			}
			if meta.MessageID != "" {
				err := qtx.CreateDiscordMessageMapping(ctx, db.CreateDiscordMessageMappingParams{
					DiscordMessageID: meta.MessageID,
					DiscordChannelID: meta.Location.ChannelID,
					ChatgptMessageID: dbMessage.ID,
				})
				if err != nil {
					return fmt.Errorf("insert discord message mapping %d: %w", i, err)
				}
			}
		}
		err = qtx.CreateChatgptThreadRel(ctx, db.CreateChatgptThreadRelParams{
			ThreadID:         threadID,
			ChatgptMessageID: dbMessage.ID,
			SequenceNum:      int32(seqNum),
		})
		if err != nil {
			return fmt.Errorf("insert thread rel %d: %w", i, err)
		}

		// Save images
		for i, imageUrl := range message.ImageUrls {
			imageID := uuid.Must(uuid.NewV7())
			err := qtx.CreateImage(ctx, db.CreateImageParams{
				ID:  imageID,
				Url: imageUrl,
			})
			if err != nil {
				return fmt.Errorf("insert image %d: %w", i, err)
			}
			err = qtx.CreateChatGptMessageImageRel(ctx, db.CreateChatGptMessageImageRelParams{
				ChatgptMessageID: dbMessage.ID,
				ImageID:          imageID,
				Position:         int32(i),
			})
			if err != nil {
				return fmt.Errorf("insert image rel %d: %w", i, err)
			}
		}
	}
	return nil
}

func (r Repository) buildCreateChatgptMessageParams(message Message) (*db.CreateChatgptMessageParams, error) {
	id := message.ID
	if id == uuid.Nil {
		id = uuid.Must(uuid.NewV7())
	}
	messageType := "user_status"
	if isBotUser(message.User, &r.user) {
		messageType = "ai_response"
	}
	channel := message.Channel
	if channel == "" {
		channel = ChannelTypeMastodon
	}
	blob := dbMessageBlob{
		Name:    message.User.Name,
		Role:    messageType,
		Content: message.Text,
	}
	jsonBody, err := json.Marshal(blob, jsontext.EscapeForHTML(false))
	if err != nil {
		return nil, err
	}
	var mastodonStatusID string
	if meta, ok := message.RawMeta[ChannelTypeMastodon]; ok {
		if metaMap, ok := meta.(map[string]string); ok {
			mastodonStatusID = metaMap["status_id"]
		}
	}

	return &db.CreateChatgptMessageParams{
		ID:               id,
		MessageType:      messageType,
		JsonBody:         jsonBody,
		UserName:         message.User.Name,
		MastodonStatusID: pgtype.Text{String: mastodonStatusID, Valid: mastodonStatusID != ""},
		Timestamp:        pgtype.Timestamptz{Time: message.Timestamp, Valid: true},
		PrivacyLevel:     pgtype.Text{String: string(message.PrivacyLevel), Valid: true},
		UserID:           pgtype.UUID{Bytes: message.User.ID, Valid: message.User.ID != uuid.Nil},
		ChannelType:      string(channel),
	}, nil
}

// isBotUser reports whether the user is the bot itself.
// Messages saved before user_id was recorded don't have the user ID, so fall back to the name in that case.
func isBotUser(user *User, bot *User) bool {
	if user.ID != uuid.Nil {
		return user.ID == bot.ID
	}
	return user.Name == bot.Name
}

func (r Repository) hydrateChatGptMessage(ctx context.Context, cgMessage db.ChatgptMessage) (*Message, error) {
	arr := []db.ChatgptMessage{cgMessage}
	res, err := r.hydrateChatGptMessages(ctx, arr)
	if err != nil {
		return nil, err
	}
	return &res[0], nil
}

func (r Repository) hydrateChatGptMessages(ctx context.Context, cgMessages []db.ChatgptMessage) ([]Message, error) {
	mesIds := make([]uuid.UUID, len(cgMessages))
	for i, mes := range cgMessages {
		mesIds[i] = mes.ID
	}

	images, err := r.queries.GetImagesByChatGptMessageIds(ctx, mesIds)
	if err != nil {
		return nil, fmt.Errorf("load images: %w", err)
	}

	imagesByMessageID := make(map[uuid.UUID][]string)
	for _, image := range images {
		mesID := image.ChatgptMessageID
		imagesByMessageID[mesID] = append(imagesByMessageID[mesID], image.Url)
	}

	locations, err := r.queries.GetDiscordMessageLocationsByMessageIds(ctx, mesIds)
	if err != nil {
		return nil, fmt.Errorf("load discord locations: %w", err)
	}
	locationsByMessageID := make(map[uuid.UUID]db.DiscordMessageLocation, len(locations))
	for _, loc := range locations {
		locationsByMessageID[loc.ChatgptMessageID] = loc
	}

	messages := make([]Message, len(cgMessages))
	for i, cgMes := range cgMessages {
		images := imagesByMessageID[cgMes.ID]
		messages[i], err = parseChatGptMessage(cgMes, images)
		if err != nil {
			return nil, fmt.Errorf("parse chatgpt message: %w", err)
		}
		if loc, ok := locationsByMessageID[cgMes.ID]; ok && messages[i].Channel == ChannelTypeDiscord {
			messages[i].Discord = &DiscordMeta{Location: DiscordLocation{
				GuildID:        loc.GuildID.String,
				ChannelID:      loc.ChannelID,
				ScopeChannelID: loc.ScopeChannelID,
				Visibility:     DiscordVisibility(loc.Visibility),
			}.normalized()}
		}
	}

	return messages, nil
}

func parseChatGptMessage(chatgptMessage db.ChatgptMessage, images []string) (Message, error) {
	var dbMessage dbMessageBlob
	if err := json.Unmarshal(chatgptMessage.JsonBody, &dbMessage); err != nil {
		return Message{}, fmt.Errorf("failed to parse message %v: %w", chatgptMessage.ID, err)
	}

	text, rawMeta := splitMeta(dbMessage.Content)
	channel := ChannelType(chatgptMessage.ChannelType)
	if channel == "" {
		channel = ChannelTypeMastodon
	}
	var userID uuid.UUID
	if chatgptMessage.UserID.Valid {
		userID = chatgptMessage.UserID.Bytes
	}
	// Anything not explicitly public is private, including messages without the privacy level.
	privacyLevel := PrivacyLevelPrivate
	if chatgptMessage.PrivacyLevel.Valid && chatgptMessage.PrivacyLevel.String == string(PrivacyLevelPublic) {
		privacyLevel = PrivacyLevelPublic
	}
	msg := Message{
		ID: chatgptMessage.ID,
		User: &User{
			ID:   userID,
			Name: chatgptMessage.UserName,
		},
		Text:         text,
		PrivacyLevel: privacyLevel,
		Timestamp:    chatgptMessage.Timestamp.Time,
		ImageUrls:    images,
		Channel:      channel,
		RawMeta: map[ChannelType]any{
			channel: rawMeta,
		},
	}
	return msg, nil
}
