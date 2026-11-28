package discord

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/osak/teobot/internal/service/teobot"
	"github.com/r3labs/diff/v3"
)

const botID = "1000"

type fakeAPI struct {
	sent     []*discordgo.MessageSend
	channels map[string]*discordgo.Channel
	roles    map[string][]*discordgo.Role
}

func (f *fakeAPI) ChannelMessage(channelID, messageID string, options ...discordgo.RequestOption) (*discordgo.Message, error) {
	return nil, nil
}

func (f *fakeAPI) ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, options ...discordgo.RequestOption) (*discordgo.Message, error) {
	f.sent = append(f.sent, data)
	return &discordgo.Message{ID: "sent-" + string(rune('0'+len(f.sent))), ChannelID: channelID}, nil
}

func (f *fakeAPI) ChannelTyping(channelID string, options ...discordgo.RequestOption) error {
	return nil
}

func (f *fakeAPI) Channel(channelID string, options ...discordgo.RequestOption) (*discordgo.Channel, error) {
	if ch, ok := f.channels[channelID]; ok {
		return ch, nil
	}
	return nil, errors.New("unknown channel")
}

func (f *fakeAPI) GuildRoles(guildID string, options ...discordgo.RequestOption) ([]*discordgo.Role, error) {
	if roles, ok := f.roles[guildID]; ok {
		return roles, nil
	}
	return nil, errors.New("unknown guild")
}

func newTestBinding() (*TeobotBinding, *fakeAPI) {
	api := &fakeAPI{}
	return &TeobotBinding{
		api:       api,
		botUserID: botID,
	}, api
}

func TestShouldRespond(t *testing.T) {
	user := &discordgo.User{ID: "2000", Username: "alice"}
	bot := &discordgo.User{ID: botID, Username: "teobot"}
	otherBot := &discordgo.User{ID: "3000", Username: "otherbot", Bot: true}

	testCases := []struct {
		name     string
		message  discordgo.Message
		expected bool
	}{
		{
			name:     "DM",
			message:  discordgo.Message{Author: user, Type: discordgo.MessageTypeDefault},
			expected: true,
		},
		{
			name:     "guild message without mention",
			message:  discordgo.Message{Author: user, GuildID: "g", Type: discordgo.MessageTypeDefault},
			expected: false,
		},
		{
			name: "guild message mentioning the bot",
			message: discordgo.Message{
				Author: user, GuildID: "g", Type: discordgo.MessageTypeDefault,
				Mentions: []*discordgo.User{bot},
			},
			expected: true,
		},
		{
			name: "reply to the bot without ping",
			message: discordgo.Message{
				Author: user, GuildID: "g", Type: discordgo.MessageTypeReply,
				MessageReference:  &discordgo.MessageReference{MessageID: "m1"},
				ReferencedMessage: &discordgo.Message{ID: "m1", Author: bot},
			},
			expected: true,
		},
		{
			name: "reply to another user",
			message: discordgo.Message{
				Author: user, GuildID: "g", Type: discordgo.MessageTypeReply,
				MessageReference:  &discordgo.MessageReference{MessageID: "m1"},
				ReferencedMessage: &discordgo.Message{ID: "m1", Author: user},
			},
			expected: false,
		},
		{
			name:     "bot's own message",
			message:  discordgo.Message{Author: bot, Type: discordgo.MessageTypeDefault},
			expected: false,
		},
		{
			name:     "other bot",
			message:  discordgo.Message{Author: otherBot, Type: discordgo.MessageTypeDefault},
			expected: false,
		},
		{
			name:     "system message",
			message:  discordgo.Message{Author: user, Type: discordgo.MessageTypeGuildMemberJoin},
			expected: false,
		},
	}

	b, _ := newTestBinding()
	for _, tc := range testCases {
		if got := b.shouldRespond(&tc.message); got != tc.expected {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.expected)
		}
	}
}

