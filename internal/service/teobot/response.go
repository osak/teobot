package teobot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/osak/teobot/internal/metrics"
)

// PostableText returns the text of the response to be shown to users, stripping the trailing
// <responseMeta>...</responseMeta> section. Metrics derived from the meta section are recorded as a side effect.
// NOTE: Current code assumes that this section will only appear in the end of the response.
func (r *TalkResponse) PostableText(ctx context.Context) string {
	content := r.Message.Text
	idx := strings.LastIndex(content, "<responseMeta>")
	if idx < 0 {
		return content
	}

	// Extract meta before stripping, so we can emit metrics
	endIdx := strings.LastIndex(content, "</responseMeta>")
	if endIdx > idx {
		metaStr := content[idx+len("<responseMeta>") : endIdx]
		var meta map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(metaStr)), &meta); err == nil {
			if s, ok := meta["seriousness"].(string); ok {
				switch strings.ToUpper(s) {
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
		} else {
			// Non-fatal, but record an error metric
			metrics.NoticeError(ctx, fmt.Errorf("failed to parse responseMeta: %w", err))
		}
	}
	return content[:idx]
}
