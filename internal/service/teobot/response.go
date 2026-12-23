package teobot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/osak/teobot/internal/metrics"
)

// ResponseMeta is the metadata the model attaches to the end of the response in <responseMeta>...</responseMeta>.
type ResponseMeta struct {
	Timer       json.RawMessage `json:"timer,omitempty"`
	Seriousness string          `json:"seriousness,omitempty"`
	// ReplyTo is the list of accounts the response should be addressed to, in addition to the author of the message
	// being replied to. nil means the model didn't specify it.
	ReplyTo []string `json:"replyTo,omitempty"`
}

// splitResponseMeta splits the response text into the postable part and the content of the trailing
// <responseMeta>...</responseMeta> section. metaStr is empty if the closing tag is missing.
// NOTE: Current code assumes that this section will only appear in the end of the response.
func splitResponseMeta(content string) (text string, metaStr string, found bool) {
	idx := strings.LastIndex(content, "<responseMeta>")
	if idx < 0 {
		return content, "", false
	}
	endIdx := strings.LastIndex(content, "</responseMeta>")
	if endIdx > idx {
		metaStr = strings.TrimSpace(content[idx+len("<responseMeta>") : endIdx])
	}
	return content[:idx], metaStr, true
}

// Meta parses the <responseMeta>...</responseMeta> section of the response.
// Returns nil without an error if the response has no meta section.
func (r *TalkResponse) Meta() (*ResponseMeta, error) {
	_, metaStr, found := splitResponseMeta(r.Message.Text)
	if !found || metaStr == "" {
		return nil, nil
	}
	var meta ResponseMeta
	if err := json.Unmarshal([]byte(metaStr), &meta); err != nil {
		return nil, fmt.Errorf("failed to parse responseMeta: %w", err)
	}
	return &meta, nil
}

// PostableText returns the text of the response to be shown to users, stripping the trailing
// <responseMeta>...</responseMeta> section. Metrics derived from the meta section are recorded as a side effect.
func (r *TalkResponse) PostableText(ctx context.Context) string {
	text, _, _ := splitResponseMeta(r.Message.Text)

	meta, err := r.Meta()
	if err != nil {
		// Non-fatal, but record an error metric
		metrics.NoticeError(ctx, err)
	}
	if meta != nil && meta.Seriousness != "" {
		switch strings.ToUpper(meta.Seriousness) {
		case "LOW":
			metrics.RecordCount1("teobot/seriousness/LOW")
		case "MED":
			metrics.RecordCount1("teobot/seriousness/MED")
		case "HIGH":
			metrics.RecordCount1("teobot/seriousness/HIGH")
		default:
			metrics.RecordCount1("teobot/seriousness/UNKNOWN")
		}
	}
	return text
}
