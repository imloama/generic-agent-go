package agent

import (
	"fmt"
	"strings"
)

// GetAnchorPrompt builds the working memory injection prompt.
// It includes history info, key_info from working memory, and related SOP.
// If skip is true, returns an empty string (used for parallel tool calls where
// only the first call gets the anchor).
func GetAnchorPrompt(h Handler, skip bool) string {
	if skip {
		return ""
	}

	var parts []string

	// History info
	working := h.GetWorking()
	if histInfo, ok := working["_history_info"]; ok {
		if lines, ok := histInfo.([]string); ok && len(lines) > 0 {
			var sb strings.Builder
			sb.WriteString("[History]\n")
			for _, line := range lines {
				sb.WriteString(line)
				sb.WriteByte('\n')
			}
			parts = append(parts, sb.String())
		}
	}

	// Key info
	if keyInfo, ok := working["key_info"]; ok {
		if s, ok := keyInfo.(string); ok && s != "" {
			parts = append(parts, fmt.Sprintf("[Key Info]\n%s", s))
		}
	}

	// Related SOP
	if sop, ok := working["related_sop"]; ok {
		if s, ok := sop.(string); ok && s != "" {
			parts = append(parts, fmt.Sprintf("[Related SOP]\n%s", s))
		}
	}

	if len(parts) == 0 {
		return ""
	}

	return fmt.Sprintf("<working_memory>\n%s\n</working_memory>", strings.Join(parts, "\n\n"))
}
