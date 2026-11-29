package mastodon

import (
	"slices"
	"testing"
	"time"

	"github.com/osak/teobot/internal/service/teobot"
	"github.com/r3labs/diff/v3"
)

func mustParseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestConvertToMessage(t *testing.T) {
	type testCase struct {
		status   Status
		expected teobot.Message
	}
	testCases := []testCase{
		{
			status: Status{
				ID:      "foo",
				Content: "Hello",
				Account: Account{
					Acct:        "osa_k",
					DisplayName: "osak",
				},
				Visibility: "public",
				CreatedAt:  "2026-01-22T23:45:01+09:00",
			},
			expected: teobot.Message{
				Text:         "Hello\n<metadata>\nAccount: osa_k (osak)\nPosted At: 2026-01-22T23:45:01+09:00\nVisibility: public\n</metadata>\n",
				PrivacyLevel: teobot.PrivacyLevelPublic,
				User: &teobot.User{
					Name: "osa_k",
				},
				Timestamp: mustParseTime("2026-01-22T23:45:01+09:00"),
				Channel:   teobot.ChannelTypeMastodon,
				RawMeta: map[teobot.ChannelType]any{
					teobot.ChannelTypeMastodon: map[string]string{
						"status_id": "foo",
					},
				},
			},
		},
	}

	binding := TeobotBinding{}
	for i, tc := range testCases {
		msg, err := binding.convertToMessage(&tc.status, &teobot.User{Name: "osa_k"})
		if err != nil {
			t.Errorf("failed at test %d: %+v", i, err)
		}
		changelog, err := diff.Diff(tc.expected, *msg)
		if err != nil {
			panic(err)
		}
		if len(changelog) > 0 {
			t.Errorf("%d: got %+v\ndiff:%+v", i, msg, changelog)
		}
	}
}

func TestReplyVisibility(t *testing.T) {
	testCases := []struct {
		name      string
		status    string
		ancestors []string
		expected  string
	}{
		{"no thread", "public", nil, "public"},
		{"unlisted status", "unlisted", nil, "unlisted"},
		{"public reply in followers-only thread", "public", []string{"public", "private"}, "private"},
		{"public reply in direct thread", "public", []string{"direct", "public"}, "direct"},
		{"unlisted ancestor", "public", []string{"public", "unlisted"}, "unlisted"},
		{"narrowest of the status", "direct", []string{"public"}, "direct"},
		{"unknown visibility", "public", []string{"limited"}, "direct"},
		{"empty visibility", "", nil, "direct"},
	}
	for _, tc := range testCases {
		var tree *Context
		if tc.ancestors != nil {
			tree = &Context{}
			for _, v := range tc.ancestors {
				tree.Ancestors = append(tree.Ancestors, &Status{Visibility: v})
			}
		}
		if got := replyVisibility(&Status{Visibility: tc.status}, tree); got != tc.expected {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.expected)
		}
	}
}

func TestReplyRecipients(t *testing.T) {
	binding := TeobotBinding{myAccountID: "teobot", myAccountNumericID: "1"}
	status := &Status{
		Account: Account{Acct: "alice"},
		Mentions: []Mention{
			{ID: "1", Acct: "teobot"},
			{ID: "2", Acct: "bob"},
			{ID: "3", Acct: "carol@example.com"},
			{ID: "4", Acct: "alice"},
		},
	}
	testCases := []struct {
		name      string
		status    *Status
		requested []string
		expected  []string
	}{
		{"unspecified replies to everyone mentioned", status, nil, []string{"alice", "bob", "carol@example.com"}},
		{"empty replies to the author only", status, []string{}, []string{"alice"}},
		{"subset", status, []string{"carol@example.com"}, []string{"alice", "carol@example.com"}},
		{"leading @ and case are ignored", status, []string{"@BOB"}, []string{"alice", "bob"}},
		{"not mentioned accounts are ignored", status, []string{"mallory", "bob"}, []string{"alice", "bob"}},
		{"the bot itself is ignored", status, []string{"teobot"}, []string{"alice"}},
		{"no mentions", &Status{Account: Account{Acct: "alice"}}, nil, []string{"alice"}},
	}
	for _, tc := range testCases {
		got := binding.replyRecipients(tc.status, tc.requested)
		if !slices.Equal(got, tc.expected) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.expected)
		}
	}
}

func TestRequestedRecipients(t *testing.T) {
	testCases := []struct {
		name     string
		text     string
		expected []string
	}{
		{"no meta", "hello", nil},
		{"no replyTo", `hello<responseMeta>{"seriousness": "LOW"}</responseMeta>`, nil},
		{"empty replyTo", `hello<responseMeta>{"replyTo": []}</responseMeta>`, []string{}},
		{"replyTo", `hello<responseMeta>{"seriousness": "LOW", "replyTo": ["bob"]}</responseMeta>`, []string{"bob"}},
		{"broken meta", `hello<responseMeta>{"replyTo": </responseMeta>`, nil},
	}
	for _, tc := range testCases {
		got := requestedRecipients(&teobot.TalkResponse{Message: teobot.Message{Text: tc.text}})
		if (got == nil) != (tc.expected == nil) || !slices.Equal(got, tc.expected) {
			t.Errorf("%s: got %#v, want %#v", tc.name, got, tc.expected)
		}
	}
}

func TestNormalizeStatusContentMentions(t *testing.T) {
	status := &Status{
		Content:    "<p>@teobot @bob hi</p>",
		Account:    Account{Acct: "alice", DisplayName: "Alice"},
		Visibility: "public",
		CreatedAt:  "2026-01-22T23:45:01+09:00",
		Mentions:   []Mention{{Acct: "teobot"}, {Acct: "bob"}},
	}
	expected := "hi\n<metadata>\nAccount: alice (Alice)\nPosted At: 2026-01-22T23:45:01+09:00\nVisibility: public\nMentions: teobot, bob\n</metadata>\n"
	if got := NormalizeStatusContent(status); got != expected {
		t.Errorf("got %q, want %q", got, expected)
	}
}
