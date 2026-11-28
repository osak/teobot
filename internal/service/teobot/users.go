package teobot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/osak/teobot/internal/db"
)

// Users in DB are independent of the platform accounts. Each platform account (Mastodon account, Discord user, ...)
// is associated with a user through a mapping table (mastodon_user_mappings, discord_user_mappings, ...).
// When a platform account is seen for the first time, a new user is created for it. Users can be merged later
// by MergeUsers so that multiple platform accounts share the same user (and thus the same conversation history).

// ResolveMastodonUser returns the user associated with the Mastodon account, creating one if not exists.
func (t *Teobot) ResolveMastodonUser(ctx context.Context, acct string) (*User, error) {
	return t.getOrCreateUser(ctx, acct,
		func(q *db.Queries) (db.User, error) {
			return q.GetUserByMastodonAccountId(ctx, acct)
		},
		func(q *db.Queries, userID uuid.UUID) error {
			return q.CreateMastodonUserMapping(ctx, db.CreateMastodonUserMappingParams{
				MastodonAccountID: acct,
				UserID:            userID,
			})
		},
	)
}

// ResolveDiscordUser returns the user associated with the Discord user, creating one if not exists.
// name is used as the user name only when a new user is created.
func (t *Teobot) ResolveDiscordUser(ctx context.Context, discordUserID string, name string) (*User, error) {
	return t.getOrCreateUser(ctx, name,
		func(q *db.Queries) (db.User, error) {
			return q.GetUserByDiscordUserId(ctx, discordUserID)
		},
		func(q *db.Queries, userID uuid.UUID) error {
			return q.CreateDiscordUserMapping(ctx, db.CreateDiscordUserMappingParams{
				DiscordUserID: discordUserID,
				UserID:        userID,
			})
		},
	)
}

