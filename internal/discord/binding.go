package discord

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/google/uuid"
	"github.com/osak/teobot/internal/metrics"
	"github.com/osak/teobot/internal/service/teobot"
	utext "github.com/osak/teobot/internal/text"
	"github.com/osak/teobot/internal/textsplit"
)

const (
	// maxMessageLen is the max length of a message posted by the bot. Discord's limit is 2000 characters.
	maxMessageLen = 1900
	// maxReconcileDepth is the max number of ancestor messages to import when reconstructing a reply chain.
	maxReconcileDepth = 20
	// maxInlineImageBytes is the max size of an image attachment to be passed to the bot.
	maxInlineImageBytes = 5 << 20
	// typingInterval is the interval to resend typing indicator. The indicator lasts for 10 seconds.
	typingInterval = 8 * time.Second
)

// supportedImageTypes are the image types accepted by the model.
var supportedImageTypes = []string{"image/png", "image/jpeg", "image/webp", "image/gif"}

// API is the subset of Discord REST API used by the binding.
type API interface {
	ChannelMessage(channelID, messageID string, options ...discordgo.RequestOption) (*discordgo.Message, error)
	ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, options ...discordgo.RequestOption) (*discordgo.Message, error)
	ChannelTyping(channelID string, options ...discordgo.RequestOption) error
}

type Config struct {
	Token string
	// PublicGuildIDs is the list of guilds whose messages are treated as public.
	// Messages in other guilds and DMs are treated as private, so they are not shared with other users as context.
	PublicGuildIDs []string
}

type TeobotBinding struct {
	teobot       *teobot.Teobot
	session      *discordgo.Session
	api          API
	botUserID    string
	publicGuilds map[string]bool
	httpClient   *http.Client

	// mu serializes message handling, because discordgo calls handlers concurrently.
	mu sync.Mutex
}

func NewTeobotBinding(ctx context.Context, t *teobot.Teobot, cfg Config) (*TeobotBinding, error) {
	session, err := discordgo.New("Bot " + cfg.Token)
	if err != nil {
		return nil, fmt.Errorf("create discord session: %w", err)
	}
	session.Identify.Intents = discordgo.IntentsGuilds |
		discordgo.IntentsGuildMessages |
		discordgo.IntentsDirectMessages |
		discordgo.IntentsMessageContent

	me, err := session.User("@me")
	if err != nil {
		return nil, fmt.Errorf("get discord bot user: %w", err)
	}
	// Messages posted by the bot on Discord are attributed to the same user as the bot on other platforms.
	if err := t.EnsureDiscordUserMapping(ctx, me.ID, t.BotUser().ID); err != nil {
		return nil, fmt.Errorf("map discord bot user: %w", err)
	}

	publicGuilds := make(map[string]bool)
	for _, id := range cfg.PublicGuildIDs {
		publicGuilds[id] = true
	}

	return &TeobotBinding{
		teobot:       t,
		session:      session,
		api:          session,
		botUserID:    me.ID,
		publicGuilds: publicGuilds,
		httpClient:   &http.Client{Timeout: 30 * time.Second},
	}, nil
}

// Run connects to Discord gateway and responds to the incoming messages until ctx is cancelled.
func (b *TeobotBinding) Run(ctx context.Context) error {
	removeHandler := b.session.AddHandler(func(s *discordgo.Session, m *discordgo.MessageCreate) {
		b.handleMessage(ctx, m.Message)
	})
	defer removeHandler()

	if err := b.session.Open(); err != nil {
		return fmt.Errorf("open discord session: %w", err)
	}
	slog.Info("Connected to Discord", slog.String("botUserID", b.botUserID))

	<-ctx.Done()
	if err := b.session.Close(); err != nil {
		slog.Error("Failed to close discord session", "error", err)
	}
	return ctx.Err()
}

