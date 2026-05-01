package agent

import (
	"regexp"

	"github.com/imloama/generic-agent/llm"
)

// compressPatterns matches tags whose content should be collapsed in old messages.
var compressPatterns = []struct {
	open  string
	close string
}{
	{"<thinking>", "</thinking>"},
	{"<tool_use>", "</tool_use>"},
	{"<tool_result>", "</tool_result>"},
}

// compressTagRegexes match each compressible tag type with its content.
// Go's regexp does not support backreferences, so we use one regex per tag.
var compressTagRegexes []*regexp.Regexp

func init() {
	for _, p := range compressPatterns {
		pattern := `(?s)` + regexp.QuoteMeta(p.open) + `.*?` + regexp.QuoteMeta(p.close)
		compressTagRegexes = append(compressTagRegexes, regexp.MustCompile(pattern))
	}
}

// CompressHistoryTags compresses <thinking>, <tool_use>, <tool_result>
// tags in older messages to reduce context window usage.
// It keeps the most recent message uncompressed.
func CompressHistoryTags(messages []llm.Message) []llm.Message {
	if len(messages) <= 1 {
		return messages
	}

	result := make([]llm.Message, len(messages))
	copy(result, messages)

	// Compress all messages except the last one
	for i := 0; i < len(result)-1; i++ {
		content := result[i].Content
		for j, re := range compressTagRegexes {
			content = re.ReplaceAllString(content, compressPatterns[j].open+"..."+compressPatterns[j].close)
		}
		result[i].Content = content
	}

	return result
}

// TrimMessagesHistory evicts the oldest messages when the estimated token
// count exceeds maxTokens. It always preserves the first message (system prompt)
// and the last message (current turn).
// Estimation: ~4 characters per token.
func TrimMessagesHistory(messages []llm.Message, maxTokens int) []llm.Message {
	if len(messages) <= 2 {
		return messages
	}

	// Estimate total tokens
	totalChars := 0
	for _, m := range messages {
		totalChars += len(m.Content)
		for _, tc := range m.ToolCalls {
			totalChars += len(tc.RawArgs)
		}
		if m.ToolResult != nil {
			totalChars += len(m.ToolResult.Content)
		}
	}
	estimatedTokens := totalChars / 4

	if estimatedTokens <= maxTokens {
		return messages
	}

	// Preserve first (system) and last (current) messages.
	// Evict from the middle, oldest first.
	first := messages[0]
	last := messages[len(messages)-1]
	middle := messages[1 : len(messages)-1]

	for len(middle) > 0 {
		totalChars -= len(middle[0].Content)
		for _, tc := range middle[0].ToolCalls {
			totalChars -= len(tc.RawArgs)
		}
		if middle[0].ToolResult != nil {
			totalChars -= len(middle[0].ToolResult.Content)
		}
		middle = middle[1:]

		if totalChars/4 <= maxTokens {
			break
		}
	}

	result := make([]llm.Message, 0, 2+len(middle))
	result = append(result, first)
	result = append(result, middle...)
	result = append(result, last)
	return result
}
