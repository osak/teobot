package discord

import (
	"fmt"
	"log/slog"

	"github.com/bwmarrin/discordgo"
	"github.com/osak/teobot/internal/service/teobot"
)

// locate classifies where the message was posted and how widely it was visible at that time.
//
//   - DMs are private, scoped to the DM channel.
//   - Guild channels are public if @everyone can view the channel, and private (scoped to the channel) otherwise.
//   - Public threads, including forum and media posts, follow their parent channel and are scoped to it.
//   - Private threads are private, scoped to the thread itself.
//
// When the channel or role information cannot be obtained, the message is treated as private.
func (b *TeobotBinding) locate(m *discordgo.Message) teobot.DiscordLocation {
	loc := teobot.DiscordLocation{
		GuildID:        m.GuildID,
		ChannelID:      m.ChannelID,
		ScopeChannelID: m.ChannelID,
		Visibility:     teobot.DiscordVisibilityPrivate,
	}
	if m.GuildID == "" {
		return loc
	}

	ch, err := b.lookupChannel(m.ChannelID)
	if err != nil {
		slog.Warn("Failed to look up channel; treating the message as private", "channelID", m.ChannelID, "error", err)
		return loc
	}
	if ch.IsThread() {
		if ch.Type == discordgo.ChannelTypeGuildPrivateThread {
			return loc
		}
		loc.ScopeChannelID = ch.ParentID
		ch, err = b.lookupChannel(ch.ParentID)
		if err != nil {
			slog.Warn("Failed to look up parent channel; treating the message as private", "channelID", loc.ScopeChannelID, "error", err)
			return loc
		}
	}

	public, err := b.everyoneCanView(m.GuildID, ch)
	if err != nil {
		slog.Warn("Failed to determine channel visibility; treating the message as private", "channelID", ch.ID, "error", err)
		return loc
	}
	if public {
		loc.Visibility = teobot.DiscordVisibilityPublic
	}
	return loc
}

func (b *TeobotBinding) lookupChannel(channelID string) (*discordgo.Channel, error) {
	if b.session != nil && b.session.State != nil {
		if ch, err := b.session.State.Channel(channelID); err == nil {
			return ch, nil
		}
	}
	return b.api.Channel(channelID)
}

func (b *TeobotBinding) everyoneRole(guildID string) (*discordgo.Role, error) {
	// The @everyone role has the same ID as the guild.
	if b.session != nil && b.session.State != nil {
		if role, err := b.session.State.Role(guildID, guildID); err == nil {
			return role, nil
		}
	}
	roles, err := b.api.GuildRoles(guildID)
	if err != nil {
		return nil, err
	}
	for _, role := range roles {
		if role.ID == guildID {
			return role, nil
		}
	}
	return nil, fmt.Errorf("@everyone role not found in guild %s", guildID)
}

// everyoneCanView reports whether the @everyone role can view the channel.
// Channels in a category carry the category's overwrites themselves, so only the channel's overwrites are checked.
func (b *TeobotBinding) everyoneCanView(guildID string, ch *discordgo.Channel) (bool, error) {
	role, err := b.everyoneRole(guildID)
	if err != nil {
		return false, err
	}
	perms := role.Permissions
	for _, ow := range ch.PermissionOverwrites {
		if ow.Type == discordgo.PermissionOverwriteTypeRole && ow.ID == guildID {
			perms &^= ow.Deny
			perms |= ow.Allow
		}
	}
	if perms&discordgo.PermissionAdministrator != 0 {
		return true, nil
	}
	return perms&discordgo.PermissionViewChannel != 0, nil
}
