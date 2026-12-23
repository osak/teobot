package teobot

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/osak/teobot/internal/db"
)

func TestIntegrationTimers(t *testing.T) {
	bot := newIntegrationTeobot(t)
	ctx := t.Context()
	tx, err := bot.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	q := bot.queries.WithTx(tx)
	thread, err := q.CreateChatgptThread(ctx, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	// Isolate claims from any existing timers in the test database.
	platform := uuid.NewString()
	p := db.CreateTimerParams{
		Platform: platform, AccountID: "alice", ThreadID: thread.ID, ReplyTo: "123",
		Destination: []byte(`{}`), Reminder: "tea",
		DueAt: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true},
	}
	insert := func(want int64) {
		t.Helper()
		p.ID = uuid.New()
		if n, err := q.CreateTimer(ctx, p); err != nil || n != want {
			t.Fatalf("CreateTimer = %d, %v, want %d rows", n, err, want)
		}
	}
	insert(1)
	dueID := p.ID
	p.DueAt.Time = time.Now().Add(time.Hour)
	insert(1)
	insert(1)
	insert(0)
	p.AccountID = "bob"
	insert(1)
	p.AccountID = "alice"
	timer, err := q.ClaimDueTimer(ctx, platform)
	if err != nil || timer.ID != dueID || timer.Attempts != 1 {
		t.Fatalf("claim = %+v, %v", timer, err)
	}
	if _, err := q.ClaimDueTimer(ctx, platform); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("second claim = %v", err)
	}
	if err := q.DeleteTimer(ctx, dueID); err != nil {
		t.Fatal(err)
	}
	insert(1)
}
