package teobot

import (
	"errors"
	"fmt"
)

// The ACL decides which past messages may be fed to the model as context when generating a response, so that the
// response cannot leak a message to people who could not see it.
//
// A message is classified into a SourceCategory relative to the destination where the response is posted, and the
// policy table decides whether the category is allowed for each kind of context. Anything not explicitly allowed is
// denied, including messages whose visibility is unknown.
//
// A thread is used as context only if all of its messages are allowed; a partially allowed thread is dropped as a
// whole, because the allowed messages may quote or summarize the denied ones.

// ErrContextNotAllowed is returned when the current thread contains a message that must not be shown at the
// destination. The response is not generated in that case.
var ErrContextNotAllowed = errors.New("the thread contains messages not allowed at the destination")

// ContextKind is the kind of context the message is used in.
type ContextKind int

const (
	// ContextCurrentThread is the thread the response is posted to.
	ContextCurrentThread ContextKind = iota
	// ContextUserHistory is past threads with the user the bot is talking to.
	ContextUserHistory
	// ContextRecent is recent messages of the bot with anyone.
	ContextRecent
)

func (k ContextKind) String() string {
	switch k {
	case ContextCurrentThread:
		return "current thread"
	case ContextUserHistory:
		return "user history"
	case ContextRecent:
		return "recent messages"
	}
	return fmt.Sprintf("ContextKind(%d)", int(k))
}

// SourceCategory classifies a message relative to the destination.
type SourceCategory int

const (
	// SourceUnknown is a message whose visibility cannot be determined. It is always denied.
	SourceUnknown SourceCategory = iota
	// SourceMastodonPublic is a Mastodon message visible to anyone (public or unlisted).
	SourceMastodonPublic
	// SourceMastodonPrivate is a Mastodon message with limited visibility (followers-only or direct).
	SourceMastodonPrivate
	// SourceDiscordSameScope is a Discord message posted in the same visibility scope as the destination:
	// the same channel, or a public thread under the same channel.
	SourceDiscordSameScope
	// SourceDiscordSameGuildPublic is a Discord message posted in a public channel of the destination's guild.
	SourceDiscordSameGuildPublic
	// SourceDiscordSameGuildPrivate is a Discord message posted in a private channel of the destination's guild.
	SourceDiscordSameGuildPrivate
	// SourceDiscordOther is a Discord message posted outside the destination's guild, or any Discord message when the
	// destination is not Discord.
	SourceDiscordOther
)

func (c SourceCategory) String() string {
	switch c {
	case SourceUnknown:
		return "unknown"
	case SourceMastodonPublic:
		return "mastodon public"
	case SourceMastodonPrivate:
		return "mastodon private"
	case SourceDiscordSameScope:
		return "discord same scope"
	case SourceDiscordSameGuildPublic:
		return "discord same guild public"
	case SourceDiscordSameGuildPrivate:
		return "discord same guild private"
	case SourceDiscordOther:
		return "discord other"
	}
	return fmt.Sprintf("SourceCategory(%d)", int(c))
}

// Mastodon visibilities.
const (
	MastodonVisibilityPublic   = "public"
	MastodonVisibilityUnlisted = "unlisted"
	MastodonVisibilityPrivate  = "private"
	MastodonVisibilityDirect   = "direct"
)

// Destination is where the response is posted.
type Destination struct {
	Channel ChannelType
	// MastodonVisibility is the visibility of the response on Mastodon.
	MastodonVisibility string
	// Discord is the location of the response on Discord.
	Discord DiscordLocation
}

// MastodonDestination returns the destination of a Mastodon post with the given visibility.
// Unknown visibility is treated as direct, the narrowest one.
func MastodonDestination(visibility string) Destination {
	switch visibility {
	case MastodonVisibilityPublic, MastodonVisibilityUnlisted, MastodonVisibilityPrivate, MastodonVisibilityDirect:
	default:
		visibility = MastodonVisibilityDirect
	}
	return Destination{Channel: ChannelTypeMastodon, MastodonVisibility: visibility}
}

