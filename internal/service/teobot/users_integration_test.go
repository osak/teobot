package teobot

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/osak/teobot/internal/db"
	pgxUUID "github.com/vgarvardt/pgx-google-uuid/v5"
)

// newIntegrationTeobot connects to the DB specified by TEOBOT_TEST_DB_URL, which must be migrated to the latest
// schema and have the "teobot" Mastodon account mapping. The test is skipped if the variable is not set.
func newIntegrationTeobot(t *testing.T) *Teobot {
	t.Helper()
	url := os.Getenv("TEOBOT_TEST_DB_URL")
	if url == "" {
		t.Skip("TEOBOT_TEST_DB_URL is not set")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		pgxUUID.Register(conn.TypeMap())
		return nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	bot, err := New(ctx, nil, db.New(pool), pool)
	if err != nil {
		t.Fatal(err)
	}
	return bot
}

func TestIntegrationResolveAndMergeUsers(t *testing.T) {
	bot := newIntegrationTeobot(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	acct := "it_mastodon_" + suffix
	discordID := "it_discord_" + suffix

	// Same platform account resolves to the same user.
	mUser, err := bot.ResolveMastodonUser(ctx, acct)
	if err != nil {
		t.Fatal(err)
	}
	mUser2, err := bot.ResolveMastodonUser(ctx, acct)
	if err != nil {
		t.Fatal(err)
	}
	if mUser.ID != mUser2.ID {
		t.Fatalf("mastodon user resolved to different users: %s, %s", mUser.ID, mUser2.ID)
	}

	// Discord account gets an independent user.
	dUser, err := bot.ResolveDiscordUser(ctx, discordID, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if dUser.ID == mUser.ID {
		t.Fatal("discord user must be independent of mastodon user")
	}

	// Save a thread from each platform.
	now := time.Now()
	discordLoc := DiscordLocation{
		GuildID: "g_" + suffix, ChannelID: "thread_" + suffix, ScopeChannelID: "ch_" + suffix, Visibility: DiscordVisibilityPublic,
	}
	for _, m := range []Message{
		{Text: "from mastodon", User: mUser, Timestamp: now, Channel: ChannelTypeMastodon, PrivacyLevel: PrivacyLevelPublic,
			ImageUrls: []string{"https://example.com/saved.png"}, TransientImageUrls: []string{"https://example.com/transient.png"}},
		{Text: "from discord", User: dUser, Timestamp: now, Channel: ChannelTypeDiscord, PrivacyLevel: PrivacyLevelPrivate,
			Discord: &DiscordMeta{MessageID: "msg_" + suffix, Location: discordLoc}},
	} {
		if _, err := bot.ImportThread(ctx, &Thread{Messages: []Message{m}}); err != nil {
			t.Fatal(err)
		}
	}

	history, err := bot.loadConversationHistory(ctx, mUser, MastodonDestination(MastodonVisibilityPublic))
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 {
		t.Fatalf("expected 1 thread for mastodon user before merge, got %d", len(history))
	}
	// Only the saved images are restored.
	if images := history[0].Messages[0].ImageUrls; len(images) != 1 || images[0] != "https://example.com/saved.png" {
		t.Fatalf("unexpected images: %v", images)
	}
	if transient := history[0].Messages[0].TransientImageUrls; len(transient) != 0 {
		t.Fatalf("transient images must not be saved: %v", transient)
	}

	// Discord message mapping is recorded and the channel is restored.
	found, err := bot.FindMessageByDiscordMessageID(ctx, "msg_"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	if found == nil || found.Channel != ChannelTypeDiscord || found.User.ID != dUser.ID || found.PrivacyLevel != PrivacyLevelPrivate {
		t.Fatalf("unexpected message found by discord id: %+v", found)
	}

	// The location of the discord message is recorded and restored.
	if found.Discord == nil || found.Discord.Location != discordLoc {
		t.Fatalf("unexpected location: %+v", found.Discord)
	}

	// Extending the thread from the discord message keeps it in the same thread.
	reply := Message{Text: "bot reply", User: bot.BotUser(), Timestamp: now, Channel: ChannelTypeDiscord}
	threadID, err := bot.ExtendThread(ctx, found.ID, []Message{reply})
	if err != nil {
		t.Fatal(err)
	}
	inThread, err := bot.repository.LoadMessagesInThread(ctx, threadID)
	if err != nil {
		t.Fatal(err)
	}
	if len(inThread) != 2 || !isBotUser(inThread[1].User, bot.BotUser()) {
		t.Fatalf("unexpected thread after extension: %+v", inThread)
	}

	// Recording a bot post saves the location and the message mappings.
	if err := bot.RecordDiscordPost(ctx, inThread[1].ID, discordLoc, "post1_"+suffix, "post2_"+suffix); err != nil {
		t.Fatal(err)
	}
	botLoc, err := bot.queries.GetDiscordMessageLocation(ctx, inThread[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if botLoc.GuildID.String != "g_"+suffix || botLoc.ScopeChannelID != "ch_"+suffix || botLoc.Visibility != "public" {
		t.Fatalf("unexpected bot post location: %+v", botLoc)
	}
	for _, id := range []string{"post1_" + suffix, "post2_" + suffix} {
		m, err := bot.FindMessageByDiscordMessageID(ctx, id)
		if err != nil || m == nil || m.ID != inThread[1].ID {
			t.Fatalf("discord message %s should map to the bot post: %v, %v", id, m, err)
		}
	}

	// Merge discord user into mastodon user.
	if _, err := bot.MergeUsers(ctx, mUser.ID, bot.BotUser().ID); err == nil {
		t.Fatal("merging the bot user into another user must fail")
	}
	if _, err := bot.MergeUsers(ctx, bot.BotUser().ID, dUser.ID); err == nil {
		t.Fatal("merging a user into the bot user must fail")
	}
	merged, err := bot.MergeUsers(ctx, mUser.ID, dUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.MastodonAccounts) != 1 || len(merged.DiscordUserIDs) != 1 || merged.MessageCount != 2 {
		t.Fatalf("unexpected merged user: %s", merged)
	}

	// Both platform accounts now resolve to the merged user, and the history is shared.
	d2, err := bot.ResolveDiscordUser(ctx, discordID, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if d2.ID != mUser.ID {
		t.Fatalf("discord user should resolve to merged user %s, got %s", mUser.ID, d2.ID)
	}
	history, err = bot.loadConversationHistory(ctx, d2, DiscordDestination(discordLoc))
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 {
		t.Fatalf("expected 2 threads after merge, got %d", len(history))
	}
	if _, err := bot.FindUserByRef(ctx, dUser.ID.String()); err == nil {
		t.Fatal("merged-away user must be deleted")
	}
	byRef, err := bot.FindUserByRef(ctx, "discord:"+discordID)
	if err != nil || byRef.User.ID != mUser.ID {
		t.Fatalf("FindUserByRef(discord:...) = %v, %v", byRef, err)
	}
}
