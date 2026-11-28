package teobot

import (
	"errors"
	"testing"
)

func mastodonMessage(level PrivacyLevel) Message {
	return Message{Channel: ChannelTypeMastodon, PrivacyLevel: level}
}

func discordMessage(guildID, channelID, scopeChannelID string, visibility DiscordVisibility) Message {
	return Message{Channel: ChannelTypeDiscord, Discord: &DiscordMeta{Location: DiscordLocation{
		GuildID: guildID, ChannelID: channelID, ScopeChannelID: scopeChannelID, Visibility: visibility,
	}}}
}

func TestCategorize(t *testing.T) {
	// Destination: a public thread under channel "c1" in guild "g".
	discordDest := DiscordDestination(DiscordLocation{GuildID: "g", ChannelID: "thread1", ScopeChannelID: "c1", Visibility: DiscordVisibilityPublic})
	// Destination: a DM.
	dmDest := DiscordDestination(DiscordLocation{ChannelID: "dm1"})
	mastodonDest := MastodonDestination(MastodonVisibilityPublic)

	testCases := []struct {
		name     string
		dest     Destination
		message  Message
		expected SourceCategory
	}{
		{"mastodon public", discordDest, mastodonMessage(PrivacyLevelPublic), SourceMastodonPublic},
		{"mastodon private", discordDest, mastodonMessage(PrivacyLevelPrivate), SourceMastodonPrivate},
		{"mastodon without privacy level", mastodonDest, mastodonMessage(""), SourceMastodonPrivate},
		{"legacy message without channel", mastodonDest, Message{PrivacyLevel: PrivacyLevelPublic}, SourceMastodonPublic},
		{"discord without location", discordDest, Message{Channel: ChannelTypeDiscord}, SourceUnknown},
		{"discord to mastodon", mastodonDest, discordMessage("g", "c1", "c1", DiscordVisibilityPublic), SourceDiscordOther},
		{"parent channel of the thread", discordDest, discordMessage("g", "c1", "c1", DiscordVisibilityPublic), SourceDiscordSameScope},
		{"another thread under the same channel", discordDest, discordMessage("g", "thread2", "c1", DiscordVisibilityPublic), SourceDiscordSameScope},
		{"private channel is fine in itself", DiscordDestination(DiscordLocation{GuildID: "g", ChannelID: "p1", Visibility: DiscordVisibilityPrivate}),
			discordMessage("g", "p1", "p1", DiscordVisibilityPrivate), SourceDiscordSameScope},
		{"public channel in the same guild", discordDest, discordMessage("g", "c2", "c2", DiscordVisibilityPublic), SourceDiscordSameGuildPublic},
		{"private channel in the same guild", discordDest, discordMessage("g", "p1", "p1", DiscordVisibilityPrivate), SourceDiscordSameGuildPrivate},
		{"private thread under the destination channel", discordDest, discordMessage("g", "pt1", "pt1", DiscordVisibilityPrivate), SourceDiscordSameGuildPrivate},
		{"unknown visibility is private", discordDest, discordMessage("g", "c2", "c2", ""), SourceDiscordSameGuildPrivate},
		{"another guild", discordDest, discordMessage("g2", "c1", "c1", DiscordVisibilityPublic), SourceDiscordOther},
		{"DM to guild", discordDest, discordMessage("", "dm1", "dm1", DiscordVisibilityPrivate), SourceDiscordOther},
		{"same DM", dmDest, discordMessage("", "dm1", "dm1", DiscordVisibilityPrivate), SourceDiscordSameScope},
		{"another DM", dmDest, discordMessage("", "dm2", "dm2", DiscordVisibilityPrivate), SourceDiscordOther},
		{"guild to DM", dmDest, discordMessage("g", "c1", "c1", DiscordVisibilityPublic), SourceDiscordOther},
	}
	for _, tc := range testCases {
		if got := tc.dest.Categorize(&tc.message); got != tc.expected {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.expected)
		}
	}
}