// DiscordDestination returns the destination of a Discord post at the given location.
func DiscordDestination(location DiscordLocation) Destination {
	return Destination{Channel: ChannelTypeDiscord, Discord: location.normalized()}
}

func (d Destination) isMastodonPublic() bool {
	return d.Channel == ChannelTypeMastodon &&
		(d.MastodonVisibility == MastodonVisibilityPublic || d.MastodonVisibility == MastodonVisibilityUnlisted)
}

// PrivacyLevel is the privacy level of a message posted at the destination.
func (d Destination) PrivacyLevel() PrivacyLevel {
	switch d.Channel {
	case ChannelTypeMastodon:
		if d.isMastodonPublic() {
			return PrivacyLevelPublic
		}
	case ChannelTypeDiscord:
		if d.Discord.Visibility == DiscordVisibilityPublic {
			return PrivacyLevelPublic
		}
	}
	return PrivacyLevelPrivate
}

// Categorize classifies the message relative to the destination.
func (d Destination) Categorize(m *Message) SourceCategory {
	switch m.Channel {
	case ChannelTypeMastodon, "":
		if m.PrivacyLevel == PrivacyLevelPublic {
			return SourceMastodonPublic
		}
		return SourceMastodonPrivate
	case ChannelTypeDiscord:
		if m.Discord == nil || m.Discord.Location.ChannelID == "" {
			return SourceUnknown
		}
		if d.Channel != ChannelTypeDiscord {
			return SourceDiscordOther
		}
		src := m.Discord.Location.normalized()
		dst := d.Discord
		if src.GuildID != dst.GuildID {
			return SourceDiscordOther
		}
		if src.ScopeChannelID == dst.ScopeChannelID {
			return SourceDiscordSameScope
		}
		if src.GuildID == "" {
			// Different DM channels.
			return SourceDiscordOther
		}
		if src.Visibility == DiscordVisibilityPublic {
			return SourceDiscordSameGuildPublic
		}
		return SourceDiscordSameGuildPrivate
	}
	return SourceUnknown
}

// Allows reports whether the message may be used as the given kind of context for the destination.
func (d Destination) Allows(kind ContextKind, m *Message) bool {
	return d.allowsCategory(kind, d.Categorize(m))
}

// allowsCategory is the policy table.
func (d Destination) allowsCategory(kind ContextKind, category SourceCategory) bool {
	switch d.Channel {
	case ChannelTypeMastodon:
		switch category {
		case SourceMastodonPublic:
			return true
		case SourceMastodonPrivate:
			// A non-public post may be seen by people other than the user (other followers, or other recipients of
			// a direct message), so private messages are allowed only within the thread they belong to. The thread
			// itself is kept as narrow as its narrowest post by the caller.
			return kind == ContextCurrentThread && !d.isMastodonPublic()
		}
		// Discord messages never go to Mastodon.
		return false
	case ChannelTypeDiscord:
		switch category {
		case SourceMastodonPublic, SourceDiscordSameScope, SourceDiscordSameGuildPublic:
			return true
		}
		return false
	}
	return false
}

// AllowsAll reports whether all the messages may be used as the given kind of context for the destination.
func (d Destination) AllowsAll(kind ContextKind, messages []Message) bool {
	for i := range messages {
		if !d.Allows(kind, &messages[i]) {
			return false
		}
	}
	return true
}

// checkCurrentThread returns ErrContextNotAllowed if any of the messages must not be shown at the destination.
func (d Destination) checkCurrentThread(messages []Message) error {
	for i := range messages {
		if category := d.Categorize(&messages[i]); !d.allowsCategory(ContextCurrentThread, category) {
			return fmt.Errorf("%w: message %s is %s", ErrContextNotAllowed, messages[i].ID, category)
		}
	}
	return nil
}
