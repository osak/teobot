package teobot

import (
	"context"
	"slices"
	"testing"
)

func TestResponseMeta(t *testing.T) {
	testCases := []struct {
		name        string
		text        string
		postable    string
		seriousness string
		replyTo     []string
		hasMeta     bool
		wantErr     bool
	}{
		{name: "no meta", text: "hello", postable: "hello"},
		{name: "seriousness only", text: "hello\n<responseMeta>{\"seriousness\": \"LOW\"}</responseMeta>\n", postable: "hello\n", seriousness: "LOW", hasMeta: true},
		{name: "replyTo", text: "hello<responseMeta>{\"replyTo\": [\"bob\", \"carol\"]}</responseMeta>", postable: "hello", replyTo: []string{"bob", "carol"}, hasMeta: true},
		{name: "unclosed", text: "hello<responseMeta>{\"replyTo\": [\"bob\"]}", postable: "hello"},
		{name: "broken", text: "hello<responseMeta>{</responseMeta>", postable: "hello", wantErr: true},
	}
	for _, tc := range testCases {
		res := &TalkResponse{Message: Message{Text: tc.text}}
		if got := res.PostableText(context.Background()); got != tc.postable {
			t.Errorf("%s: PostableText got %q, want %q", tc.name, got, tc.postable)
		}
		meta, err := res.Meta()
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: Meta error %v, wantErr %v", tc.name, err, tc.wantErr)
			continue
		}
		if (meta != nil) != tc.hasMeta {
			t.Errorf("%s: Meta got %+v, hasMeta %v", tc.name, meta, tc.hasMeta)
			continue
		}
		if meta == nil {
			continue
		}
		if meta.Seriousness != tc.seriousness || !slices.Equal(meta.ReplyTo, tc.replyTo) {
			t.Errorf("%s: Meta got %+v", tc.name, meta)
		}
	}
}