func TestPolicy(t *testing.T) {
	all := []ContextKind{ContextCurrentThread, ContextUserHistory, ContextRecent}
	only := func(kinds ...ContextKind) map[ContextKind]bool {
		m := map[ContextKind]bool{}
		for _, k := range kinds {
			m[k] = true
		}
		return m
	}
	none := only()
	every := only(all...)

	discordDest := DiscordDestination(DiscordLocation{GuildID: "g", ChannelID: "c1", Visibility: DiscordVisibilityPublic})
	testCases := []struct {
		name     string
		dest     Destination
		category SourceCategory
		allowed  map[ContextKind]bool
	}{
		{"mastodon public <- mastodon public", MastodonDestination(MastodonVisibilityPublic), SourceMastodonPublic, every},
		{"mastodon unlisted <- mastodon public", MastodonDestination(MastodonVisibilityUnlisted), SourceMastodonPublic, every},
		{"mastodon public <- mastodon private", MastodonDestination(MastodonVisibilityPublic), SourceMastodonPrivate, none},
		{"mastodon unlisted <- mastodon private", MastodonDestination(MastodonVisibilityUnlisted), SourceMastodonPrivate, none},
		{"mastodon followers <- mastodon public", MastodonDestination(MastodonVisibilityPrivate), SourceMastodonPublic, every},
		{"mastodon followers <- mastodon private", MastodonDestination(MastodonVisibilityPrivate), SourceMastodonPrivate, only(ContextCurrentThread)},
		{"mastodon direct <- mastodon private", MastodonDestination(MastodonVisibilityDirect), SourceMastodonPrivate, only(ContextCurrentThread)},
		{"mastodon unknown visibility <- mastodon private", MastodonDestination("bogus"), SourceMastodonPrivate, only(ContextCurrentThread)},
		{"mastodon <- discord", MastodonDestination(MastodonVisibilityDirect), SourceDiscordOther, none},
		{"mastodon <- unknown", MastodonDestination(MastodonVisibilityDirect), SourceUnknown, none},
		{"discord <- mastodon public", discordDest, SourceMastodonPublic, every},
		{"discord <- mastodon private", discordDest, SourceMastodonPrivate, none},
		{"discord <- same scope", discordDest, SourceDiscordSameScope, every},
		{"discord <- same guild public", discordDest, SourceDiscordSameGuildPublic, every},
		{"discord <- same guild private", discordDest, SourceDiscordSameGuildPrivate, none},
		{"discord <- other", discordDest, SourceDiscordOther, none},
		{"discord <- unknown", discordDest, SourceUnknown, none},
	}
	for _, tc := range testCases {
		for _, kind := range all {
			if got := tc.dest.allowsCategory(kind, tc.category); got != tc.allowed[kind] {
				t.Errorf("%s (%s): got %v, want %v", tc.name, kind, got, tc.allowed[kind])
			}
		}
	}
}

func TestDestinationPrivacyLevel(t *testing.T) {
	testCases := []struct {
		dest     Destination
		expected PrivacyLevel
	}{
		{MastodonDestination(MastodonVisibilityPublic), PrivacyLevelPublic},
		{MastodonDestination(MastodonVisibilityUnlisted), PrivacyLevelPublic},
		{MastodonDestination(MastodonVisibilityPrivate), PrivacyLevelPrivate},
		{MastodonDestination(MastodonVisibilityDirect), PrivacyLevelPrivate},
		{MastodonDestination(""), PrivacyLevelPrivate},
		{DiscordDestination(DiscordLocation{GuildID: "g", ChannelID: "c", Visibility: DiscordVisibilityPublic}), PrivacyLevelPublic},
		{DiscordDestination(DiscordLocation{GuildID: "g", ChannelID: "c"}), PrivacyLevelPrivate},
	}
	for i, tc := range testCases {
		if got := tc.dest.PrivacyLevel(); got != tc.expected {
			t.Errorf("%d (%+v): got %s, want %s", i, tc.dest, got, tc.expected)
		}
	}
}

func TestCheckCurrentThread(t *testing.T) {
	dest := MastodonDestination(MastodonVisibilityPublic)
	allowed := []Message{mastodonMessage(PrivacyLevelPublic), mastodonMessage(PrivacyLevelPublic)}
	if err := dest.checkCurrentThread(allowed); err != nil {
		t.Errorf("public thread must be allowed: %v", err)
	}
	if !dest.AllowsAll(ContextUserHistory, allowed) {
		t.Error("public thread must be allowed as user history")
	}

	mixed := append(allowed, mastodonMessage(PrivacyLevelPrivate))
	if err := dest.checkCurrentThread(mixed); !errors.Is(err, ErrContextNotAllowed) {
		t.Errorf("thread with a private message must be rejected, got %v", err)
	}
	if dest.AllowsAll(ContextUserHistory, mixed) {
		t.Error("thread with a private message must not be allowed as user history")
	}
}