func (b *TeobotBinding) handleMessage(ctx context.Context, m *discordgo.Message) {
	if !b.shouldRespond(m) {
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() != nil {
		return
	}

	slog.Info("Processing discord message", slog.String("messageID", m.ID), slog.String("channelID", m.ChannelID))
	if err := b.ReplyAndPost(ctx, m); err != nil {
		slog.Error("Failed to reply to the discord message", "messageID", m.ID, "error", err)
		metrics.NoticeError(ctx, err)
	}
}

// shouldRespond reports whether the bot should respond to the message.
// The bot responds to DMs, messages mentioning the bot, and replies to the bot's messages.
func (b *TeobotBinding) shouldRespond(m *discordgo.Message) bool {
	if m.Author == nil || m.Author.ID == b.botUserID || m.Author.Bot {
		return false
	}
	if m.Type != discordgo.MessageTypeDefault && m.Type != discordgo.MessageTypeReply {
		return false
	}
	if m.GuildID == "" {
		return true
	}
	for _, u := range m.Mentions {
		if u.ID == b.botUserID {
			return true
		}
	}
	if isReply(m) && m.ReferencedMessage != nil && m.ReferencedMessage.Author != nil &&
		m.ReferencedMessage.Author.ID == b.botUserID {
		return true
	}
	return false
}

func isReply(m *discordgo.Message) bool {
	return m.MessageReference != nil &&
		m.MessageReference.Type == discordgo.MessageReferenceTypeDefault &&
		m.MessageReference.MessageID != ""
}

func (b *TeobotBinding) privacyLevel(m *discordgo.Message) teobot.PrivacyLevel {
	if m.GuildID != "" && b.publicGuilds[m.GuildID] {
		return teobot.PrivacyLevelPublic
	}
	return teobot.PrivacyLevelPrivate
}

func (b *TeobotBinding) resolveUser(ctx context.Context, author *discordgo.User) (*teobot.User, error) {
	return b.teobot.ResolveDiscordUser(ctx, author.ID, author.Username)
}

var leadingMentionsRe = regexp.MustCompile(`^\s*(@[A-Za-z0-9_.]+\s*)+`)

// describeLocation returns a human readable description of where the message was posted.
func (b *TeobotBinding) describeLocation(m *discordgo.Message) string {
	if m.GuildID == "" {
		return "DM"
	}
	location := "guild channel"
	if b.session == nil || b.session.State == nil {
		return location
	}
	if ch, err := b.session.State.Channel(m.ChannelID); err == nil && ch.Name != "" {
		location = "#" + ch.Name
	}
	if g, err := b.session.State.Guild(m.GuildID); err == nil && g.Name != "" {
		location += " (" + g.Name + ")"
	}
	return location
}

func (b *TeobotBinding) convertToMessage(ctx context.Context, m *discordgo.Message, user *teobot.User) *teobot.Message {
	isBot := m.Author != nil && m.Author.ID == b.botUserID

	text := m.ContentWithMentionsReplaced()
	var imageUrls []string
	if !isBot {
		text = leadingMentionsRe.ReplaceAllString(text, "")
		privacy := b.privacyLevel(m)
		text += "\n<metadata>\n"
		text += fmt.Sprintf("Account: %s (%s)\n", m.Author.Username, m.Author.DisplayName())
		text += fmt.Sprintf("Posted At: %s\n", m.Timestamp.Format(time.RFC3339))
		text += fmt.Sprintf("Location: %s\n", b.describeLocation(m))
		text += fmt.Sprintf("Visibility: %s\n", privacy)
		text += "</metadata>\n"
		imageUrls = b.collectImages(ctx, m)
	}

	return &teobot.Message{
		Text:         text,
		ImageUrls:    imageUrls,
		PrivacyLevel: b.privacyLevel(m),
		User:         user,
		Timestamp:    m.Timestamp,
		Channel:      teobot.ChannelTypeDiscord,
		RawMeta: map[teobot.ChannelType]any{
			teobot.ChannelTypeDiscord: map[string]string{
				"message_id": m.ID,
				"channel_id": m.ChannelID,
			},
		},
	}
}

// collectImages returns image attachments of the message as data URLs.
// Discord attachment URLs expire after a while, so the images are inlined instead of keeping their URLs; otherwise
// continuing an old thread would fail because the model cannot fetch the images in the thread.
func (b *TeobotBinding) collectImages(ctx context.Context, m *discordgo.Message) []string {
	var urls []string
	for _, att := range m.Attachments {
		contentType, _, _ := strings.Cut(att.ContentType, ";")
		if !slices.Contains(supportedImageTypes, strings.TrimSpace(contentType)) {
			continue
		}
		if att.Size > maxInlineImageBytes {
			slog.Warn("Skipping too large image", "attachmentID", att.ID, "size", att.Size)
			continue
		}
		dataURL, err := b.fetchAsDataURL(ctx, att.URL, contentType)
		if err != nil {
			slog.Warn("Failed to fetch image attachment", "attachmentID", att.ID, "error", err)
			continue
		}
		urls = append(urls, dataURL)
	}
	return urls
}

func (b *TeobotBinding) fetchAsDataURL(ctx context.Context, url string, contentType string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	res, err := b.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("unexpected status %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxInlineImageBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxInlineImageBytes {
		return "", fmt.Errorf("image is larger than %d bytes", maxInlineImageBytes)
	}
	return "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// fetchParent returns the message that m replies to, or nil if m is not a reply.
func (b *TeobotBinding) fetchParent(m *discordgo.Message) (*discordgo.Message, error) {
	if !isReply(m) {
		return nil, nil
	}
	if m.ReferencedMessage != nil {
		return m.ReferencedMessage, nil
	}
	channelID := m.MessageReference.ChannelID
	if channelID == "" {
		channelID = m.ChannelID
	}
	return b.api.ChannelMessage(channelID, m.MessageReference.MessageID)
}

// findReplyTarget returns the teobot message that m replies to.
// If the reply chain is not known to teobot yet, the unknown part of the chain is imported to the DB.
// Returns nil if m is not a reply or the parent message is not available.
func (b *TeobotBinding) findReplyTarget(ctx context.Context, m *discordgo.Message) (*teobot.Message, error) {
	// Walk up the reply chain until reaching a message known to teobot.
	var chain []*discordgo.Message
	var anchor *teobot.Message
	cur, err := b.fetchParent(m)
	if err != nil {
		slog.Warn("Failed to fetch the parent message; starting a new thread", "messageID", m.ID, "error", err)
		return nil, nil
	}
	for cur != nil {
		known, err := b.teobot.FindMessageByDiscordMessageID(ctx, cur.ID)
		if err != nil {
			return nil, fmt.Errorf("find message by discord message id %s: %w", cur.ID, err)
		}
		if known != nil {
			anchor = known
			break
		}
		if len(chain) >= maxReconcileDepth {
			break
		}
		chain = append(chain, cur)
		cur, err = b.fetchParent(cur)
		if err != nil {
			slog.Warn("Failed to fetch an ancestor message; truncating the chain", "messageID", chain[len(chain)-1].ID, "error", err)
			break
		}
	}
	if len(chain) == 0 {
		return anchor, nil
	}

	// Import unknown messages in chronological order.
	slog.Info("Reconciling discord reply chain", slog.Int("unknownMessages", len(chain)), slog.Bool("hasAnchor", anchor != nil))
	var messages []teobot.Message
	for i := len(chain) - 1; i >= 0; i-- {
		dm := chain[i]
		if dm.Author == nil {
			continue
		}
		user, err := b.resolveUser(ctx, dm.Author)
		if err != nil {
			slog.Error("Failed to resolve discord user", "userID", dm.Author.ID, "messageID", dm.ID, "error", err)
			continue
		}
		message := b.convertToMessage(ctx, dm, user)
		message.ID = uuid.Must(uuid.NewV7())
		messages = append(messages, *message)
	}
	if len(messages) == 0 {
		return anchor, nil
	}

	if anchor != nil {
		if _, err := b.teobot.ExtendThread(ctx, anchor.ID, messages); err != nil {
			return nil, fmt.Errorf("extend thread: %w", err)
		}
	} else {
		if _, err := b.teobot.ImportThread(ctx, &teobot.Thread{Messages: messages}); err != nil {
			return nil, fmt.Errorf("import thread: %w", err)
		}
	}
	return &messages[len(messages)-1], nil
}

func (b *TeobotBinding) GenerateResponse(ctx context.Context, m *discordgo.Message) (*teobot.TalkResponse, error) {
	var replyToMessageID uuid.UUID
	replyTo, err := b.findReplyTarget(ctx, m)
	if err != nil {
		return nil, err
	}
	if replyTo != nil {
		replyToMessageID = replyTo.ID
	}

	user, err := b.resolveUser(ctx, m.Author)
	if err != nil {
		return nil, fmt.Errorf("resolve user: %w", err)
	}
	slog.Info(fmt.Sprintf("resolved user: %v", *user))

	message := b.convertToMessage(ctx, m, user)
	return b.teobot.Talk(ctx, replyToMessageID, message)
}

// keepTyping shows the typing indicator in the channel until the returned function is called.
func (b *TeobotBinding) keepTyping(channelID string) func() {
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(typingInterval)
		defer ticker.Stop()
		for {
			if err := b.api.ChannelTyping(channelID); err != nil {
				slog.Debug("Failed to send typing indicator", "error", err)
			}
			select {
			case <-done:
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { close(done) }
}

func (b *TeobotBinding) postReply(ctx context.Context, response *teobot.TalkResponse, replyTo *discordgo.Message) ([]*discordgo.Message, error) {
	content := strings.TrimSpace(response.PostableText(ctx))
	if content == "" {
		return nil, errors.New("empty response")
	}

	texts := []*utext.Text{utext.New(content)}
	if texts[0].Len() > maxMessageLen {
		var err error
		texts, err = textsplit.NewTextSplitService(nil).SplitText(texts[0], maxMessageLen)
		if err != nil {
			return nil, fmt.Errorf("split text: %w", err)
		}
	}

	// Post messages in the reply chain
	var posted []*discordgo.Message
	ref := replyTo
	for i, text := range texts {
		msg, err := b.api.ChannelMessageSendComplex(replyTo.ChannelID, &discordgo.MessageSend{
			Content:   text.String(),
			Reference: ref.SoftReference(),
			// Never ping anyone except the author of the message being replied to.
			AllowedMentions: &discordgo.MessageAllowedMentions{
				Parse:       []discordgo.AllowedMentionType{},
				RepliedUser: i == 0,
			},
		})
		if err != nil {
			return posted, fmt.Errorf("send message: %w", err)
		}
		posted = append(posted, msg)
		ref = msg
	}
	return posted, nil
}

func (b *TeobotBinding) ReplyAndPost(ctx context.Context, m *discordgo.Message) error {
	stopTyping := b.keepTyping(m.ChannelID)
	res, err := b.GenerateResponse(ctx, m)
	stopTyping()
	if err != nil {
		return err
	}

	posted, err := b.postReply(ctx, res, m)
	// Record whatever has been posted, so that replies to them can be traced back to the thread.
	if len(posted) > 0 {
		ids := make([]string, len(posted))
		for i, p := range posted {
			ids[i] = p.ID
		}
		if recErr := b.teobot.RecordDiscordMessageIDs(ctx, res.Message.ID, m.ChannelID, ids...); recErr != nil {
			return errors.Join(err, fmt.Errorf("record discord message ids: %w", recErr))
		}
	}
	return err
}
