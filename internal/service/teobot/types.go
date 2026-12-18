package teobot

import (
	"context"
	"maps"
	"time"

	"github.com/google/uuid"
)

type ChannelType string
type PrivacyLevel string

const (
	ChannelTypeMastodon ChannelType = "mastodon"
	ChannelTypeDiscord  ChannelType = "discord"
)
const (
	PrivacyLevelPublic  PrivacyLevel = "public"
	PrivacyLevelPrivate PrivacyLevel = "private"
)

// DiscordVisibility is how widely a Discord message was visible when it was posted.
type DiscordVisibility string

const (
	// DiscordVisibilityPublic means the message was visible to everyone in the guild.
	DiscordVisibilityPublic DiscordVisibility = "public"
	// DiscordVisibilityPrivate means the message was visible only to members of the scope channel.
	DiscordVisibilityPrivate DiscordVisibility = "private"
)

// DiscordLocation describes where a Discord message was posted.
type DiscordLocation struct {
	// GuildID is empty for DMs.
	GuildID string
	// ChannelID is the channel (or thread) where the message was posted.
	ChannelID string
	// ScopeChannelID is the channel that bounds the visibility: the parent channel for public threads (including
	// forum posts), and the channel itself otherwise (including private threads and DMs).
	ScopeChannelID string
	Visibility     DiscordVisibility
}

// normalized fills in safe defaults for missing fields: unknown visibility is treated as private,
// and a missing scope is the channel itself.
func (l DiscordLocation) normalized() DiscordLocation {
	if l.Visibility != DiscordVisibilityPublic {
		l.Visibility = DiscordVisibilityPrivate
	}
	if l.ScopeChannelID == "" {
		l.ScopeChannelID = l.ChannelID
	}
	return l
}

// DiscordMeta is the Discord-specific information of a message.
type DiscordMeta struct {
	// MessageID is the Discord message ID. It is empty when not known, e.g. for a bot response not posted yet or
	// a message loaded from the DB.
	MessageID string
	Location  DiscordLocation
}

type Thread struct {
	ID       uuid.UUID
	Messages []Message
	RawMeta  map[ChannelType]any
}

type User struct {
	ID      uuid.UUID
	Name    string
	RawMeta map[ChannelType]any
}

func (u *User) Equal(other *User) bool {
	return u.ID == other.ID &&
		u.Name == other.Name &&
		maps.Equal(u.RawMeta, other.RawMeta)
}

type Message struct {
	// TimerSource is supplied only by the platform handling a live message.
	TimerSource *TimerSource `json:"-"`
	ID          uuid.UUID
	Text        string
	ImageUrls   []string
	// TransientImageUrls are images shown to the model only when generating the response to this message.
	// Unlike ImageUrls, they are not saved, so they don't appear when the thread is continued later.
	TransientImageUrls []string
	PrivacyLevel       PrivacyLevel
	User               *User
	Timestamp          time.Time
	// Channel is the platform where the message was posted. Empty value is treated as ChannelTypeMastodon.
	Channel ChannelType
	// Discord is set for messages posted on Discord whose location is known.
	// A Discord message without it is treated as having unknown visibility.
	Discord *DiscordMeta
	RawMeta map[ChannelType]any
}

func (m *Message) Equal(other *Message) bool {
	return m.ID == other.ID &&
		m.Text == other.Text &&
		m.PrivacyLevel == other.PrivacyLevel &&
		m.User.Equal(other.User) &&
		m.Timestamp == other.Timestamp &&
		m.Channel == other.Channel &&
		(m.Discord == nil) == (other.Discord == nil) &&
		(m.Discord == nil || *m.Discord == *other.Discord) &&
		maps.Equal(m.RawMeta, other.RawMeta)
}

type Context struct {
	RunCtx context.Context
}