// EnsureDiscordUserMapping associates the Discord user with the given existing user if the Discord user is not
// associated with any user yet. If it is already associated with another user, returns an error.
func (t *Teobot) EnsureDiscordUserMapping(ctx context.Context, discordUserID string, userID uuid.UUID) error {
	return t.repository.WithTransactionInLevel(ctx, pgx.Serializable, func(ctx context.Context) error {
		tx, _ := txFromContext(ctx)
		qtx := t.queries.WithTx(tx)
		row, err := qtx.GetUserByDiscordUserId(ctx, discordUserID)
		if err == nil {
			if row.ID != userID {
				return fmt.Errorf("discord user %s is already associated with user %s", discordUserID, row.ID)
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return qtx.CreateDiscordUserMapping(ctx, db.CreateDiscordUserMappingParams{
			DiscordUserID: discordUserID,
			UserID:        userID,
		})
	})
}

func (t *Teobot) getOrCreateUser(
	ctx context.Context,
	name string,
	find func(q *db.Queries) (db.User, error),
	createMapping func(q *db.Queries, userID uuid.UUID) error,
) (*User, error) {
	var user *User
	err := t.repository.WithTransactionInLevel(ctx, pgx.Serializable, func(ctx context.Context) error {
		tx, _ := txFromContext(ctx)
		qtx := t.queries.WithTx(tx)
		row, err := find(qtx)
		if err == nil {
			user = &User{ID: row.ID, Name: row.Name}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		newUser := User{
			ID:   uuid.Must(uuid.NewV7()),
			Name: name,
		}
		if err := qtx.CreateUser(ctx, db.CreateUserParams{ID: newUser.ID, Name: newUser.Name}); err != nil {
			return fmt.Errorf("create user: %w", err)
		}
		if err := createMapping(qtx, newUser.ID); err != nil {
			return fmt.Errorf("create user mapping: %w", err)
		}
		user = &newUser
		return nil
	})
	if err != nil {
		return nil, err
	}
	return user, nil
}

// UserSummary describes a user and the platform accounts associated with it.
type UserSummary struct {
	User             User
	MastodonAccounts []string
	DiscordUserIDs   []string
	MessageCount     int64
}

func (s *UserSummary) String() string {
	return fmt.Sprintf("%s (name=%q, mastodon=%v, discord=%v, messages=%d)",
		s.User.ID, s.User.Name, s.MastodonAccounts, s.DiscordUserIDs, s.MessageCount)
}

// FindUserByRef finds a user by a reference string. Accepted forms are:
//   - "<uuid>" or "id:<uuid>": users.id
//   - "mastodon:<acct>": Mastodon account (e.g. "mastodon:osa_k")
//   - "discord:<discord user id>": Discord user ID (snowflake)
func (t *Teobot) FindUserByRef(ctx context.Context, ref string) (*UserSummary, error) {
	kind, value, found := strings.Cut(ref, ":")
	if !found {
		kind, value = "id", ref
	}

	var row db.User
	var err error
	switch kind {
	case "id":
		id, perr := uuid.Parse(value)
		if perr != nil {
			return nil, fmt.Errorf("invalid user id %q: %w", value, perr)
		}
		row, err = t.queries.GetUserById(ctx, id)
	case "mastodon":
		row, err = t.queries.GetUserByMastodonAccountId(ctx, value)
	case "discord":
		row, err = t.queries.GetUserByDiscordUserId(ctx, value)
	default:
		return nil, fmt.Errorf("unknown user reference kind %q (expected id, mastodon or discord)", kind)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("user %q not found", ref)
		}
		return nil, err
	}
	return t.describeUser(ctx, t.queries, row)
}

func (t *Teobot) describeUser(ctx context.Context, q *db.Queries, row db.User) (*UserSummary, error) {
	summary := UserSummary{User: User{ID: row.ID, Name: row.Name}}

	mastodonMappings, err := q.ListMastodonUserMappingsByUserId(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("list mastodon mappings: %w", err)
	}
	for _, m := range mastodonMappings {
		summary.MastodonAccounts = append(summary.MastodonAccounts, m.MastodonAccountID)
	}

	discordMappings, err := q.ListDiscordUserMappingsByUserId(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("list discord mappings: %w", err)
	}
	for _, m := range discordMappings {
		summary.DiscordUserIDs = append(summary.DiscordUserIDs, m.DiscordUserID)
	}

	summary.MessageCount, err = q.CountChatgptMessagesByUserId(ctx, pgtype.UUID{Bytes: row.ID, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("count messages: %w", err)
	}
	return &summary, nil
}

// MergeUsers merges the user `fromID` into `intoID`. All platform accounts and messages associated with `fromID`
// are reassigned to `intoID`, and `fromID` is deleted. The name of `intoID` is kept.
// The bot user cannot be either side of a merge.
// Returns the summary of the merged user.
func (t *Teobot) MergeUsers(ctx context.Context, intoID, fromID uuid.UUID) (*UserSummary, error) {
	if intoID == fromID {
		return nil, fmt.Errorf("cannot merge a user into itself")
	}
	// Merging involving the bot user would make human messages be treated as the bot's (or vice versa).
	if fromID == t.user.ID || intoID == t.user.ID {
		return nil, fmt.Errorf("cannot merge the bot user with another user")
	}

	var summary *UserSummary
	err := t.repository.WithTransactionInLevel(ctx, pgx.Serializable, func(ctx context.Context) error {
		tx, _ := txFromContext(ctx)
		qtx := t.queries.WithTx(tx)

		into, err := qtx.GetUserById(ctx, intoID)
		if err != nil {
			return fmt.Errorf("get user %s: %w", intoID, err)
		}
		if _, err := qtx.GetUserById(ctx, fromID); err != nil {
			return fmt.Errorf("get user %s: %w", fromID, err)
		}

		if _, err := qtx.ReassignMastodonUserMappings(ctx, db.ReassignMastodonUserMappingsParams{
			ToUserID: intoID, FromUserID: fromID,
		}); err != nil {
			return fmt.Errorf("reassign mastodon mappings: %w", err)
		}
		if _, err := qtx.ReassignDiscordUserMappings(ctx, db.ReassignDiscordUserMappingsParams{
			ToUserID: intoID, FromUserID: fromID,
		}); err != nil {
			return fmt.Errorf("reassign discord mappings: %w", err)
		}
		if _, err := qtx.ReassignChatgptMessagesUser(ctx, db.ReassignChatgptMessagesUserParams{
			ToUserID:   pgtype.UUID{Bytes: intoID, Valid: true},
			FromUserID: pgtype.UUID{Bytes: fromID, Valid: true},
		}); err != nil {
			return fmt.Errorf("reassign messages: %w", err)
		}
		if err := qtx.DeleteUser(ctx, fromID); err != nil {
			return fmt.Errorf("delete user %s: %w", fromID, err)
		}

		summary, err = t.describeUser(ctx, qtx, into)
		return err
	})
	if err != nil {
		return nil, err
	}
	return summary, nil
}