func TestConvertToMessage(t *testing.T) {
	ts := time.Date(2026, 11, 28, 12, 34, 56, 0, time.UTC)
	user := &teobot.User{Name: "alice"}
	publicLoc := teobot.DiscordLocation{GuildID: "g", ChannelID: "c1", ScopeChannelID: "c1", Visibility: teobot.DiscordVisibilityPublic}
	privateLoc := teobot.DiscordLocation{GuildID: "g", ChannelID: "c3", ScopeChannelID: "c3", Visibility: teobot.DiscordVisibilityPrivate}
	dmLoc := teobot.DiscordLocation{ChannelID: "dm", ScopeChannelID: "dm", Visibility: teobot.DiscordVisibilityPrivate}

	testCases := []struct {
		name     string
		message  discordgo.Message
		location teobot.DiscordLocation
		expected teobot.Message
	}{
		{
			name: "message in a public channel",
			message: discordgo.Message{
				ID: "m1", ChannelID: "c1", GuildID: "g",
				Content:   "<@1000> こんにちは <@2000>",
				Author:    &discordgo.User{ID: "2000", Username: "alice", GlobalName: "Alice"},
				Mentions:  []*discordgo.User{{ID: botID, Username: "teobot"}, {ID: "2000", Username: "alice"}},
				Timestamp: ts,
			},
			location: publicLoc,
			expected: teobot.Message{
				Text:         "こんにちは @alice\n<metadata>\nAccount: alice (Alice)\nPosted At: 2026-11-28T12:34:56Z\nLocation: guild channel\nVisibility: public\n</metadata>\n",
				PrivacyLevel: teobot.PrivacyLevelPublic,
				User:         user,
				Timestamp:    ts,
				Channel:      teobot.ChannelTypeDiscord,
				Discord:      &teobot.DiscordMeta{MessageID: "m1", Location: publicLoc},
				RawMeta: map[teobot.ChannelType]any{
					teobot.ChannelTypeDiscord: map[string]string{"message_id": "m1"},
				},
			},
		},
		{
			name: "DM is private",
			message: discordgo.Message{
				ID: "m2", ChannelID: "dm",
				Content:   "hi",
				Author:    &discordgo.User{ID: "2000", Username: "alice"},
				Timestamp: ts,
			},
			location: dmLoc,
			expected: teobot.Message{
				Text:         "hi\n<metadata>\nAccount: alice (alice)\nPosted At: 2026-11-28T12:34:56Z\nLocation: DM\nVisibility: private\n</metadata>\n",
				PrivacyLevel: teobot.PrivacyLevelPrivate,
				User:         user,
				Timestamp:    ts,
				Channel:      teobot.ChannelTypeDiscord,
				Discord:      &teobot.DiscordMeta{MessageID: "m2", Location: dmLoc},
				RawMeta: map[teobot.ChannelType]any{
					teobot.ChannelTypeDiscord: map[string]string{"message_id": "m2"},
				},
			},
		},
		{
			name: "private channel, bot message has no metadata",
			message: discordgo.Message{
				ID: "m3", ChannelID: "c3", GuildID: "g",
				Content:   "だロボ",
				Author:    &discordgo.User{ID: botID, Username: "teobot"},
				Timestamp: ts,
			},
			location: privateLoc,
			expected: teobot.Message{
				Text:         "だロボ",
				PrivacyLevel: teobot.PrivacyLevelPrivate,
				User:         user,
				Timestamp:    ts,
				Channel:      teobot.ChannelTypeDiscord,
				Discord:      &teobot.DiscordMeta{MessageID: "m3", Location: privateLoc},
				RawMeta: map[teobot.ChannelType]any{
					teobot.ChannelTypeDiscord: map[string]string{"message_id": "m3"},
				},
			},
		},
	}

	b, _ := newTestBinding()
	for _, tc := range testCases {
		got := b.convertToMessage(&tc.message, user, tc.location)
		changelog, err := diff.Diff(tc.expected, *got)
		if err != nil {
			t.Fatal(err)
		}
		if len(changelog) > 0 {
			t.Errorf("%s: got %+v\ndiff: %+v", tc.name, got, changelog)
		}
	}
}

func TestPostReply(t *testing.T) {
	b, api := newTestBinding()
	replyTo := &discordgo.Message{ID: "orig", ChannelID: "c1", GuildID: "g"}

	long := strings.Repeat(strings.Repeat("あ", 99)+"\n", 30) // 3000 chars
	res := &teobot.TalkResponse{Message: teobot.Message{
		Text: long + "<responseMeta>{\"seriousness\": \"LOW\"}</responseMeta>",
	}}

	posted, err := b.postReply(context.Background(), res, replyTo)
	if err != nil {
		t.Fatal(err)
	}
	if len(posted) < 2 {
		t.Fatalf("expected the response to be split, got %d message(s)", len(posted))
	}
	for i, sent := range api.sent {
		if strings.Contains(sent.Content, "responseMeta") {
			t.Errorf("message %d contains responseMeta", i)
		}
		if n := len([]rune(sent.Content)); n > 2000 {
			t.Errorf("message %d is too long: %d", i, n)
		}
		if sent.AllowedMentions == nil || sent.AllowedMentions.Parse == nil || len(sent.AllowedMentions.Parse) != 0 {
			t.Errorf("message %d allows mentions: %+v", i, sent.AllowedMentions)
		}
		if sent.AllowedMentions.RepliedUser != (i == 0) {
			t.Errorf("message %d: RepliedUser = %v", i, sent.AllowedMentions.RepliedUser)
		}
	}
	if api.sent[0].Reference.MessageID != "orig" {
		t.Errorf("first message should reply to the original message, got %s", api.sent[0].Reference.MessageID)
	}
	if api.sent[1].Reference.MessageID != posted[0].ID {
		t.Errorf("second message should reply to the first one, got %s", api.sent[1].Reference.MessageID)
	}
}

