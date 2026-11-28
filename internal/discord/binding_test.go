package discord

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/osak/teobot/internal/service/teobot"
	"github.com/r3labs/diff/v3"
)

const botID = "1000"

type fakeAPI struct {
	sent []*discordgo.MessageSend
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

func newTestBinding() (*TeobotBinding, *fakeAPI) {
	api := &fakeAPI{}
	return &TeobotBinding{
		api:          api,
		botUserID:    botID,
		publicGuilds: map[string]bool{"public-guild": true},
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

	testCases := []struct {
		name     string
		message  discordgo.Message
		expected teobot.Message
	}{
		{
			name: "guild message in public guild",
			message: discordgo.Message{
				ID: "m1", ChannelID: "c1", GuildID: "public-guild",
				Content:   "<@1000> こんにちは <@2000>",
				Author:    &discordgo.User{ID: "2000", Username: "alice", GlobalName: "Alice"},
				Mentions:  []*discordgo.User{{ID: botID, Username: "teobot"}, {ID: "2000", Username: "alice"}},
				Timestamp: ts,
			},
			expected: teobot.Message{
				Text:         "こんにちは @alice\n<metadata>\nAccount: alice (Alice)\nPosted At: 2026-11-28T12:34:56Z\nLocation: guild channel\nVisibility: public\n</metadata>\n",
				PrivacyLevel: teobot.PrivacyLevelPublic,
				User:         user,
				Timestamp:    ts,
				Channel:      teobot.ChannelTypeDiscord,
				RawMeta: map[teobot.ChannelType]any{
					teobot.ChannelTypeDiscord: map[string]string{"message_id": "m1", "channel_id": "c1"},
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
			expected: teobot.Message{
				Text:         "hi\n<metadata>\nAccount: alice (alice)\nPosted At: 2026-11-28T12:34:56Z\nLocation: DM\nVisibility: private\n</metadata>\n",
				PrivacyLevel: teobot.PrivacyLevelPrivate,
				User:         user,
				Timestamp:    ts,
				Channel:      teobot.ChannelTypeDiscord,
				RawMeta: map[teobot.ChannelType]any{
					teobot.ChannelTypeDiscord: map[string]string{"message_id": "m2", "channel_id": "dm"},
				},
			},
		},
		{
			name: "unknown guild is private, bot message has no metadata",
			message: discordgo.Message{
				ID: "m3", ChannelID: "c3", GuildID: "other-guild",
				Content:   "だロボ",
				Author:    &discordgo.User{ID: botID, Username: "teobot"},
				Timestamp: ts,
			},
			expected: teobot.Message{
				Text:         "だロボ",
				PrivacyLevel: teobot.PrivacyLevelPrivate,
				User:         user,
				Timestamp:    ts,
				Channel:      teobot.ChannelTypeDiscord,
				RawMeta: map[teobot.ChannelType]any{
					teobot.ChannelTypeDiscord: map[string]string{"message_id": "m3", "channel_id": "c3"},
				},
			},
		},
	}

	b, _ := newTestBinding()
	for _, tc := range testCases {
		got := b.convertToMessage(context.Background(), &tc.message, user)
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
