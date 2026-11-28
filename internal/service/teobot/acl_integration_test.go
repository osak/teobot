package teobot

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestIntegrationACL(t *testing.T) {
	bot := newIntegrationTeobot(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	user, err := bot.ResolveMastodonUser(ctx, "it_acl_"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	discordUser, err := bot.ResolveDiscordUser(ctx, "it_acl_discord_"+suffix, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bot.MergeUsers(ctx, user.ID, discordUser.ID); err != nil {
		t.Fatal(err)
	}

	guild, otherGuild := "g_"+suffix, "g2_"+suffix
	publicCh := DiscordLocation{GuildID: guild, ChannelID: "pub_" + suffix, ScopeChannelID: "pub_" + suffix, Visibility: DiscordVisibilityPublic}
	privateCh := DiscordLocation{GuildID: guild, ChannelID: "priv_" + suffix, ScopeChannelID: "priv_" + suffix, Visibility: DiscordVisibilityPrivate}
	otherGuildCh := DiscordLocation{GuildID: otherGuild, ChannelID: "other_" + suffix, ScopeChannelID: "other_" + suffix, Visibility: DiscordVisibilityPublic}

	now := time.Now()
	mastodon := func(name string, level PrivacyLevel) Message {
		return Message{Text: name + "_" + suffix, User: user, Timestamp: now, Channel: ChannelTypeMastodon, PrivacyLevel: level}
	}
	discord := func(name string, loc *DiscordLocation) Message {
		m := Message{Text: name + "_" + suffix, User: user, Timestamp: now, Channel: ChannelTypeDiscord, PrivacyLevel: PrivacyLevelPrivate}
		if loc != nil {
			m.Discord = &DiscordMeta{MessageID: name + "_" + suffix, Location: *loc}
		}
		return m
	}
	botReply := func(m Message) Message {
		m.Text = "re_" + m.Text
		m.User = bot.BotUser()
		if m.Discord != nil {
			m.Discord = &DiscordMeta{Location: m.Discord.Location}
		}
		return m
	}

	// Each thread is a message from the user and the bot reply at the same place.
	threads := map[string][]Message{}
	for _, m := range []Message{
		mastodon("mpub", PrivacyLevelPublic),
		mastodon("mpriv", PrivacyLevelPrivate),
		discord("dpub", &publicCh),
		discord("dpriv", &privateCh),
		discord("dother", &otherGuildCh),
		discord("dunknown", nil),
	} {
		threads[strings.TrimSuffix(m.Text, "_"+suffix)] = []Message{m, botReply(m)}
	}
	// A thread mixing a public message and a private one is never used as history in public places.
	threads["mixed"] = []Message{mastodon("mixed_pub", PrivacyLevelPublic), mastodon("mixed_priv", PrivacyLevelPrivate)}
	threadNames := map[uuid.UUID]string{}
	for name, messages := range threads {
		id, err := bot.ImportThread(ctx, &Thread{Messages: messages})
		if err != nil {
			t.Fatal(err)
		}
		threadNames[id] = name
	}

	historyNames := func(dest Destination) []string {
		t.Helper()
		history, err := bot.loadConversationHistory(ctx, user, dest)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, thread := range history {
			names = append(names, threadNames[thread.ID])
		}
		slices.Sort(names)
		return names
	}
	recentNames := func(dest Destination) []string {
		t.Helper()
		recent, err := bot.repository.LoadRecentMessages(ctx, 100, 1000, func(m *Message) bool {
			return strings.Contains(m.Text, suffix) && dest.Allows(ContextRecent, m)
		})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, m := range recent {
			names = append(names, strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m.Text), "_"+suffix)))
		}
		slices.Sort(names)
		return names
	}

	testCases := []struct {
		name    string
		dest    Destination
		history []string
		recent  []string
	}{
		{
			name:    "mastodon public",
			dest:    MastodonDestination(MastodonVisibilityPublic),
			history: []string{"mpub"},
			recent:  []string{"mixed_pub", "mpub", "re_mpub"},
		},
		{
			name:    "mastodon direct",
			dest:    MastodonDestination(MastodonVisibilityDirect),
			history: []string{"mpub"},
			recent:  []string{"mixed_pub", "mpub", "re_mpub"},
		},
		{
			name:    "discord public channel",
			dest:    DiscordDestination(publicCh),
			history: []string{"dpub", "mpub"},
			recent:  []string{"dpub", "mixed_pub", "mpub", "re_dpub", "re_mpub"},
		},
		{
			name:    "discord private channel",
			dest:    DiscordDestination(privateCh),
			history: []string{"dpriv", "dpub", "mpub"},
			recent:  []string{"dpriv", "dpub", "mixed_pub", "mpub", "re_dpriv", "re_dpub", "re_mpub"},
		},
		{
			name:    "discord other guild",
			dest:    DiscordDestination(otherGuildCh),
			history: []string{"dother", "mpub"},
			recent:  []string{"dother", "mixed_pub", "mpub", "re_dother", "re_mpub"},
		},
	}
	for _, tc := range testCases {
		if got := historyNames(tc.dest); !slices.Equal(got, tc.history) {
			t.Errorf("%s: history = %v, want %v", tc.name, got, tc.history)
		}
		if got := recentNames(tc.dest); !slices.Equal(got, tc.recent) {
			t.Errorf("%s: recent = %v, want %v", tc.name, got, tc.recent)
		}
	}

	// The current thread is checked with the privacy level and the location restored from the DB.
	for id, name := range threadNames {
		messages, err := bot.repository.LoadMessagesInThread(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		switch name {
		case "mpriv":
			if err := MastodonDestination(MastodonVisibilityPublic).checkCurrentThread(messages); !errors.Is(err, ErrContextNotAllowed) {
				t.Errorf("private mastodon thread must be rejected for a public reply, got %v", err)
			}
			if err := MastodonDestination(MastodonVisibilityPrivate).checkCurrentThread(messages); err != nil {
				t.Errorf("private mastodon thread must be allowed for a followers-only reply: %v", err)
			}
		case "dpriv":
			if err := DiscordDestination(privateCh).checkCurrentThread(messages); err != nil {
				t.Errorf("private channel thread must be allowed in the channel: %v", err)
			}
			if err := DiscordDestination(publicCh).checkCurrentThread(messages); !errors.Is(err, ErrContextNotAllowed) {
				t.Errorf("private channel thread must be rejected in another channel, got %v", err)
			}
		case "dunknown":
			if err := DiscordDestination(publicCh).checkCurrentThread(messages); !errors.Is(err, ErrContextNotAllowed) {
				t.Errorf("thread with unknown location must be rejected, got %v", err)
			}
		}
	}
}

func TestIntegrationLoadRecentMessagesPaging(t *testing.T) {
	bot := newIntegrationTeobot(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	user, err := bot.ResolveMastodonUser(ctx, "it_paging_"+suffix)
	if err != nil {
		t.Fatal(err)
	}

	orig := recentMessagesPageSize
	recentMessagesPageSize = 2
	t.Cleanup(func() { recentMessagesPageSize = orig })

	// Messages in the future so that they are the most recent ones. Two of them share the timestamp.
	base := time.Now().Add(time.Hour).Truncate(time.Second)
	var messages []Message
	for i, offset := range []int{1, 2, 3, 3, 4} {
		messages = append(messages, Message{
			ID:           uuid.Must(uuid.NewV7()),
			Text:         string(rune('a'+i)) + "_" + suffix,
			User:         user,
			Timestamp:    base.Add(time.Duration(offset) * time.Second),
			Channel:      ChannelTypeMastodon,
			PrivacyLevel: PrivacyLevelPublic,
		})
	}
	if _, err := bot.ImportThread(ctx, &Thread{Messages: messages}); err != nil {
		t.Fatal(err)
	}

	recent, err := bot.repository.LoadRecentMessages(ctx, 4, 1000, func(m *Message) bool {
		// Skip "c" to make sure the filter applies across pages.
		return strings.Contains(m.Text, suffix) && !strings.HasPrefix(m.Text, "c_")
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range recent {
		got = append(got, strings.TrimSpace(m.Text)[:1])
	}
	// Newest first; ties are broken by ID descending.
	want := []string{"e", "d", "b", "a"}
	if !slices.Equal(got, want) {
		t.Errorf("recent = %v, want %v", got, want)
	}

	// The scan stops at maxScan even if not enough messages are found.
	recent, err = bot.repository.LoadRecentMessages(ctx, 4, 3, func(m *Message) bool {
		return strings.Contains(m.Text, suffix) && !strings.HasPrefix(m.Text, "c_")
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 2 {
		t.Errorf("expected 2 messages within the first 3 scanned, got %d", len(recent))
	}
}
