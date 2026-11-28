package main

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/osak/teobot/internal/config"
	"github.com/osak/teobot/internal/db"
	"github.com/osak/teobot/internal/discord"
	"github.com/osak/teobot/internal/mastodon"
	"github.com/osak/teobot/internal/service/chatgpt"
	"github.com/osak/teobot/internal/service/teobot"
	pgxUUID "github.com/vgarvardt/pgx-google-uuid/v5"
)

type app struct {
	env     *config.Env
	teobot  *teobot.Teobot
	queries *db.Queries
	pool    *pgxpool.Pool
}

func NewApp() (*app, error) {
	env := config.LoadEnvFromOS()
	chatGpt := chatgpt.New(env.ChatGPTAPIKey)

	pgxConfig, err := pgxpool.ParseConfig(env.DBConnectionString)
	if err != nil {
		return nil, fmt.Errorf("failed to parse database connection string: %w", err)
	}
	pgxConfig.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		pgxUUID.Register(conn.TypeMap())
		return nil
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), pgxConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create connection pool: %w", err)
	}
	queries := db.New(pool)

	ctx := context.Background()
	t, err := teobot.New(ctx, chatGpt, queries, pool)
	if err != nil {
		return nil, err
	}

	return &app{
		env:     env,
		teobot:  t,
		queries: queries,
		pool:    pool,
	}, nil
}

func (app *app) runMastodon(ctx context.Context) error {
	env := app.env
	m := mastodon.NewClient(env.MastodonBaseURL, env.MastodonClientKey, env.MastodonClientSecret, env.MastodonAccessToken)
	binding, err := mastodon.NewTeobotBinding(app.teobot, m, env.TeokureStoragePath, app.queries, app.pool)
	if err != nil {
		return err
	}

	for {
		slog.Info("Processing new replies...")
		if err := binding.Run(ctx); err != nil {
			slog.Error("Failed to process new replies", "error", err)
		}

		slog.Info("Done. Waiting for 30 seconds before next check...")
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(30 * time.Second):
			// Continue
		}
	}
}

func (app *app) runDiscord(ctx context.Context) error {
	var publicGuildIDs []string
	for _, id := range strings.Split(app.env.DiscordPublicGuildIDs, ",") {
		if id = strings.TrimSpace(id); id != "" {
			publicGuildIDs = append(publicGuildIDs, id)
		}
	}
	binding, err := discord.NewTeobotBinding(ctx, app.teobot, discord.Config{
		Token:          app.env.DiscordBotToken,
		PublicGuildIDs: publicGuildIDs,
	})
	if err != nil {
		return err
	}
	return binding.Run(ctx)
}

// runServer runs the bindings for all configured platforms until SIGINT/SIGTERM.
// A failure in one platform doesn't stop the others.
func (app *app) runServer() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	runners := map[string]func(context.Context) error{}
	if app.env.MastodonAccessToken != "" {
		runners["mastodon"] = app.runMastodon
	}
	if app.env.DiscordBotToken != "" {
		runners["discord"] = app.runDiscord
	}
	if len(runners) == 0 {
		return errors.New("no platform is configured (set MASTODON_ACCESS_TOKEN and/or DISCORD_BOT_TOKEN)")
	}

	var wg sync.WaitGroup
	for name, run := range runners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slog.Info("Starting binding", "platform", name)
			if err := run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				slog.Error("Binding stopped", "platform", name, "error", err)
			}
		}()
	}
	wg.Wait()
	return nil
}

func (app *app) doShowUser(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: show-user <user-ref>")
	}
	summary, err := app.teobot.FindUserByRef(context.Background(), args[0])
	if err != nil {
		return err
	}
	fmt.Println(summary)
	return nil
}

func (app *app) doMergeUsers(args []string) error {
	fs := flag.NewFlagSet("merge-users", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "Actually merge the users. Without this flag, only shows what will be merged.")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), `usage: merge-users [-yes] <into-user-ref> <from-user-ref>

Merges <from-user-ref> into <into-user-ref>. All accounts and messages of the "from" user are moved
to the "into" user, and the "from" user is deleted. This cannot be undone.

User reference is one of:
  <uuid>, id:<uuid>          users.id
  mastodon:<acct>            Mastodon account (e.g. mastodon:osa_k)
  discord:<user id>          Discord user ID (e.g. discord:123456789012345678)`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		fs.Usage()
		return fmt.Errorf("expected 2 arguments, got %d", fs.NArg())
	}

	ctx := context.Background()
	into, err := app.teobot.FindUserByRef(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	from, err := app.teobot.FindUserByRef(ctx, fs.Arg(1))
	if err != nil {
		return err
	}
	fmt.Printf("into: %s\n", into)
	fmt.Printf("from: %s\n", from)
	if !*yes {
		fmt.Println("Dry run. Re-run with -yes to merge.")
		return nil
	}

	merged, err := app.teobot.MergeUsers(ctx, into.User.ID, from.User.ID)
	if err != nil {
		return err
	}
	fmt.Printf("merged: %s\n", merged)
	return nil
}

func (app *app) doTalk(args []string) error {
	fs := flag.NewFlagSet("talk", flag.ContinueOnError)
	replyToStr := fs.String("reply-to", "", "Reply to message ID")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var message teobot.Message
	if err := json.Unmarshal([]byte(fs.Arg(0)), &message); err != nil {
		return err
	}

	slog.Info("Reply to", "replyToStr", *replyToStr)
	var replyTo uuid.UUID
	if *replyToStr != "" {
		replyTo = uuid.MustParse(*replyToStr)
	}

	resp, err := app.teobot.Talk(context.Background(), replyTo, &message)
	if err != nil {
		return err
	}

	return json.MarshalWrite(os.Stdout, resp, jsontext.WithIndent("  "))
}

func main() {
	// Configure global logger
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	app, err := NewApp()
	if err != nil {
		panic(err)
	}

	cmd := os.Args[1]
	subArgs := os.Args[2:]

	switch cmd {
	case "talk":
		err = app.doTalk(subArgs)
	case "server":
		err = app.runServer()
	case "show-user":
		err = app.doShowUser(subArgs)
	case "merge-users":
		err = app.doMergeUsers(subArgs)
	default:
		slog.Error(fmt.Sprintf("Unknown command: %q", cmd))
	}
	if err != nil {
		panic(err)
	}
}
