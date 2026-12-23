package teobot

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/osak/teobot/internal/db"
)

type fakeTimerStore struct {
	created []db.CreateTimerParams
	full    bool
	due     []db.Timer
	deleted []uuid.UUID
}

func (s *fakeTimerStore) CreateTimer(_ context.Context, p db.CreateTimerParams) (int64, error) {
	if s.full {
		return 0, nil
	}
	s.created = append(s.created, p)
	return 1, nil
}

func (s *fakeTimerStore) ClaimDueTimer(_ context.Context, platform string) (db.Timer, error) {
	for i, timer := range s.due {
		if timer.Platform == platform {
			s.due = slices.Delete(s.due, i, i+1)
			return timer, nil
		}
	}
	return db.Timer{}, pgx.ErrNoRows
}

func (s *fakeTimerStore) DeleteTimer(_ context.Context, id uuid.UUID) error {
	s.deleted = append(s.deleted, id)
	return nil
}

func TestScheduleTimer(t *testing.T) {
	source := &TimerSource{AccountID: "alice", ReplyTo: "123"}
	dest := DiscordDestination(DiscordLocation{GuildID: "guild", ChannelID: "thread", ScopeChannelID: "parent", Visibility: DiscordVisibilityPrivate})
	thread := uuid.New()
	now := time.Now()
	for _, tc := range []struct {
		seconds string
		delay   time.Duration
		full    bool
	}{
		{"1", time.Second, false}, {"2592000", maxTimerDelay, false}, {"2592001", 0, false},
		{"0", 0, false}, {"-1", 0, false}, {"9223372036854775807", 0, false}, {"1.5", 0, false}, {"60", 0, true},
	} {
		t.Run(tc.seconds, func(t *testing.T) {
			store := &fakeTimerStore{full: tc.full}
			res := &TalkResponse{Message: Message{Timestamp: now, Text: `OK<responseMeta>{"timer":{"seconds":` + tc.seconds + `,"reminder":"tea","accountID":"bob"}}</responseMeta>`}}
			if err := scheduleTimer(t.Context(), store, source, thread, dest, res); err != nil {
				t.Fatal(err)
			}
			if tc.delay == 0 {
				if len(store.created) != 0 || strings.Contains(res.Message.Text, "OK") {
					t.Fatalf("unexpected acceptance: %+v", res)
				}
				if tc.full && !strings.Contains(res.Message.Text, "3件") {
					t.Fatal(res.Message.Text)
				}
				return
			}
			if len(store.created) != 1 {
				t.Fatalf("created %d timers", len(store.created))
			}
			got := store.created[0]
			var location Destination
			if err := json.Unmarshal(got.Destination, &location); err != nil {
				t.Fatal(err)
			}
			if location != dest || got.Platform != "discord" || got.AccountID != "alice" || got.ReplyTo != "123" || got.ThreadID != thread || got.Reminder != "tea" || !got.DueAt.Valid || !got.DueAt.Time.Equal(now.Add(tc.delay)) {
				t.Fatalf("unexpected timer: %+v", got)
			}
		})
	}
}

func TestProcessTimers(t *testing.T) {
	retry, success, exhausted := uuid.New(), uuid.New(), uuid.New()
	store := &fakeTimerStore{due: []db.Timer{
		{Platform: "discord", ID: uuid.New()},
		{Platform: "mastodon", ID: retry, Attempts: 1},
		{Platform: "mastodon", ID: success, Attempts: 1},
		{Platform: "mastodon", ID: exhausted, Attempts: 3},
	}}
	var fired []uuid.UUID
	processTimers(t.Context(), store, ChannelTypeMastodon, func(timer db.Timer) error {
		fired = append(fired, timer.ID)
		if timer.ID != success {
			return errors.New("delivery failed")
		}
		return nil
	})
	if !slices.Equal(fired, []uuid.UUID{retry, success, exhausted}) || !slices.Equal(store.deleted, []uuid.UUID{success, exhausted}) {
		t.Fatalf("fired %v, deleted %v", fired, store.deleted)
	}
}
