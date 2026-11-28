package mastodon

import (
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
