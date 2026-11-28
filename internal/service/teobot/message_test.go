package teobot

import (
	"slices"
	"testing"

	"github.com/osak/teobot/internal/service/chatgpt"
)

func TestToInputText(t *testing.T) {
	type testCase struct {
		message  Message
		expected string
	}
	testCases := []testCase{
		{
			message: Message{
				Text: "test1",
				RawMeta: map[ChannelType]any{
					ChannelTypeMastodon: "Account: osak\nPosted At: 2026-01-01T12:34:56+09:00",
				},
			},
			expected: "test1\n<metadata channel=\"mastodon\">\nAccount: osak\nPosted At: 2026-01-01T12:34:56+09:00\n</metadata>\n",
		},
	}

	for i, tc := range testCases {
		res := tc.message.ToInputText()
		if res != tc.expected {
			t.Errorf("%d: text mismatch; expected %s, got %s", i, tc.expected, res)
		}
	}
}

func TestToChatGptMessageIncludesTransientImages(t *testing.T) {
	m := Message{Text: "hi", ImageUrls: []string{"saved"}, TransientImageUrls: []string{"transient"}}
	var got []string
	for _, c := range m.ToChatGptMessage(chatgpt.RoleUser).Content {
		if img, ok := c.(chatgpt.InputImage); ok {
			got = append(got, img.ImageUrl)
		}
	}
	if want := []string{"saved", "transient"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