func TestLocate(t *testing.T) {
	const guild = "g1"
	everyoneView := &discordgo.Role{ID: guild, Permissions: discordgo.PermissionViewChannel | discordgo.PermissionSendMessages}
	denyEveryone := []*discordgo.PermissionOverwrite{{ID: guild, Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionViewChannel}}
	allowOtherRole := []*discordgo.PermissionOverwrite{
		{ID: guild, Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionViewChannel},
		{ID: "mods", Type: discordgo.PermissionOverwriteTypeRole, Allow: discordgo.PermissionViewChannel},
	}

	api := &fakeAPI{
		channels: map[string]*discordgo.Channel{
			"public":         {ID: "public", Type: discordgo.ChannelTypeGuildText},
			"private":        {ID: "private", Type: discordgo.ChannelTypeGuildText, PermissionOverwrites: denyEveryone},
			"mods-only":      {ID: "mods-only", Type: discordgo.ChannelTypeGuildText, PermissionOverwrites: allowOtherRole},
			"pub-thread":     {ID: "pub-thread", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "public"},
			"thread-in-priv": {ID: "thread-in-priv", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "private"},
			"priv-thread":    {ID: "priv-thread", Type: discordgo.ChannelTypeGuildPrivateThread, ParentID: "public"},
			"forum":          {ID: "forum", Type: discordgo.ChannelTypeGuildForum},
			"forum-post":     {ID: "forum-post", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "forum"},
			"orphan-thread":  {ID: "orphan-thread", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "missing"},
		},
		roles: map[string][]*discordgo.Role{guild: {everyoneView, {ID: "mods"}}},
	}
	b := &TeobotBinding{api: api, botUserID: botID}

	pub, priv := teobot.DiscordVisibilityPublic, teobot.DiscordVisibilityPrivate
	testCases := []struct {
		name      string
		guildID   string
		channelID string
		scope     string
		vis       teobot.DiscordVisibility
	}{
		{"DM", "", "dm", "dm", priv},
		{"public channel", guild, "public", "public", pub},
		{"channel hidden from @everyone", guild, "private", "private", priv},
		{"channel visible only to a role", guild, "mods-only", "mods-only", priv},
		{"public thread follows parent", guild, "pub-thread", "public", pub},
		{"public thread in private channel", guild, "thread-in-priv", "private", priv},
		{"private thread is scoped to itself", guild, "priv-thread", "priv-thread", priv},
		{"forum post follows forum", guild, "forum-post", "forum", pub},
		{"unknown channel is private", guild, "unknown", "unknown", priv},
		{"thread with unknown parent is private", guild, "orphan-thread", "missing", priv},
		{"unknown guild roles is private", "other-guild", "public", "public", priv},
	}
	for _, tc := range testCases {
		got := b.locate(&discordgo.Message{GuildID: tc.guildID, ChannelID: tc.channelID})
		want := teobot.DiscordLocation{GuildID: tc.guildID, ChannelID: tc.channelID, ScopeChannelID: tc.scope, Visibility: tc.vis}
		if got != want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, want)
		}
	}

	// Administrator on @everyone overrides channel overwrites.
	api.roles[guild] = []*discordgo.Role{{ID: guild, Permissions: discordgo.PermissionAdministrator}}
	if got := b.locate(&discordgo.Message{GuildID: guild, ChannelID: "private"}); got.Visibility != pub {
		t.Errorf("administrator @everyone: got %s, want public", got.Visibility)
	}
}

func TestCollectImages(t *testing.T) {
	m := &discordgo.Message{Attachments: []*discordgo.MessageAttachment{
		{ID: "a1", URL: "https://cdn.example/a.png", ContentType: "image/png", Size: 1000},
		{ID: "a2", URL: "https://cdn.example/b.jpg", ContentType: "image/jpeg; charset=binary", Size: 1000},
		{ID: "a3", URL: "https://cdn.example/c.pdf", ContentType: "application/pdf", Size: 1000},
		{ID: "a4", URL: "https://cdn.example/d.png", ContentType: "image/png", Size: maxImageBytes + 1},
		{ID: "a5", URL: "https://cdn.example/e.svg", ContentType: "image/svg+xml", Size: 1000},
	}}
	got := collectImages(m)
	want := []string{"https://cdn.example/a.png", "https://cdn.example/b.jpg"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// Images are passed to the model only for the response, not kept in the thread.
	user := &teobot.User{Name: "alice"}
	m.Author = &discordgo.User{ID: "2000", Username: "alice"}
	msg := (&TeobotBinding{botUserID: botID}).convertToMessage(m, user, teobot.DiscordLocation{ChannelID: "dm"})
	if len(msg.ImageUrls) != 0 || !slices.Equal(msg.TransientImageUrls, want) {
		t.Errorf("unexpected images: ImageUrls=%v, TransientImageUrls=%v", msg.ImageUrls, msg.TransientImageUrls)
	}
}
